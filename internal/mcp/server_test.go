// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/course"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
)

type fake struct {
	status  *lab.StatusDoc
	nodes   []string
	grafana string
	execs   [][]string
	applied []string
	demos   []string
	busy    bool
	info    map[string]string
	hintAll bool
}

func (f *fake) StatusDoc() (*lab.StatusDoc, error) {
	if f.status == nil {
		return nil, errors.New("no active lab in this docker context; run `mira lab start <lab>`")
	}
	return f.status, nil
}
func (f *fake) Nodes() ([]string, error) {
	if _, err := f.StatusDoc(); err != nil {
		return nil, err
	}
	return f.nodes, nil
}
func (f *fake) Course() (course.Map, error) { return course.Map{Total: 11, Done: 2}, nil }
func (f *fake) Check(context.Context, string) (string, error) {
	return "pass c1", nil
}
func (f *fake) HintText(_ context.Context, _ string, all bool) (string, error) {
	f.hintAll = all
	return "hint 1", nil
}
func (f *fake) LabInfo(id, part string) (string, error) {
	if s, ok := f.info[id+"/"+part]; ok {
		return s, nil
	}
	return "", fmt.Errorf("lab %s has no %s", id, part)
}
func (f *fake) Exec(_ context.Context, _ string, argv []string) (string, int, error) {
	f.execs = append(f.execs, argv)
	return "out of " + strings.Join(argv, " "), 0, nil
}
func (f *fake) Apply(_ context.Context, node, cmd, task string) (string, int, error) {
	f.applied = append(f.applied, node+":"+cmd+":"+task)
	return "applied", 0, nil
}
func (f *fake) DemoFix(_ context.Context, task string) (string, error) {
	f.demos = append(f.demos, task)
	return "demo ran", nil
}
func (f *fake) Start(ctx context.Context, id, _ string) (string, error) {
	if f.busy {
		return "", lab.ErrBusy
	}
	ReportProgress(ctx, "deploying "+id)
	return "deploying " + id + "\nlab is up", nil
}
func (f *fake) Resume(context.Context, string) (string, error)   { return "resumed", nil }
func (f *fake) RedoTask(context.Context, string) (string, error) { return "redone", nil }
func (f *fake) Reset(context.Context) (string, error)            { return "reset", nil }
func (f *fake) Stop(context.Context) (string, error)             { return "stopped", nil }
func (f *fake) GrafanaURL() (string, error) {
	if _, err := f.StatusDoc(); err != nil {
		return "", err
	}
	return f.grafana, nil
}

func newFake() *fake {
	return &fake{
		nodes: []string{"h1", "h2", "r1"},
		status: &lab.StatusDoc{Lab: "m3-pfc-lossless", Title: "PFC", CurrentTask: "t2", Telemetry: true,
			Tasks: []lab.TaskDoc{{ID: "t1", Checks: []lab.CheckDoc{{ID: "c0", Result: "pass"}}},
				{ID: "t2", Checks: []lab.CheckDoc{{ID: "c-pause", Desc: "pause frames seen", Result: "fail", Reason: "0 frames", HintsTotal: 3}}}}},
		info: map[string]string{
			"m3-pfc-lossless/readme": "# readme text", "m3-pfc-lossless/tasks": "tasks text",
			"m3-pfc-lossless/teacher": "teacher text", "m3-pfc-lossless/real-vs-modelled": "rvm text",
		},
	}
}

func connect(t *testing.T, b Backend, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	return connectTutor(t, b, Tutor{}, opts)
}

func connectTutor(t *testing.T, b Backend, tu Tutor, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	return connectServer(t, NewServer(b, "test", tu), opts)
}

func connectServer(t *testing.T, srv *mcp.Server, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, opts).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error %v", name, err)
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String(), res.IsError
}

