// SPDX-License-Identifier: Apache-2.0

package allowlist

import (
	"slices"
	"strings"
	"testing"
)

// concept is the show_allowlist of the compute course (its concept.md §5).
var concept = []string{"ps", "pstree", "top -b -n1", "cat /proc/*", "uptime", "pidstat", "mpstat"}

// ceiling admits everything the registry admits.
func ceiling(t *testing.T) List {
	t.Helper()
	var entries []string
	for name := range registry {
		entries = append(entries, name+" ...")
	}
	l, err := Parse(entries)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRegistryRefuses(t *testing.T) {
	l := ceiling(t)
	for _, cmd := range []string{
		"pidstat -e sh", "timeout 1 rm x", "nice ps", "nohup ps", "setsid ps", "watch ps", "python3.12 -m http.server",
		"busybox rm x", "sort -mo /tmp/x", "ps -xo f", "tar --to-command=sh", "sh -c id", "env",
		"cat /proc/kcore", "cat /proc/kmsg", "cat /proc/kallsyms", "cat /proc/1/environ", "cat /proc/1/root/etc/shadow",
		"cat /proc/1/task/1/environ", "cat /proc/../etc/shadow", "cat /proc//loadavg", "cat /proc/*", "cat /proc/x/status",
		"cat /root/results/../x", "cat /root/results/..", "cat /root/results/.", "cat /root/results/a/b", "cat /etc/shadow",
		"cat /sys/fs/cgroup/../../etc/x", "cat /sys/fs/cgroup/", "cat /sys/fs/cgroup/cgroup.kill", "cat /sys/fs/cgroup//cpu.stat", "cat /sys/fs/cgroup/a/b/c/d/e/cpu.stat",
		"cat /sys/fs/cgroup/./cpu.stat", "cat /sys/fs/cgroup/lab/cgroup.kill", "cat /sys/fs/cgroup//lab/cpu.stat",
		"cat", "cat /proc/stat /proc/stat /proc/stat /proc/stat /proc/stat", "cat -v /proc/stat",
		"ps -- -e", "ps -", "ps aux", "ps --ppid=1", "ps -o", "ps -o -e", "ps -p x", "ps -p 1234567", "ps -ofile",
		"ps --output=x", "top", "top -n1", "top -b", "top -b -n 3", "top -b -H", "vmstat 1", "pidstat 1", "mpstat 5",
		"iostat 1", "pidstat -u 1", "vmstat 1 6", "iostat 6 1",
		"top -b -n1 -n 0", "iostat 1 0", "mpstat 1 0", "vmstat 0 1", "ps -o pid -o pid", "top -b -n1 -n2", "top -b -n 4", "top -b -n4", "top -b -n1 x", "top -b -n1 -d 1", "uptime -p",
		"free -s 1", "mpstat 6 1", "mpstat 1 1 1", "pidstat -p 1,x", "pidstat -e", "vmstat -S g", "iostat -o JSON",
		"ls -R", "ls /etc", "ls /root/results/../..", "ls /root/results /root/results /root/results", "pstree root",
		"pstree 1 2", "ps é", "cat /root/results/é", "ps \x7f", "ps \x01", "",
		"ps" + strings.Repeat(" -e", 32),
		"ps -o " + strings.Repeat("x", 5<<10),
		"ps -o " + strings.Repeat("x", 65),
	} {
		if l.Match(strings.Fields(cmd)) {
			t.Errorf("Match(%.60q) = true", cmd)
		}
	}
	// Match does not depend on the caller's splitting: a word with a space or a control character is refused.
	for _, argv := range [][]string{{"ps", "-o", "a b"}, {"ps", "-o", "a\nb"}, {"ps", ""}} {
		if l.Match(argv) {
			t.Errorf("Match(%q) = true", argv)
		}
	}
	var many []string
	for range 4 {
		many = append(many, "/root/results/"+strings.Repeat("x", 64))
	}
	if !l.Match(append([]string{"cat"}, many...)) {
		t.Error("four result files must be admitted")
	}
}

func TestRegistryAdmits(t *testing.T) {
	l := ceiling(t)
	for _, cmd := range []string{
		"ps", "ps -ef", "ps -eo pid,ppid,stat,cmd", "ps -e -L -T -H -f -A --forest", "ps -p 1 --ppid 2 --sort %cpu",
		"pstree", "pstree -p 1", "pstree -a -s -u -T", "top -b -n1", "top -b -n3", "top -b -n2 -H -p 1", "vmstat", "iostat -x", "pidstat", "mpstat",
		"cat /sys/fs/cgroup/cpu.stat", "cat /sys/fs/cgroup/memory.current /sys/fs/cgroup/cgroup.procs", "uptime", "free -m -h -k -w",
		"mpstat -P ALL 1 1", "mpstat -u 5 5", "pidstat -u 1 3", "pidstat -r -d -w -t -h -p 1,2,3", "pidstat -p ALL",
		"vmstat -w -S M 1 2", "iostat -x -z -k -m 1 1", "cat /proc/loadavg /proc/1/status", "cat /proc/self/cgroup",
		"cat /proc/pressure/io", "cat /proc/schedstat /proc/interrupts /proc/softirqs /proc/vmstat",
		"cat /sys/fs/cgroup/lab/cpu.stat", "cat /sys/fs/cgroup/a/b/c/d/memory.events", "cat /root/results/answer.txt",
		"ls", "ls -la /root/results", "ls -l -a /root/results/a /root/results/b",
	} {
		if !l.Match(strings.Fields(cmd)) {
			t.Errorf("Match(%q) = false", cmd)
		}
	}
}

func TestCourseCannotWiden(t *testing.T) {
	for _, entry := range []string{
		"pidstat -e ...", "pidstat -e", "curl ...", "curl", "sh -c", "timeout ...", "/bin/ps", "PS", "... ps", "...",
		"", "   ", "ps ... -e", "ps aux", "ps --", "ps $HOME", "ps é", "cat /etc/*", "cat /proc/1/*", "cat /proc/kcore",
		"cat /proc/* -v", "ps /proc/*", "top -n1", "top -b -n4", "top -b -d1 ...", "mpstat 9", "ls /etc", "uptime -p",
		"ps " + strings.Repeat("-e ", 100), strings.Repeat("x", 257),
	} {
		if _, err := ParsePattern(entry); err == nil {
			t.Errorf("ParsePattern(%.60q): want error", entry)
		}
	}
	if _, err := ParsePattern("curl ..."); err == nil || !strings.Contains(err.Error(), `command "curl" is not in core's read-only registry`) {
		t.Errorf("err = %v", err)
	}
}

func TestCourseNarrows(t *testing.T) {
	l, err := Parse([]string{"top -b -n1", "ps -o ...", "pstree -p ...", "cat /proc/uptime", "free -m", "top -H ..."})
	if err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]bool{
		"top -b -n1": true, "top -b -n1 -H": false, "top -b": false, "top -H -b -n1": true, "top -H -b": false, "top -H": false,
		"ps -o pid": true, "ps -o pid -e": true, "ps -e -o pid": false, "ps": false, "ps -o": false,
		"pstree -p": true, "pstree -p 1": true, "pstree": false,
		"cat /proc/uptime": true, "cat /proc/loadavg": false, "cat /proc/uptime /proc/uptime": false,
		"free -m": true, "free": false, "free -m -w": false,
	} {
		if got := l.Match(strings.Fields(cmd)); got != want {
			t.Errorf("Match(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestConceptList(t *testing.T) {
	l, err := Parse(concept)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.Strings(), concept) {
		t.Errorf("Strings() = %q", l.Strings())
	}
	// A command name alone admits all the registry does.
	for cmd, want := range map[string]bool{
		"ps": true, "ps -eo pid,ppid,stat,comm": true, "pstree -p 1": true, "top -b -n1": true, "top -b -n2": false,
		"cat /proc/loadavg /proc/1/status": true, "cat /sys/fs/cgroup/lab/cpu.stat": true, "uptime": true,
		"pidstat -u 1 3": true, "mpstat -P ALL 1 1": true, "cat /root/results/a": false, "free": false,
		"pidstat -e sh": false,
	} {
		if got := l.Match(strings.Fields(cmd)); got != want {
			t.Errorf("Match(%q) = %v, want %v", cmd, got, want)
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
	if _, err := Parse(slices.Repeat([]string{"ps"}, 64)); err != nil {
		t.Errorf("64 patterns: %v", err)
	}
	if _, err := Parse(slices.Repeat([]string{"ps"}, 65)); err == nil || !strings.Contains(err.Error(), "show_allowlist") {
		t.Errorf("65 patterns: %v", err)
	}
}

func TestBuiltin(t *testing.T) {
	for cmd, want := range map[string]bool{
		"cat /root/results/tree.txt":          true,
		"cat /root/results/a /root/results/b": true,
		"cat /root/results/a/b":               false,
		"cat /root/results/":                  false,
		"cat /root/results/..":                false,
		"cat /root/results/a /etc/passwd":     false,
		"cat /root/results/a /proc/loadavg":   false,
		"cat /etc/passwd":                     false,
		"cat /proc/loadavg":                   false,
		"cat":                                 false,
		"ps":                                  false,
	} {
		if got := Builtin.Match(strings.Fields(cmd)); got != want {
			t.Errorf("Builtin.Match(%q) = %v, want %v", cmd, got, want)
		}
	}
}
