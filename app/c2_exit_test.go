// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/mcp"
)

// recordingClab is upClab that keeps the topology of the last deploy.
type recordingClab struct {
	upClab
	dir, topo string
}

func (c *recordingClab) Deploy(_ context.Context, dir, topo, _ string) error {
	b, err := os.ReadFile(filepath.Join(dir, topo))
	c.dir, c.topo = dir, string(b)
	return err
}

// startOnFakes runs `lab start` for name with a fake containerlab and telemetry on.
func startOnFakes(t *testing.T, name string) (*recordingClab, string) {
	t.Helper()
	cat, err := openCatalog(Options{}, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	c, l, err := cat.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	e, err := newEngine(Options{}, c, testStreams(io.Discard), "ctx1", false)
	if err != nil {
		t.Fatal(err)
	}
	clab := &recordingClab{}
	e.Exec, e.Clab = upClab{}, clab
	e.Telemetry.Enabled = true
	e.Telemetry.Health = func(context.Context, string) error { return nil }
	if err := e.Start(context.Background(), l.ID, ""); err != nil {
		t.Fatal(err)
	}
	return clab, e.Home
}

// toolText is the text of a tools/call reply.
func toolText(t *testing.T, line []byte) string {
	t.Helper()
	var resp struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
	}
	if err := json.Unmarshal(line, &resp); err != nil || !resp.Result.IsError || len(resp.Result.Content) == 0 {
		t.Fatalf("want a tool error, got %q (%v)", line, err)
	}
	return resp.Result.Content[0].Text
}

// TestHostOnlyCourse is the C2 exit test: a content-only course gets its own tutor, show allowlist and dashboards.
func TestHostOnlyCourse(t *testing.T) {
	installCopy(t)
	t.Setenv("MIRA_HOST_EXPORTER_IMAGE", "")
	if code, _, errs := runApp(Options{}, "course", "add", "../testdata/courses/hostonly"); code != 0 {
		t.Fatal(errs)
	}

	send := mcpSession(t, Options{}, "--context", "ctx1", "--course", "hostonly")
	title, ins, _ := strings.Cut(serverTitle(t, send(mcpInit)), "\n")
	if title != "Mira Host Only Test Course tutor" || !strings.Contains(ins, "## This course: Host Only Test Course") {
		t.Errorf("title %q instructions %q", title, ins)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	show := func(cmd string) string {
		return toolText(t, send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"show","arguments":{"node":"n1","cmd":"`+cmd+`"}}}`))
	}
	if got := show("ps -ef"); !strings.Contains(got, "no active lab") {
		t.Errorf("ps -ef: %q", got)
	}
	if got := show("rm -rf /"); !strings.Contains(got, mcp.ErrNotReadOnly.Error()) {
		t.Errorf("rm -rf /: %q", got)
	}

	clab, _ := startOnFakes(t, "hostonly/m1-observe")
	if !strings.Contains(clab.topo, "\n    mira-host-exporter:\n") {
		t.Errorf("no exporter node:\n%s", clab.topo)
	}
	dash := filepath.Join(clab.dir, "telemetry", "grafana", "dashboards")
	if _, err := os.Stat(filepath.Join(dash, "cpu-overview.json")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(dash, "topology.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("topology.json: %v", err)
	}
}

// TestV020CourseRunsUnchanged pins what v0.2.0 printed and deployed for a course without C2 keys.
func TestV020CourseRunsUnchanged(t *testing.T) {
	home := installCopy(t)
	code, out, errs := runApp(Options{}, "course", "add", "../testdata/courses/v020")
	if code != 0 || !strings.HasPrefix(out, "Installed v020 0.1.0 (1 lab)") {
		t.Fatalf("add: %d %q %q", code, out, errs)
	}
	// Both documents are the output of the v0.2.0 binary.
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"lab", "list", "--json"}, `[{"id":"m1-hello","course":"v020","module":"M1","title":"Hello",
			"summary":"Create a file on one node."}]`},
		{[]string{"course", "--course", "v020", "--json"}, `{"course":"v020","title":"V020 Test Course",
			"labs":[{"id":"m1-hello","module":"M1","title":"Hello","summary":"Create a file on one node.",
			"status":"not_started","tasks_done":0,"tasks":1,"hints":0,"assisted":0,"replayed":0,
			"task_list":[{"id":"t1","title":"Create the file","done":false,"checks":1,"passed":0,"hints":0,
			"assisted":0,"replayed":0}]}],"done":0,"total":1,"hints":0,"assisted":0}`},
	} {
		code, out, errs := runApp(Options{}, c.args...)
		var got, want any
		if err := json.Unmarshal([]byte(c.want), &want); err != nil {
			t.Fatal(err)
		}
		if code != 0 || json.Unmarshal([]byte(out), &got) != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%v: %d %s %s", c.args, code, out, errs)
		}
	}

	clab, _ := startOnFakes(t, "v020/m1-hello")
	src, err := os.ReadFile("../testdata/courses/v020/labs/m1-hello/m1-hello.clab.yml")
	if err != nil {
		t.Fatal(err)
	}
	// v0.2.0 rewrote the lab name at extraction and nothing else.
	if want := strings.Replace(string(src), "name: m1-hello", "name: mira-v020-m1-hello", 1); clab.topo != want {
		t.Errorf("topology changed:\n%s", clab.topo)
	}
	data, err := os.ReadFile(filepath.Join(home, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct{ Active map[string]map[string]any }
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	a := st.Active["ctx1"]
	if a["name"] != "mira-v020-m1-hello" || a["course"] != "v020" || a["lab"] != "m1-hello" {
		t.Errorf("state %s", data)
	}
	for k := range a {
		if k != "lab" && k != "course" && k != "name" && k != "context" && k != "started" && k != "run_id" {
			t.Errorf("state has the new key %q: %s", k, data)
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, a["started"].(string)); err != nil {
		t.Error(err)
	}

	oldOS, oldInspect := hostOS, inspectContext
	t.Cleanup(func() { hostOS, inspectContext = oldOS, oldInspect; resetContextLookups() })
	hostOS = "darwin"
	inspectContext = func(context.Context, string) (string, error) {
		return `context "colima-mira-lab": context not found`, errors.New("exit status 1")
	}
	resetContextLookups()
	if got, err := dockerContextFor("", func(string) string { return "" }); err != nil || got != "colima-mira" {
		t.Errorf("default context %q, %v", got, err)
	}
}