func TestToolListAndAnnotations(t *testing.T) {
	cs := connect(t, newFake(), nil)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	type flags struct{ ro, destructive, idem bool }
	want := map[string]flags{
		"course_status": {ro: true}, "lab_status": {ro: true}, "lab_info": {ro: true}, "show": {ro: true},
		"query_metrics": {ro: true}, "run_checks": {idem: true}, "next_hint": {}, "start_lab": {},
		"apply": {destructive: true}, "demo_fix": {destructive: true}, "resume": {destructive: true},
		"redo_task": {destructive: true}, "reset_lab": {destructive: true}, "stop_lab": {destructive: true},
	}
	if len(res.Tools) != len(want) {
		t.Fatalf("got %d tools, want %d", len(res.Tools), len(want))
	}
	for _, tl := range res.Tools {
		w, ok := want[tl.Name]
		if !ok {
			t.Errorf("unexpected tool %s", tl.Name)
			continue
		}
		a := tl.Annotations
		if a == nil {
			t.Errorf("%s: no annotations", tl.Name)
			continue
		}
		destructive := !a.ReadOnlyHint && (a.DestructiveHint == nil || *a.DestructiveHint)
		got := flags{a.ReadOnlyHint, destructive, a.IdempotentHint}
		if got != w {
			t.Errorf("%s: flags %+v, want %+v", tl.Name, got, w)
		}
		if (tl.Name == "apply" || tl.Name == "demo_fix") && !strings.Contains(tl.Description, "confirm") {
			t.Errorf("%s: description lacks confirm: %q", tl.Name, tl.Description)
		}
	}
}

func TestInstructionsEmbedded(t *testing.T) {
	cs := connect(t, newFake(), nil)
	ins := cs.InitializeResult().Instructions
	for _, s := range []string{"Socratic", "next_hint", "learner_asked", "real-vs-modelled", "teacher"} {
		if !strings.Contains(ins, s) {
			t.Errorf("instructions lack %q", s)
		}
	}
}

func TestToolsNeverWriteStdout(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	cs := connect(t, newFake(), nil)
	out, isErr := call(t, cs, "start_lab", map[string]any{"lab": "m3"})
	os.Stdout = old
	_ = w.Close()
	leaked, _ := io.ReadAll(r)
	if isErr || !strings.Contains(out, "deploying m3") || !strings.Contains(out, "lab is up") {
		t.Fatalf("result %q err=%v", out, isErr)
	}
	if len(leaked) != 0 {
		t.Fatalf("server wrote to stdout: %q", leaked)
	}
}

func TestProgressForwarded(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	got := make(chan struct{}, 8)
	cs := connect(t, newFake(), &mcp.ClientOptions{ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) {
		mu.Lock()
		lines = append(lines, r.Params.Message)
		mu.Unlock()
		got <- struct{}{}
	}})
	params := &mcp.CallToolParams{Name: "start_lab", Arguments: map[string]any{"lab": "m3"}}
	params.SetProgressToken("tok")
	if _, err := cs.CallTool(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("no progress notification within 5s")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 1 || lines[0] != "deploying m3" {
		t.Fatalf("progress lines %v", lines)
	}
}

type noticeDoc struct {
	Status  string `json:"status"`
	Notice  string `json:"notice"`
	Confirm string `json:"confirm"`
	Next    string `json:"next"`
}

// notice calls name without confirm and returns the notice.
func notice(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) noticeDoc {
	t.Helper()
	out, isErr := call(t, cs, name, args)
	var n noticeDoc
	if err := json.Unmarshal([]byte(out), &n); isErr || err != nil || n.Status != "not run yet" || n.Confirm == "" {
		t.Fatalf("%s: no notice: %q err=%v", name, out, isErr)
	}
	return n
}

func with(args map[string]any, token string) map[string]any {
	out := maps.Clone(args)
	out["confirm"] = token
	return out
}

