// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/allowlist"
)

// hostOnly is the show_allowlist of testdata/courses/hostonly (compute's).
var hostOnly = []string{"ps ...", "pstree ...", "top -b -n1", "cat /proc/*", "uptime", "pidstat ...", "mpstat ..."}

func courseList(t *testing.T) allowlist.List {
	t.Helper()
	l, err := allowlist.Parse(hostOnly)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestParseReadOnly(t *testing.T) {
	l := courseList(t)
	allowed := []string{
		"ps",
		"ps -ef",
		"top -b -n1",
		"cat /proc/loadavg",
		"uptime",
		"cat /root/results/t2.json",
	}
	for _, c := range allowed {
		if _, err := ParseReadOnly(c, l); err != nil {
			t.Errorf("%q: want allowed, got %v", c, err)
		}
	}
	refused := []string{
		// the RDMA built-ins of v0.2.0 are retired from core
		"mira-cli show pfc counters --json",
		"mira-cli --help",
		"mira-dev",
		"rdma statistic show",
		"mira-dcb pfc show dev eth1",
		"ip addr",
		"ethtool -S eth1",
		"tc -s qdisc show dev eth1",
		"ibv_devinfo -v",
		"ibstat",
		// shell metacharacters, control and non-ASCII characters
		"ps; reboot",
		"ps $(id)",
		"ps `id`",
		"ps -ef | head",
		"ps > x",
		"ps & id",
		"ps 'x'",
		"ps \"x\"",
		"ps\nreboot",
		"ps\t-ef",
		"ps \u00e9",
		// outside the patterns
		"sh -c id",
		"ps -o x",
		"ps ../x",
		"cat /etc/shadow",
		"cat /proc/../etc/shadow",
		"cat /root/results/../../etc/shadow",
		"cat /root/results/a/b",
		"cat /root/results/",
		"cat /root/results/a /etc/passwd",
		"cat",
		"",
		"   ",
	}
	for _, c := range refused {
		if _, err := ParseReadOnly(c, l); err == nil {
			t.Errorf("%q: want refused", c)
		} else if !errors.Is(err, ErrNotReadOnly) || strings.Contains(err.Error(), "apply") {
			t.Errorf("%q: wrong error %q", c, err)
		}
	}
	got, _ := ParseReadOnly("  ps   -e  -f ", l)
	if want := []string{"ps", "-e", "-f"}; !reflect.DeepEqual(got, want) {
		t.Errorf("argv = %v, want %v", got, want)
	}
}

func TestParseReadOnlyNamesThePatterns(t *testing.T) {
	_, err := ParseReadOnly("rm x", courseList(t))
	for _, p := range append(hostOnly, "cat /root/results/*") {
		if err == nil || !strings.Contains(err.Error(), "`"+p+"`") {
			t.Errorf("error %v lacks %q", err, p)
		}
	}
	_, err = ParseReadOnly("ps", nil)
	if err == nil || strings.Contains(err.Error(), "`ps") || !strings.Contains(err.Error(), "`cat /root/results/*`") {
		t.Errorf("without a course: %v", err)
	}
}

func TestShellJoinRoundTrip(t *testing.T) {
	if got := ShellJoin([]string{"mira-cli", "show", "it's"}); got != `'mira-cli' 'show' 'it'\''s'` {
		t.Errorf("got %s", got)
	}
	if got := ShellJoin(nil); got != "" {
		t.Errorf("empty: %q", got)
	}
}
