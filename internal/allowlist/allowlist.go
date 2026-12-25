// SPDX-License-Identifier: Apache-2.0

// Package allowlist says what a tutor's `show` may run. It allows by construction: core's registry (registry.go)
// spells out every command, flag and argument, and a course only narrows it. One parser serves validation (at install)
// and matching (at call), so a pattern that installs is a pattern that matches.
//
// A course pattern is space-separated words, the first a command of the registry. The name alone admits all the
// registry does for it. With more words the command line must be exactly those, except that a final "..." stands for
// any further arguments the registry admits, and, for cat, a final "/proc/*" or "/root/results/*" for one or more
// files of that kind.
package allowlist

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	// rest is the final pattern word that admits further arguments.
	rest = "..."

	maxPatterns     = 64
	maxPatternBytes = 256
	maxWords        = 32
	maxArgvBytes    = 4 << 10
)

// fileKinds are the final words of a cat pattern that stand for files of a kind.
var fileKinds = map[string]ArgKind{"/proc/*": ProcFile, resultsRoot + "/*": ResultsFile}

// Pattern is one parsed entry.
type Pattern struct{ words []string }

// List admits what any of its patterns admits.
type List []Pattern

// Builtin is what every tutor may run: reading files of the results directory.
var Builtin = List{{words: []string{"cat", resultsRoot + "/*"}}}

// ParsePattern reads one entry.
func ParsePattern(entry string) (Pattern, error) {
	if len(entry) > maxPatternBytes {
		return Pattern{}, fmt.Errorf("pattern is longer than %d bytes", maxPatternBytes)
	}
	words := strings.Fields(entry)
	if len(words) == 0 {
		return Pattern{}, errors.New("empty pattern")
	}
	spec, ok := registry[words[0]]
	if !ok {
		return Pattern{}, fmt.Errorf("command %q is not in core's read-only registry", words[0])
	}
	if len(words) == 1 {
		return Pattern{words}, nil
	}
	tail := words[1:]
	switch last := tail[len(tail)-1]; {
	case last == rest:
		return Pattern{words}, spec.prefix(tail[:len(tail)-1])
	case words[0] == "cat" && fileKinds[last] != NoArg:
		// One file of the kind stands for the glob.
		sample := map[ArgKind]string{ProcFile: "/proc/uptime", ResultsFile: resultsRoot + "/x"}[fileKinds[last]]
		tail = append(slices.Clone(tail[:len(tail)-1]), sample)
	}
	if !spec.admits(tail) {
		return Pattern{}, fmt.Errorf("core's registry does not admit these arguments of %s", words[0])
	}
	return Pattern{words}, nil
}

// prefix checks the words before a "...": the rest may still supply a value, a positional or a required flag.
func (s Spec) prefix(args []string) error {
	pos := 0
	for i := 0; i < len(args); i++ {
		k, flag := s.Flags[args[i]]
		switch {
		case flag && k != NoArg && i+1 < len(args):
			if i++; !k.admits(args[i]) {
				return fmt.Errorf("core's registry does not admit %q as the value of %s", args[i], args[i-1])
			}
		case flag:
		default:
			if pos++; pos > s.MaxPos || !s.Pos.admits(args[i]) {
				return fmt.Errorf("core's registry does not admit %q", args[i])
			}
		}
	}
	return nil
}

// Parse reads the show_allowlist of a course; it returns every bad entry.
func Parse(entries []string) (List, error) {
	if len(entries) > maxPatterns {
		return nil, fmt.Errorf("show_allowlist: more than %d patterns", maxPatterns)
	}
	var l List
	var errs []error
	for i, e := range entries {
		p, err := ParsePattern(e)
		if err != nil {
			errs = append(errs, fmt.Errorf("show_allowlist[%d] %q: %w", i, e, err))
			continue
		}
		l = append(l, p)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return l, nil
}

// Match reports whether argv is of the registry and a pattern admits it. It relies on no earlier check of the caller.
func (l List) Match(argv []string) bool {
	if !printable(argv) {
		return false
	}
	spec, ok := registry[argv[0]]
	return ok && spec.admits(argv[1:]) && slices.ContainsFunc(l, func(p Pattern) bool { return p.match(argv) })
}

// printable bounds argv: at most maxWords words and maxArgvBytes in all, each of printable ASCII without spaces.
func printable(argv []string) bool {
	if len(argv) == 0 || len(argv) > maxWords {
		return false
	}
	size := 0
	for _, a := range argv {
		if size += len(a); a == "" || size > maxArgvBytes ||
			strings.ContainsFunc(a, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
			return false
		}
	}
	return true
}

// match narrows an argv the registry already admits.
func (p Pattern) match(argv []string) bool {
	words := p.words
	if argv[0] != words[0] {
		return false
	}
	if len(words) == 1 {
		return true
	}
	last := words[len(words)-1]
	head := words[:len(words)-1]
	if last == rest {
		return len(argv) >= len(head) && slices.Equal(argv[:len(head)], head)
	}
	if k := fileKinds[last]; k != NoArg && words[0] == "cat" {
		return len(argv) > len(head) && slices.Equal(argv[:len(head)], head) &&
			!slices.ContainsFunc(argv[len(head):], func(a string) bool { return !k.admits(a) })
	}
	return slices.Equal(argv, words)
}

// Strings returns the patterns as written, with single spaces.
func (l List) Strings() []string {
	var out []string
	for _, p := range l {
		out = append(out, strings.Join(p.words, " "))
	}
	return out
}