func TestDemoNoticeThenConfirm(t *testing.T) {
	f := newFake()
	cs := connect(t, f, nil)
	out, isErr := call(t, cs, "demo_fix", map[string]any{"task": "t2"})
	if !isErr || out != "demonstrations run only when the learner asks; ask them first" || len(f.demos) != 0 {
		t.Fatalf("got %q err=%v demos=%v", out, isErr, f.demos)
	}
	args := map[string]any{"task": "t2", "learner_asked": true}
	n := notice(t, cs, "demo_fix", args)
	if !strings.Contains(n.Notice, "task t2") || !strings.Contains(n.Notice, "assisted") || len(f.demos) != 0 {
		t.Fatalf("notice %q demos=%v", n.Notice, f.demos)
	}
	out, isErr = call(t, cs, "demo_fix", with(args, n.Confirm))
	if isErr || out != "demo ran" || !reflect.DeepEqual(f.demos, []string{"t2"}) {
		t.Fatalf("got %q err=%v demos=%v", out, isErr, f.demos)
	}
}

func TestApplyNoticeThenConfirm(t *testing.T) {
	f := newFake()
	cs := connect(t, f, nil)
	args := map[string]any{"node": "h1", "cmd": "touch /tmp/x", "task": "t1"}
	n := notice(t, cs, "apply", args)
	for _, s := range []string{`"touch /tmp/x"`, "node h1", "t1", "current task t2", "assisted"} {
		if !strings.Contains(n.Notice, s) {
			t.Errorf("notice lacks %q: %q", s, n.Notice)
		}
	}
	if len(f.applied) != 0 {
		t.Fatalf("applied %v", f.applied)
	}
	out, isErr := call(t, cs, "apply", with(args, n.Confirm))
	if isErr || out != "applied" || !reflect.DeepEqual(f.applied, []string{"h1:touch /tmp/x:t1"}) {
		t.Fatalf("got %q err=%v applied=%v", out, isErr, f.applied)
	}
	if out, isErr := call(t, cs, "apply", map[string]any{"node": "h9", "cmd": "id"}); !isErr || !strings.Contains(out, "unknown node") {
		t.Errorf("unknown node: %q err=%v", out, isErr)
	}
}

func TestConfirmTokenBoundAndSingleUse(t *testing.T) {
	f := newFake()
	srv, tu := newServer(f, "test", Tutor{})
	now := time.Now()
	tu.now = func() time.Time { return now }
	cs := connectServer(t, srv, nil)
	demo := func(task string) map[string]any { return map[string]any{"task": task, "learner_asked": true} }
	refused := func(tool string, args map[string]any) {
		t.Helper()
		want := "the notice for this call is missing or expired; call " + tool +
			" again without confirm and give the learner the new notice"
		if out, isErr := call(t, cs, tool, args); !isErr || out != want {
			t.Errorf("%s %v: got %q err=%v", tool, args, out, isErr)
		}
	}
	token := notice(t, cs, "demo_fix", demo("t1")).Confirm
	refused("demo_fix", with(demo("t2"), token))
	refused("demo_fix", with(demo("t1"), token)) // spent by the mismatch
	token = notice(t, cs, "demo_fix", demo("t1")).Confirm
	refused("apply", map[string]any{"node": "h1", "cmd": "id", "confirm": token})
	token = notice(t, cs, "demo_fix", demo("t1")).Confirm
	now = now.Add(noticeTTL)
	refused("demo_fix", with(demo("t1"), token))
	if len(f.demos) != 0 || len(f.applied) != 0 {
		t.Fatalf("backend ran: demos=%v applied=%v", f.demos, f.applied)
	}
	token = notice(t, cs, "demo_fix", demo("t1")).Confirm
	if out, isErr := call(t, cs, "demo_fix", with(demo("t1"), token)); isErr {
		t.Fatalf("confirm: %q", out)
	}
	refused("demo_fix", with(demo("t1"), token))
	if len(f.demos) != 1 {
		t.Fatalf("demos %v", f.demos)
	}
	// The current task moved after the notice: apply would mark another set than announced.
	args := map[string]any{"node": "h1", "cmd": "id"}
	token = notice(t, cs, "apply", args).Confirm
	f.status.CurrentTask = "t3"
	refused("apply", with(args, token))
	// Only the newest maxPending notices stay.
	first := notice(t, cs, "demo_fix", demo("t1")).Confirm
	for range maxPending {
		now = now.Add(time.Second)
		notice(t, cs, "demo_fix", demo("t1"))
	}
	refused("demo_fix", with(demo("t1"), first))
	if len(f.applied) != 0 || len(f.demos) != 1 {
		t.Fatalf("backend ran: demos=%v applied=%v", f.demos, f.applied)
	}
}

