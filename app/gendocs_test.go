// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenDocsWritesReference(t *testing.T) {
	root := newRoot(testOptions(), stubProbe{goos: "linux"}, testStreams(&bytes.Buffer{}), false)
	dir := t.TempDir()
	root.SetArgs([]string{"gen-docs", dir})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "cli.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	env, err := os.ReadFile(filepath.Join(dir, "env.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "](env.md)") {
		t.Error("cli.md does not link env.md")
	}
	for _, v := range envVars {
		if n := strings.Count(string(env), "\n| "+v.cell()+" |"); n != 1 {
			t.Errorf("env.md has %d rows for %s", n, v.Name)
		}
	}
	if rows := strings.Count(string(env), "\n| ") - 1; rows != len(envVars) { // minus the header row
		t.Errorf("env.md has %d rows, want %d", rows, len(envVars))
	}
	for _, want := range []string{"## `mira`", "### `mira doctor`", "#### `mira lab start`", "`--no-telemetry`"} {
		if !strings.Contains(got, want) {
			t.Errorf("reference lacks %q", want)
		}
	}
	for _, not := range []string{"# `mira gen-docs`", "# `mira lab verify`"} { // hidden commands stay out
		if strings.Contains(got, not) {
			t.Errorf("reference lists hidden command %q", not)
		}
	}
}
