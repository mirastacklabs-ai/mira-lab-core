// SPDX-License-Identifier: Apache-2.0

// Package allowlist parses and matches the `show` patterns of course tutors. One parser serves validation (at install)
// and matching (at call), so a pattern that installs is a pattern that matches.
//
// A pattern is space-separated words: a literal command name, then literals, absolute-path globs (path.Match) or a
// final "..." (any further plain arguments, none of them an output option).
package allowlist

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// rest is the final pattern word that admits further arguments.
const rest = "..."

var (
	commandRe = regexp.MustCompile(`^[a-z][a-z0-9._+-]*$`)
	literalRe = regexp.MustCompile(`^[A-Za-z0-9_.,:=%+/@-]+$`)
	globRe    = regexp.MustCompile(`^/[A-Za-z0-9_.,:=%+/@*?\[\]^-]*$`)
	// restRe is an argument admitted by "...": a word, or a flag with one or two dashes.
	restRe = regexp.MustCompile(`^-{0,2}[A-Za-z0-9][A-Za-z0-9_.,:=%+/-]*$`)
)

// denied are shells, launchers and commands that write or change state.
var denied = []string{
	"sh", "bash", "dash", "zsh", "env", "sudo", "su", "xargs", "find", "nsenter", "chroot",
	"rm", "mv", "cp", "dd", "tee", "ln", "chmod", "chown", "mkdir", "touch", "truncate",
	"kill", "pkill", "killall", "sed", "awk", "perl", "python", "python3", "strace", "gdb",
	"docker", "mount", "umount", "sysctl", "modprobe",
}

// Pattern is one parsed entry.
type Pattern struct{ words []string }

// List admits what any of its patterns admits.
type List []Pattern

// Builtin is what every tutor may run: reading one file of the results directory.
var Builtin = List{{words: []string{"cat", "/root/results/*"}}}

// ParsePattern reads one entry.
func ParsePattern(entry string) (Pattern, error) {
	words := strings.Fields(entry)
	if len(words) == 0 {
		return Pattern{}, errors.New("empty pattern")
	}
	switch cmd := words[0]; {
	case !commandRe.MatchString(cmd):
		return Pattern{}, fmt.Errorf("%q is not a plain command name", cmd)
	case slices.Contains(denied, cmd):
		return Pattern{}, fmt.Errorf("%q is not allowed: it runs other commands or changes state", cmd)
	}
	for i, w := range words[1:] {
		if w == rest {
			if i != len(words)-2 {
				return Pattern{}, errors.New(`"..." must be the last word`)
			}
			continue
		}
		if err := checkWord(w); err != nil {
			return Pattern{}, err
		}
	}
	return Pattern{words}, nil
}

func checkWord(w string) error {
	switch {
	case strings.Contains(w, ".."):
		return fmt.Errorf(`%q contains ".."`, w)
	case literalRe.MatchString(w):
		return nil
	case !globRe.MatchString(w):
		return fmt.Errorf("%q has a character that is not allowed, or is a glob that is not an absolute path", w)
	}
	if _, err := path.Match(w, w); err != nil {
		return fmt.Errorf("%q: %w", w, err)
	}
	return nil
}

// Parse reads the show_allowlist of a course; it returns every bad entry.
func Parse(entries []string) (List, error) {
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

// Match reports whether a pattern admits argv. The caller has already refused shell metacharacters.
func (l List) Match(argv []string) bool {
	return slices.ContainsFunc(l, func(p Pattern) bool { return p.match(argv) })
}

func (p Pattern) match(argv []string) bool {
	words := p.words
	open := len(words) > 1 && words[len(words)-1] == rest
	if open {
		words = words[:len(words)-1]
	}
	if len(argv) < len(words) || !open && len(argv) != len(words) || len(words) == 0 || argv[0] != words[0] {
		return false
	}
	for i := 1; i < len(words); i++ {
		if !matchWord(words[i], argv[i]) {
			return false
		}
	}
	return !slices.ContainsFunc(argv[len(words):], func(a string) bool { return !restArg(a) })
}

// matchWord matches one literal or absolute-path glob. A glob never matches a path with "..", nor a directory.
func matchWord(word, arg string) bool {
	if !strings.HasPrefix(word, "/") || !strings.ContainsAny(word, "*?[") {
		return word == arg
	}
	if strings.Contains(arg, "..") || strings.HasSuffix(arg, "/") {
		return false
	}
	ok, err := path.Match(word, arg)
	return err == nil && ok
}

func restArg(a string) bool {
	return restRe.MatchString(a) && !strings.Contains(a, "..") &&
		!strings.HasPrefix(a, "-o") && !strings.HasPrefix(a, "--output")
}

// Strings returns the patterns as written, with single spaces.
func (l List) Strings() []string {
	var out []string
	for _, p := range l {
		out = append(out, strings.Join(p.words, " "))
	}
	return out
}