func TestShowRefusesNonReadOnly(t *testing.T) {
	f := newFake()
	cs := connect(t, f, nil)
	for _, cmd := range []string{"ip link set eth1 down", "cat /root/results/x; reboot", "cat /etc/shadow", "rm -rf /"} {
		if out, isErr := call(t, cs, "show", map[string]any{"node": "h1", "cmd": cmd}); !isErr {
			t.Errorf("%q was accepted: %q", cmd, out)
		} else if strings.Contains(out, "apply") || strings.Count(out, "read-only") != 1 {
			t.Errorf("%q: refusal %q should state once what show allows and not mention apply", cmd, out)
		}
	}
	if len(f.execs) != 0 {
		t.Fatalf("backend ran %v", f.execs)
	}
	out, isErr := call(t, cs, "show", map[string]any{"node": "h1", "cmd": "cat /root/results/x"})
	if isErr || !strings.Contains(out, "cat /root/results/x") || len(f.execs) != 1 {
		t.Fatalf("got %q err=%v execs=%v", out, isErr, f.execs)
	}
}

func TestShowRejectsUnknownNode(t *testing.T) {
	f := newFake()
	cs := connect(t, f, nil)
	out, isErr := call(t, cs, "show", map[string]any{"node": "h9; id", "cmd": "cat /root/results/x"})
	if !isErr || !strings.Contains(out, "unknown node") || len(f.execs) != 0 {
		t.Fatalf("got %q err=%v execs=%v", out, isErr, f.execs)
	}
}

func TestBusyMapped(t *testing.T) {
	f := newFake()
	f.busy = true
	cs := connect(t, f, nil)
	out, isErr := call(t, cs, "start_lab", map[string]any{"lab": "m3"})
	if !isErr || out != "busy: lab operation in progress" {
		t.Fatalf("got %q err=%v", out, isErr)
	}
	// Read-only tools answer at once while the lock is held.
	if out, isErr := call(t, cs, "course_status", map[string]any{}); isErr || !strings.Contains(out, `"done": 2`) {
		t.Fatalf("course_status %q err=%v", out, isErr)
	}
}

func TestResourcesListed(t *testing.T) {
	cs := connect(t, newFake(), nil)
	ctx := context.Background()
	res, err := cs.ListResources(ctx, nil)
	if err != nil || len(res.Resources) != 1 || res.Resources[0].URI != "mira://course" {
		t.Fatalf("resources %+v err=%v", res, err)
	}
	tpl, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range tpl.ResourceTemplates {
		got = append(got, x.URITemplate)
	}
	for _, p := range []string{"readme", "tasks", "teacher", "real-vs-modelled"} {
		if !contains(got, "mira://lab/{id}/"+p) {
			t.Errorf("template for %s missing: %v", p, got)
		}
	}
	if len(got) != 4 {
		t.Errorf("got %d templates", len(got))
	}
}

func TestLabInfoMatchesResource(t *testing.T) {
	cs := connect(t, newFake(), nil)
	for _, p := range []string{"readme", "tasks", "teacher", "real-vs-modelled"} {
		tool, isErr := call(t, cs, "lab_info", map[string]any{"lab": "m3-pfc-lossless", "part": p})
		r, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "mira://lab/m3-pfc-lossless/" + p})
		if err != nil || isErr {
			t.Fatalf("%s: %v %v", p, err, isErr)
		}
		if r.Contents[0].Text != tool {
			t.Errorf("%s: resource %q != tool %q", p, r.Contents[0].Text, tool)
		}
	}
	r, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "mira://course"})
	if err != nil || !strings.Contains(r.Contents[0].Text, `"total": 11`) {
		t.Fatalf("course resource %+v err=%v", r, err)
	}
}

