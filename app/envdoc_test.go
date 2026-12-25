// SPDX-License-Identifier: Apache-2.0

package app

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Every MIRA_ variable the source reads or sets is documented, and clab-mira-rdma's MIRA_HOME appears nowhere.
func TestEnvDocCoversSource(t *testing.T) {
	documented := map[string]bool{}
	for _, v := range envVars {
		documented[v.Name] = true
	}
	literal := regexp.MustCompile(`"(MIRA_[A-Z0-9_]+)[="]`)
	rdmaHome := regexp.MustCompile(`MIRA_HOME\b`)
	scanned := []string{"app", "internal/lab", "internal/runner", "internal/telemetry", "internal/panel", "internal/mcp",
		"internal/course", "internal/catalog", "internal/doctor"}
	seen := 0
	err := fs.WalkDir(os.DirFS(".."), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path.Join("..", p))
		if err != nil {
			return err
		}
		if rdmaHome.Match(data) {
			t.Errorf("%s names MIRA_HOME", p)
		}
		if slices.Contains(scanned, path.Dir(p)) {
			for _, m := range literal.FindAllSubmatch(data, -1) {
				seen++
				if !documented[string(m[1])] {
					t.Errorf("%s: %s is not in envVars", p, m[1])
				}
			}
		}
		return nil
	})
	if err != nil || seen == 0 {
		t.Fatalf("scanned %d literals: %v", seen, err)
	}
}
