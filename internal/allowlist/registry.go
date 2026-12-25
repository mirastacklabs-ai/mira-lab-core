// SPDX-License-Identifier: Apache-2.0

package allowlist

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ArgKind is what a flag value or a positional argument may be.
type ArgKind int

const (
	NoArg    ArgKind = iota // a bare flag
	Int                     // up to six digits
	Count                   // an interval or a count: 1 to 5, as 0 means "for ever" or nothing
	Word                    // a list of names such as "pid,ppid" or "%cpu"; never a flag
	Unit                    // Enum(k, K, m, M)
	PIDList                 // an Int, a comma list of them, or ALL
	ProcFile                // one of the /proc and /sys/fs/cgroup files spelled out below
	// ResultsFile is a file of /root/results. It may be a symlink the learner made: the learner is root in the node,
	// so following it reaches nothing they could not read themselves. The same holds for ls, which lists what such a link
	// points at.
	ResultsFile
	CatFile // ProcFile or ResultsFile
	LsPath  // ResultsFile or /root/results itself
)

// Spec is the grammar of one command: nothing it does not spell out is admitted.
type Spec struct {
	Flags    map[string]ArgKind // exact tokens; NoArg for a bare flag, else the kind of the next word
	Pos      ArgKind            // the kind of the positional arguments
	MinPos   int
	MaxPos   int
	Required []string // flags that must be given
	OneOf    []string // exactly one of these flags must be given
	Paired   bool     // positionals are none or all MaxPos of them: an interval never comes without its count
}

func bare(flags ...string) map[string]ArgKind {
	m := make(map[string]ArgKind, len(flags))
	for _, f := range flags {
		m[f] = NoArg
	}
	return m
}

func with(m map[string]ArgKind, flag string, k ArgKind) map[string]ArgKind {
	m[flag] = k
	return m
}

// registry is every command `show` can run: each form only reads and none runs another program. A flag that would
// (pidstat -e) is simply not listed.
var registry = map[string]Spec{
	"ps": {Flags: with(with(with(with(with(bare("-e", "-f", "-ef", "-A", "-L", "-T", "-H", "--forest"),
		"-o", Word), "-eo", Word), "-p", Int), "--ppid", Int), "--sort", Word)},
	"pstree": {Flags: bare("-p", "-a", "-s", "-u", "-T"), Pos: Int, MaxPos: 1},
	// Batch mode with a count only, so that it ends.
	"top": {Flags: with(bare("-b", "-H", "-n1", "-n2", "-n3"), "-p", Int),
		Required: []string{"-b"}, OneOf: []string{"-n1", "-n2", "-n3"}},
	"uptime":  {},
	"free":    {Flags: bare("-m", "-h", "-k", "-w")},
	"mpstat":  {Flags: with(bare("-u"), "-P", Word), Pos: Count, MaxPos: 2, Paired: true},
	"pidstat": {Flags: with(bare("-u", "-r", "-d", "-w", "-t", "-h"), "-p", PIDList), Pos: Count, MaxPos: 2, Paired: true},
	"vmstat":  {Flags: with(bare("-w"), "-S", Unit), Pos: Count, MaxPos: 2, Paired: true},
	"iostat":  {Flags: bare("-x", "-z", "-k", "-m"), Pos: Count, MaxPos: 2, Paired: true},
	"cat":     {Pos: CatFile, MinPos: 1, MaxPos: 4},
	"ls":      {Flags: bare("-l", "-a", "-la"), Pos: LsPath, MaxPos: 2},
}

var (
	intRe     = regexp.MustCompile(`^[0-9]{1,6}$`)
	wordRe    = regexp.MustCompile(`^[A-Za-z0-9_,%.:=+-]{1,64}$`)
	pidListRe = regexp.MustCompile(`^(ALL|[0-9]{1,6}(,[0-9]{1,6})*)$`)
	nameRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	procPidRe = regexp.MustCompile(`^/proc/([0-9]{1,7}|self)/(status|stat|statm|cmdline|wchan|sched|schedstat|cgroup|io|limits|comm|stack)$`)
)

var procFiles = []string{
	"/proc/loadavg", "/proc/stat", "/proc/meminfo", "/proc/uptime", "/proc/cpuinfo", "/proc/vmstat", "/proc/schedstat",
	"/proc/interrupts", "/proc/softirqs", "/proc/pressure/cpu", "/proc/pressure/memory", "/proc/pressure/io",
}

var cgroupFiles = []string{
	"cpu.stat", "cpu.max", "cpu.weight", "memory.current", "memory.max", "memory.stat", "memory.events", "io.stat",
	"cpu.pressure", "memory.pressure", "io.pressure", "cgroup.procs",
}

const (
	cgroupRoot  = "/sys/fs/cgroup/"
	resultsRoot = "/root/results"
	maxCgroups  = 4 // most segments between the cgroup root and the file
)

// admits reports whether arg is of kind k.
func (k ArgKind) admits(arg string) bool {
	switch k {
	case Int:
		return intRe.MatchString(arg)
	case Count:
		n, err := strconv.Atoi(arg)
		return err == nil && intRe.MatchString(arg) && n >= 1 && n <= 5
	case Word:
		return wordRe.MatchString(arg) && !strings.HasPrefix(arg, "-")
	case Unit:
		return slices.Contains([]string{"k", "K", "m", "M"}, arg)
	case PIDList:
		return len(arg) <= 64 && pidListRe.MatchString(arg)
	case ProcFile:
		return procFile(arg)
	case ResultsFile:
		return resultsFile(arg)
	case CatFile:
		return procFile(arg) || resultsFile(arg)
	case LsPath:
		return arg == resultsRoot || resultsFile(arg)
	}
	return false // NoArg takes no value
}

func procFile(p string) bool {
	if slices.Contains(procFiles, p) || procPidRe.MatchString(p) {
		return true
	}
	rest, ok := strings.CutPrefix(p, cgroupRoot)
	parts := strings.Split(rest, "/")
	if !ok || len(parts) > maxCgroups+1 || !slices.Contains(cgroupFiles, parts[len(parts)-1]) {
		return false
	}
	return !slices.ContainsFunc(parts[:len(parts)-1], func(s string) bool { return !plainName(s) })
}

func resultsFile(p string) bool {
	name, ok := strings.CutPrefix(p, resultsRoot+"/")
	return ok && plainName(name)
}

// plainName is one path segment that stays where it is.
func plainName(s string) bool { return nameRe.MatchString(s) && s != "." && s != ".." }

// count is how many of s satisfy f.
func count(s []string, f func(string) bool) int {
	n := 0
	for _, v := range s {
		if f(v) {
			n++
		}
	}
	return n
}

// admits reports whether args, the words after the command name, are of the grammar. No flag is given twice.
func (s Spec) admits(args []string) bool {
	var flags []string
	given := func(f string) bool { return slices.Contains(flags, f) }
	pos := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if k, ok := s.Flags[a]; ok {
			if given(a) {
				return false
			}
			flags = append(flags, a)
			if k != NoArg {
				if i++; i == len(args) || !k.admits(args[i]) {
					return false
				}
			}
			continue
		}
		if pos++; pos > s.MaxPos || !s.Pos.admits(a) {
			return false
		}
	}
	return pos >= s.MinPos && (!s.Paired || pos == 0 || pos == s.MaxPos) &&
		(len(s.OneOf) == 0 || count(s.OneOf, given) == 1) &&
		!slices.ContainsFunc(s.Required, func(f string) bool { return !given(f) })
}