func TestPromptsInjectContext(t *testing.T) {
	cs := connect(t, newFake(), nil)
	for _, name := range []string{"start", "stuck", "explain", "quiz"} {
		r, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: name, Arguments: map[string]string{"target": "h1 rx_pause"}})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		txt := r.Messages[0].Content.(*mcp.TextContent).Text
		if strings.Contains(txt, "{{") {
			t.Errorf("%s: unreplaced placeholder: %s", name, txt)
		}
		if !strings.Contains(txt, "m3-pfc-lossless") {
			t.Errorf("%s: no lab id in %q", name, txt)
		}
		if name == "stuck" && !strings.Contains(txt, "first failing check: c-pause") {
			t.Errorf("stuck lacks the failing check: %s", txt)
		}
		if name == "explain" && !strings.Contains(txt, "h1 rx_pause") {
			t.Errorf("explain lacks its argument: %s", txt)
		}
	}
	f := newFake()
	f.status = nil
	cs2 := connect(t, f, nil)
	r, err := cs2.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "start"})
	if err != nil || !strings.Contains(r.Messages[0].Content.(*mcp.TextContent).Text, "No lab is running") {
		t.Fatalf("start without lab: %+v %v", r, err)
	}
}

func TestQueryMetricsNoTelemetry(t *testing.T) {
	f := newFake()
	f.grafana = ""
	cs := connect(t, f, nil)
	out, isErr := call(t, cs, "query_metrics", map[string]any{"query": "up"})
	if !isErr || out != "telemetry is off for this lab (started with --no-telemetry)" {
		t.Fatalf("got %q err=%v", out, isErr)
	}
}

func TestQueryMetricsProxyPath(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		_, _ = w.Write([]byte(`{"status":"success"}`))
	}))
	defer srv.Close()
	f := newFake()
	f.grafana = srv.URL
	cs := connect(t, f, nil)
	out, isErr := call(t, cs, "query_metrics", map[string]any{"query": `rate(x[1m])`})
	if isErr || out != `{"status":"success"}` {
		t.Fatalf("got %q err=%v", out, isErr)
	}
	if gotPath != "/api/datasources/proxy/uid/mira-vm/api/v1/query" || gotQuery != "query=rate%28x%5B1m%5D%29" {
		t.Fatalf("path %q query %q", gotPath, gotQuery)
	}
	if _, isErr := call(t, cs, "query_metrics", map[string]any{"query": "up", "range": "5m"}); isErr {
		t.Fatal("range query failed")
	}
	if gotPath != "/api/datasources/proxy/uid/mira-vm/api/v1/query_range" ||
		!strings.Contains(gotQuery, "start=") || !strings.Contains(gotQuery, "step=5s") {
		t.Fatalf("range path %q query %q", gotPath, gotQuery)
	}
}

func TestRealVsModelled(t *testing.T) {
	md := "# T\n\n## Intro\nx\n\n## What's real vs modelled\nreal part\n\n```\n## not a heading\n```\n\n### Sub\nsub text\n\n## Next\nno\n"
	got, ok := RealVsModelled(md)
	if !ok || !strings.Contains(got, "real part") || !strings.Contains(got, "sub text") ||
		!strings.Contains(got, "## not a heading") || strings.Contains(got, "no\n") || strings.Contains(got, "Intro") {
		t.Fatalf("got %q ok=%v", got, ok)
	}
	if _, ok := RealVsModelled("# T\n## Other\n"); ok {
		t.Fatal("found a section that is not there")
	}
}

func TestQueryMetricsDoesNotFollowRedirects(t *testing.T) {
	var hit atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hit.Store(true) }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	f := newFake()
	f.grafana = srv.URL
	cs := connect(t, f, nil)
	out, isErr := call(t, cs, "query_metrics", map[string]any{"query": "up"})
	if !isErr || hit.Load() {
		t.Fatalf("redirect followed or accepted: hit=%v out=%q err=%v", hit.Load(), out, isErr)
	}
}

