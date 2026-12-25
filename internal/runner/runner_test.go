// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestResolveContext(t *testing.T) {
	cases := []struct {
		name, flag, goos string
		env              map[string]string
		want             string
	}{
		{"flag wins", "x", "darwin", map[string]string{"MIRA_DOCKER_CONTEXT": "y"}, "x"},
		{"env", "", "darwin", map[string]string{"MIRA_DOCKER_CONTEXT": "y"}, "y"},
		{"darwin arm64", "", "darwin", nil, "colima-mira"},
		{"darwin amd64", "", "darwin", map[string]string{"MIRA_ARCH": "x86_64"}, "colima-mira-amd64"},
		{"darwin env beats arch", "", "darwin", map[string]string{"MIRA_ARCH": "x86_64", "MIRA_DOCKER_CONTEXT": "y"}, "y"},
		{"linux current", "", "linux", map[string]string{"MIRA_ARCH": "x86_64"}, ""},
	}
	for _, c := range cases {
		if got := ResolveContext(c.flag, env(c.env), c.goos, nil); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestImagesTemplate(t *testing.T) {
	tmpl := map[string]string{"MIRA_NODE_IMAGE": "ghcr.io/x/n:{version}"}
	cases := []struct{ name, version, override, want string }{
		{"release", "v0.2.0", "", "ghcr.io/x/n:0.2.0"},
		{"dev", "dev", "", "ghcr.io/x/n:edge"},
		{"describe", "v0.2.0-3-gabc", "", "ghcr.io/x/n:edge"},
		{"env wins", "v0.2.0", "local:1", "local:1"},
	}
	for _, c := range cases {
		got := Images(tmpl, c.version, env(map[string]string{"MIRA_NODE_IMAGE": c.override}))
		if !reflect.DeepEqual(got, map[string]string{"MIRA_NODE_IMAGE": c.want}) {
			t.Errorf("%s: got %v want %q", c.name, got, c.want)
		}
	}
	if got := Images(nil, "v1.0.0", env(nil)); got == nil || len(got) != 0 {
		t.Errorf("nil table: %#v", got)
	}
}

func TestClabRunPassesDeclaredImagesOnly(t *testing.T) {
	d := &Docker{ClabImage: "clab:1", Images: map[string]string{"MIRA_Z_IMAGE": "z:1", "MIRA_NODE_IMAGE": "n:1"}}
	args := d.clabArgs("c", "/h/lab", []string{"deploy"})
	var envs []string
	for i, a := range args {
		if a == "-e" {
			envs = append(envs, args[i+1])
		}
		for _, not := range []string{"MIRA_HOST_IMAGE", "MIRA_SWITCH_IMAGE", "MIRA_IBSIM_IMAGE"} {
			if strings.Contains(a, not) {
				t.Errorf("undeclared %s passed: %q", not, a)
			}
		}
	}
	if len(envs) < 2 || envs[0] != "MIRA_NODE_IMAGE=n:1" || envs[1] != "MIRA_Z_IMAGE=z:1" {
		t.Errorf("-e values %q", envs)
	}
	if args[len(args)-1] != "deploy" || args[len(args)-2] != "containerlab" || args[len(args)-3] != "clab:1" {
		t.Errorf("tail %q", args)
	}
}

func TestPortSpeed(t *testing.T) {
	cases := []struct{ name, ctx, override, want string }{
		{"amd64 VM", "colima-mira-amd64", "", "200"},
		{"core amd64 VM", "colima-mira-lab-amd64", "", "200"},
		{"core arm64 VM", "colima-mira-lab", "", "1000"},
		{"arm64 VM", "colima-mira", "", "1000"},
		{"current context", "", "", "1000"},
		{"other context", "colima", "", "1000"},
		{"override on amd64", "colima-mira-amd64", "400", "400"},
		{"override on arm64", "colima-mira", "100", "100"},
	}
	for _, c := range cases {
		if got := PortSpeed(c.ctx, env(map[string]string{"MIRA_PORT_SPEED": c.override})); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestTimeScale(t *testing.T) {
	cases := []struct{ name, ctx, override, want string }{
		{"amd64 VM", "colima-mira-amd64", "", timeScaleAmd64},
		{"core amd64 VM", "colima-mira-lab-amd64", "", timeScaleAmd64},
		{"arm64 VM", "colima-mira", "", timeScaleArm64},
		{"current context", "", "", timeScaleArm64},
		{"override", "colima-mira-amd64", "40", "40"},
	}
	for _, c := range cases {
		if got := TimeScale(c.ctx, env(map[string]string{"MIRA_DCQCN_TIME_SCALE": c.override})); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestStallMs(t *testing.T) {
	cases := []struct{ name, ctx, override, want string }{
		{"amd64 VM", "colima-mira-amd64", "", "185"},
		{"core amd64 VM", "colima-mira-lab-amd64", "", "185"},
		{"arm64 VM", "colima-mira", "", "0"},
		{"current context", "", "", "0"},
		{"override", "colima-mira-amd64", "100", "100"},
	}
	for _, c := range cases {
		if got := StallMs(c.ctx, env(map[string]string{"MIRA_DCQCN_STALL_MS": c.override})); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestClabImage(t *testing.T) {
	if got := ClabImage(env(nil)); got != "ghcr.io/srl-labs/clab:0.83.0" {
		t.Errorf("default %q", got)
	}
	if got := ClabImage(env(map[string]string{"MIRA_CLAB_IMAGE": "c:1"})); got != "c:1" {
		t.Errorf("override %q", got)
	}
}

func TestArgsAndParse(t *testing.T) {
	d := &Docker{Context: "colima-mira"}
	if got := d.args("ps"); !reflect.DeepEqual(got, []string{"--context", "colima-mira", "ps"}) {
		t.Errorf("args %v", got)
	}
	if got := (&Docker{}).args("ps"); !reflect.DeepEqual(got, []string{"ps"}) {
		t.Errorf("args %v", got)
	}
	cs := parseContainers("clab-a-h1\trunning\nclab-a-h2\texited\n")
	if len(cs) != 2 || cs[1].State != "exited" {
		t.Errorf("containers %v", cs)
	}
	if len(parseContainers("")) != 0 {
		t.Error("empty output should yield no containers")
	}
}

func TestResolveContextCompat(t *testing.T) {
	yes := func(string) bool { return true }
	no := func(string) bool { return false }
	x86 := map[string]string{"MIRA_ARCH": "x86_64"}
	cases := []struct {
		name, flag, goos string
		env              map[string]string
		exists           func(string) bool
		want             string
	}{
		{"flag", "x", "darwin", nil, yes, "x"},
		{"env", "", "darwin", map[string]string{"MIRA_DOCKER_CONTEXT": "y"}, yes, "y"},
		{"v0.2.0 default", "", "darwin", nil, no, "colima-mira"},
		{"core VM", "", "darwin", nil, yes, "colima-mira-lab"},
		{"core VM amd64", "", "darwin", x86, yes, "colima-mira-lab-amd64"},
		{"v0.2.0 amd64", "", "darwin", x86, no, "colima-mira-amd64"},
		{"only the other arch exists", "", "darwin", x86, func(n string) bool { return n == "colima-mira-lab" }, "colima-mira-amd64"},
		{"nil exists", "", "darwin", nil, nil, "colima-mira"},
		{"linux", "", "linux", nil, yes, ""},
	}
	for _, c := range cases {
		if got := ResolveContext(c.flag, env(c.env), c.goos, c.exists); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// stubDocker puts a docker on PATH that runs script.
func stubDocker(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestRunArgvNoShell(t *testing.T) {
	stubDocker(t, `for a in "$@"; do echo "[$a]"; done; exit 3`)
	out, exit, err := (&Docker{Context: "c"}).RunArgv(context.Background(), "clab-a-n1", []string{"ps", "-o", "a b;id"}, time.Minute)
	want := "[--context]\n[c]\n[exec]\n[clab-a-n1]\n[timeout]\n[-k]\n[2]\n[60]\n[ps]\n[-o]\n[a b;id]\n"
	if err != nil || exit != 3 || out != want {
		t.Errorf("out %q exit %d err %v", out, exit, err)
	}
}

func TestShowOutputCapped(t *testing.T) {
	const note = "\n[output truncated at 1 MiB]"
	stubDocker(t, `head -c 3000000 /dev/zero; exit 1`)
	out, exit, err := (&Docker{}).RunArgv(context.Background(), "n", []string{"cat", "x"}, time.Minute)
	if err != nil || exit != 1 || len(out) != 1<<20+len(note) || !strings.HasSuffix(out, note) {
		t.Errorf("len %d exit %d err %v", len(out), exit, err)
	}
	stubDocker(t, `head -c 1048576 /dev/zero`)
	if out, _, err := (&Docker{}).RunArgv(context.Background(), "n", []string{"cat", "x"}, time.Minute); err != nil || len(out) != 1<<20 {
		t.Errorf("exactly 1 MiB: len %d err %v", len(out), err)
	}
}
