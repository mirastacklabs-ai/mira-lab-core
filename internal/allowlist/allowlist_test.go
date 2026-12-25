// SPDX-License-Identifier: Apache-2.0

package allowlist

import (
	"slices"
	"strings"
	"testing"
)

func TestParsePatternRejects(t *testing.T) {
	for _, entry := range []string{
		"sh -c", "/bin/ps", "rm ...", "tee /tmp/x", "ps; id", "cat ../x", "cat proc/*", "strace ...", "", "ps ... -x",
		"   ", "PS", "... ps", "cat $HOME", "cat /proc/[", "cat /proc/../*", "ps a|b", "python3 ...",
	} {
		if _, err := ParsePattern(entry); err == nil {
			t.Errorf("ParsePattern(%q): want error", entry)
		}
	}
}

func TestParse(t *testing.T) {
	_, err := Parse([]string{"ps", "sh", "rm"})
	if err == nil || !strings.Contains(err.Error(), `show_allowlist[1] "sh": `) ||
		!strings.Contains(err.Error(), `show_allowlist[2] "rm": `) {
		t.Errorf("err = %v", err)
	}
	l, err := Parse([]string{"  top  -b -n1 ", "cat /proc/*"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"top -b -n1", "cat /proc/*"}; !slices.Equal(l.Strings(), want) {
		t.Errorf("Strings() = %q, want %q", l.Strings(), want)
	}
	if l, err := Parse(nil); err != nil || l != nil {
		t.Errorf("Parse(nil) = %v, %v", l, err)
	}
}

func TestMatch(t *testing.T) {
	l, err := Parse([]string{"ps ...", "top -b -n1", "cat /proc/*", "uptime"})
	if err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]bool{
		"ps -eo pid,ppid,stat,comm": true,
		"ps":                        true,
		"ps --no-headers":           true,
		"top -b -n1":                true,
		"top -b -n1 -d1":            false,
		"cat /proc/loadavg":         true,
		"cat /proc/../etc/shadow":   false,
		"cat /proc/1/status":        false,
		"cat /proc/":                false,
		"cat":                       false,
		"uptime -p":                 false,
		"ps -o x":                   false,
		"ps -ofile":                 false,
		"ps --output=x":             false,
		"ps ../x":                   false,
		"ps *":                      false,
		"ps -":                      false,
		"ps --":                     false,
		"pstree":                    false,
		"/bin/ps":                   false,
		"":                          false,
	} {
		if got := l.Match(strings.Fields(cmd)); got != want {
			t.Errorf("Match(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestBuiltin(t *testing.T) {
	for cmd, want := range map[string]bool{
		"cat /root/results/tree.txt": true,
		"cat /root/results/a/b":      false,
		"cat /root/results/":         false,
		"cat /root/results/..":       false,
		"cat /etc/passwd":            false,
	} {
		if got := Builtin.Match(strings.Fields(cmd)); got != want {
			t.Errorf("Builtin.Match(%q) = %v, want %v", cmd, got, want)
		}
	}
}