func TestNextHintAllArgument(t *testing.T) {
	f := newFake()
	cs := connect(t, f, nil)
	if _, isErr := call(t, cs, "next_hint", map[string]any{"check": "c1"}); isErr || f.hintAll {
		t.Fatalf("plain next_hint: all=%v err=%v", f.hintAll, isErr)
	}
	if _, isErr := call(t, cs, "next_hint", map[string]any{"check": "c1", "all": true}); isErr || !f.hintAll {
		t.Fatalf("next_hint all: all=%v err=%v", f.hintAll, isErr)
	}
}

func TestPersonaCallsNextHintAllBeforeTheWholeAnswer(t *testing.T) {
	cs := connect(t, newFake(), nil)
	ins := cs.InitializeResult().Instructions
	if !strings.Contains(ins, "`all: true`") {
		t.Error("persona rule 6 must tell the tutor to call next_hint with all: true")
	}
	for _, bad := range []string{"cannot run anything on your host", "never on their machine"} {
		if strings.Contains(ins, bad) {
			t.Errorf("persona still says %q", bad)
		}
	}
	if !strings.Contains(ins, "privileged") {
		t.Error("persona must state the real apply boundary")
	}
}

func TestShellCommandsCarryContext(t *testing.T) {
	f := newFake()
	f.status.Name, f.status.Context = "run1", "colima-mira"
	cs := connect(t, f, nil)
	for _, tool := range []string{"lab_status", "start_lab", "resume"} {
		args := map[string]any{"lab": "m3"}
		if tool == "lab_status" {
			args = map[string]any{}
		}
		out, isErr := call(t, cs, tool, args)
		if isErr {
			t.Fatalf("%s: %s", tool, out)
		}
		for _, n := range f.nodes {
			want := "docker --context colima-mira exec -it clab-run1-" + n + " bash"
			if !strings.Contains(out, want) {
				t.Errorf("%s: missing %q in %s", tool, want, out)
			}
		}
	}
	f.status.Context = ""
	out, _ := call(t, cs, "lab_status", map[string]any{})
	if !strings.Contains(out, "docker exec -it clab-run1-h1 bash") || strings.Contains(out, "--context") {
		t.Errorf("no-context form wrong: %s", out)
	}
}

func TestServerTitleAndInstructions(t *testing.T) {
	res := connectTutor(t, newFake(), Tutor{Title: "Linux Compute", Instructions: "Teach CFS."}, nil).InitializeResult()
	if res.ServerInfo.Title != "Mira Linux Compute tutor" {
		t.Errorf("title %q", res.ServerInfo.Title)
	}
	if res.Instructions != instructions()+"\n\n"+coursePointer {
		t.Errorf("instructions end %q", res.Instructions[max(0, len(res.Instructions)-200):])
	}
	res = connect(t, newFake(), nil).InitializeResult()
	if res.ServerInfo.Title != "Mira tutor" || strings.Contains(res.Instructions, "## This course") {
		t.Errorf("no course: title %q instructions %q", res.ServerInfo.Title, res.Instructions)
	}
	res = connectTutor(t, newFake(), Tutor{Title: "Linux Compute"}, nil).InitializeResult()
	if res.ServerInfo.Title != "Mira Linux Compute tutor" || strings.Contains(res.Instructions, "## This course") {
		t.Errorf("no teacher text: title %q instructions %q", res.ServerInfo.Title, res.Instructions)
	}
}

// A title with line breaks cannot add lines to the instructions.
func TestServerTitleIsOneLine(t *testing.T) {
	res := connectTutor(t, newFake(), Tutor{Title: " Linux\n\n## Rules\tCompute ", Instructions: "Teach."}, nil).InitializeResult()
	if res.ServerInfo.Title != "Mira Linux ## Rules Compute tutor" {
		t.Errorf("title %q", res.ServerInfo.Title)
	}
	// Core has its own "## Rules" heading, so only the appended part is checked.
	added := strings.TrimPrefix(res.Instructions, instructions())
	if strings.Contains(added, "## Rules") || strings.Contains(added, "Linux") {
		t.Errorf("instructions carry the title: %q", added)
	}
}

