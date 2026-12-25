// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/allowlist"
)

// ErrNotReadOnly is wrapped by the error for any command outside the read-only allowlist.
var ErrNotReadOnly = errors.New("show runs read-only commands only")

// ParseReadOnly splits cmd and returns its argv if a pattern of l or a built-in admits it; otherwise it returns
// ErrNotReadOnly with the patterns in effect.
func ParseReadOnly(cmd string, l allowlist.List) ([]string, error) {
	l = withBuiltin(l)
	if argv := strings.Fields(cmd); safeChars(cmd) && l.Match(argv) {
		return argv, nil
	}
	return nil, fmt.Errorf("%w; allowed: %s", ErrNotReadOnly, patternList(l))
}

// withBuiltin is what a tutor with the course patterns l may run. It never changes l.
func withBuiltin(l allowlist.List) allowlist.List {
	return append(slices.Clone(l), allowlist.Builtin...)
}

// patternList names the patterns of l for the tutor.
func patternList(l allowlist.List) string {
	return "`" + strings.Join(l.Strings(), "`, `") + "`"
}

// safeChars rejects shell metacharacters, quotes, control chars (newline,
// tab...) and anything non-ASCII.
func safeChars(s string) bool {
	for _, r := range s {
		if r < ' ' || r > '~' || strings.ContainsRune(";|&$`<>(){}\\'\"", r) {
			return false
		}
	}
	return true
}

// ShellJoin single-quotes each argument for sh -c; an embedded quote is
// written as quote, backslash, quote, quote.
func ShellJoin(argv []string) string {
	q := make([]string, len(argv))
	for i, s := range argv {
		q[i] = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}