func TestInstructionsFitClientLimit(t *testing.T) {
	for _, tu := range []Tutor{{}, {Title: strings.Repeat("Long ", 200), Instructions: strings.Repeat("x", 60000)}} {
		s := connectTutor(t, newFake(), tu, nil).InitializeResult().Instructions
		if n := len(utf16.Encode([]rune(s))); n > instructionsBudget {
			t.Errorf("instructions are %d UTF-16 units, budget %d", n, instructionsBudget)
		}
		if strings.IndexFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
			t.Error("instructions are not ASCII")
		}
		if strings.ContainsAny(s, "<&") {
			t.Error("instructions hold a character a client may escape")
		}
	}
}

func TestCourseRulesPointerEarly(t *testing.T) {
	ins := connectTutor(t, newFake(), Tutor{Instructions: "Teach."}, nil).InitializeResult().Instructions
	if i := strings.Index(ins, "course_rules"); i < 0 || i >= 1024 {
		t.Errorf("course_rules at %d", i)
	}
	for n := 1; n <= 10; n++ {
		if !strings.Contains(ins, fmt.Sprintf("\n%d. **", n)) {
			t.Errorf("rule %d missing", n)
		}
	}
	if !strings.HasSuffix(ins, coursePointer) {
		t.Errorf("instructions do not end with the pointer: %q", ins[max(0, len(ins)-200):])
	}
	if got := connect(t, newFake(), nil).InitializeResult().Instructions; got != instructions() {
		t.Errorf("without teacher text: %q", got)
	}
}

func TestCourseStatusCarriesCourseRules(t *testing.T) {
	status := func(tu Tutor) map[string]any {
		t.Helper()
		out, isErr := call(t, connectTutor(t, newFake(), tu, nil), "course_status", map[string]any{})
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); isErr || err != nil {
			t.Fatalf("course_status %q err=%v", out, isErr)
		}
		return m
	}
	m := status(Tutor{Instructions: "  Teach CFS.\n"})
	if m["course_rules"] != coursePreamble+"\n\nTeach CFS." || m["core_rules"] != instructions() {
		t.Errorf("course_status %v", m)
	}
	for _, tu := range []Tutor{{}, {Title: "X"}} {
		m := status(tu)
		if _, ok := m["course_rules"]; ok || m["core_rules"] != instructions() {
			t.Errorf("%+v: %v", tu, m)
		}
	}
}

func TestCoursePreambleNeverLooser(t *testing.T) {
	for _, s := range []string{"stricter", "never looser", "apply", "demo_fix", "learner_asked", "honesty"} {
		if !strings.Contains(coursePreamble, s) {
			t.Errorf("preamble lacks %q", s)
		}
	}
	if strings.Contains(coursePreamble, "subject knowledge only") {
		t.Error("preamble still discounts the course's rules")
	}
}

func TestCoreTeacherTextIsNeutral(t *testing.T) {
	texts := map[string]string{"instructions": instructions()}
	files, err := fs.Glob(teacherFS, "teacher/prompts/*.md")
	if err != nil || len(files) != 4 {
		t.Fatalf("prompt files %v %v", files, err)
	}
	for _, f := range files {
		texts[f] = teacherFile(strings.TrimPrefix(f, "teacher/"))
	}
	for name, s := range texts {
		for _, w := range []string{"RDMA", "RoCE", "PFC", "DCQCN", "InfiniBand", "fabric", "mira-cli"} {
			if strings.Contains(strings.ToLower(s), strings.ToLower(w)) {
				t.Errorf("%s mentions %q", name, w)
			}
		}
	}
}

func TestShowUsesCourseAllowlist(t *testing.T) {
	l := courseList(t)
	f := newFake()
	f.nodes = []string{"n1"}
	cs := connectTutor(t, f, Tutor{Allowlist: l}, nil)
	show := func(cs *mcp.ClientSession, cmd string) (string, bool) {
		return call(t, cs, "show", map[string]any{"node": "n1", "cmd": cmd})
	}
	if out, isErr := show(cs, "ps -ef"); isErr || !reflect.DeepEqual(f.execs, [][]string{{"ps", "-ef"}}) {
		t.Fatalf("ps -ef: %q execs %v", out, f.execs)
	}
	for _, cmd := range []string{"rdma statistic show", "sh -c id", "cat /etc/shadow", "ps -ef | head"} {
		_, want := ParseReadOnly(cmd, l)
		if out, isErr := show(cs, cmd); !isErr || want == nil || out != want.Error() {
			t.Errorf("%q: got %q err=%v, want %v", cmd, out, isErr, want)
		}
	}
	if len(f.execs) != 1 {
		t.Fatalf("backend ran %v", f.execs)
	}
	plain := connect(t, f, nil)
	if out, isErr := show(plain, "cat /root/results/x"); isErr || len(f.execs) != 2 {
		t.Fatalf("built-in: %q execs %v", out, f.execs)
	}
	if _, isErr := show(plain, "ps -ef"); !isErr || len(f.execs) != 2 {
		t.Fatalf("another course's pattern ran: %v", f.execs)
	}
}

func TestShowDescriptionListsPatternsInEffect(t *testing.T) {
	desc := func(tu Tutor) string {
		res, err := connectTutor(t, newFake(), tu, nil).ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tl := range res.Tools {
			if tl.Name == "show" {
				return tl.Description
			}
		}
		t.Fatal("no show tool")
		return ""
	}
	with, without := desc(Tutor{Allowlist: courseList(t)}), desc(Tutor{})
	for _, p := range hostOnly {
		if !strings.Contains(with, "`"+p+"`") || strings.Contains(without, "`"+p+"`") {
			t.Errorf("pattern %q: with %q without %q", p, with, without)
		}
	}
	for _, d := range []string{with, without} {
		if !strings.Contains(d, "`cat /root/results/*`") || strings.Contains(d, "rdma") {
			t.Errorf("description %q", d)
		}
	}
}

// blockingExec holds every Exec until released.
type blockingExec struct {
	*fake
	entered, release chan struct{}
}

func (b *blockingExec) Exec(context.Context, string, []string) (string, int, error) {
	b.entered <- struct{}{}
	<-b.release
	return "done", 0, nil
}

func TestShowConcurrencyCapped(t *testing.T) {
	b := &blockingExec{fake: newFake(), entered: make(chan struct{}, 8), release: make(chan struct{})}
	cs := connect(t, b, nil)
	args := map[string]any{"node": "h1", "cmd": "cat /root/results/x"}
	show := func() (string, error) {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "show", Arguments: args})
		if err != nil {
			return "", err
		}
		return res.Content[0].(*mcp.TextContent).Text, nil
	}
	results := make(chan string, 3)
	run := func() {
		out, err := show()
		if err != nil {
			out = err.Error()
		}
		results <- out
	}
	wait := func(c <-chan struct{}) {
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal("show did not reach the backend within 5s")
		}
	}
	for range 2 {
		go run()
		wait(b.entered)
	}
	go run()
	select {
	case out := <-results:
		if out != "another show is still running; try again" {
			t.Errorf("third call: %q", out)
		}
	case <-b.entered:
		t.Error("a third show reached the backend")
	case <-time.After(5 * time.Second):
		t.Error("third call neither refused nor run")
	}
	close(b.release)
	for range 2 {
		if out := <-results; out != "done" {
			t.Errorf("held call: %q", out)
		}
	}
	// The slots are free again.
	if out, err := show(); err != nil || out != "done" {
		t.Errorf("after release: %q %v", out, err)
	}
}
