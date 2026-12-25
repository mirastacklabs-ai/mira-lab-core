// SPDX-License-Identifier: Apache-2.0

// Package semver implements the little of semver 2.0 that course.yaml needs:
// versions, precedence and AND-ed comparison constraints.
package semver

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Version is a parsed semantic version. Build metadata is dropped.
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

var versionRE = regexp.MustCompile(`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// Parse reads MAJOR.MINOR.PATCH[-pre][+build], with an optional "v" prefix.
func Parse(s string) (Version, error) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("invalid version %q (want MAJOR.MINOR.PATCH)", s)
	}
	var n [3]int
	for i := range n {
		var err error
		if n[i], err = strconv.Atoi(m[i+1]); err != nil {
			return Version{}, fmt.Errorf("invalid version %q: %w", s, err)
		}
	}
	for _, id := range strings.Split(m[4], ".") {
		if len(id) > 1 && id[0] == '0' && numeric(id) {
			return Version{}, fmt.Errorf("invalid version %q: numeric prerelease identifier %q has a leading zero", s, id)
		}
	}
	return Version{Major: n[0], Minor: n[1], Patch: n[2], Pre: m[4]}, nil
}

// Compare returns -1, 0 or 1 by semver 2.0 precedence.
func Compare(a, b Version) int {
	if c := cmp.Or(cmp.Compare(a.Major, b.Major), cmp.Compare(a.Minor, b.Minor), cmp.Compare(a.Patch, b.Patch)); c != 0 {
		return c
	}
	switch { // a prerelease sorts before its release
	case a.Pre == b.Pre:
		return 0
	case a.Pre == "":
		return 1
	case b.Pre == "":
		return -1
	}
	as, bs := strings.Split(a.Pre, "."), strings.Split(b.Pre, ".")
	for i := range min(len(as), len(bs)) {
		if c := compareIdent(as[i], bs[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

// numeric reports whether a prerelease identifier is a number: digits only, so "-5" is a word.
func numeric(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// compareIdent compares prerelease identifiers: numbers numerically and below words.
func compareIdent(a, b string) int {
	x, y := numeric(a), numeric(b)
	switch {
	case x && y: // no leading zeros, so the longer number is the larger one
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	case x:
		return -1
	case y:
		return 1
	}
	return strings.Compare(a, b)
}

type clause struct {
	op string
	v  Version
}

// Constraint is an AND of clauses; the empty constraint allows any version.
type Constraint []clause

// ParseConstraint reads ">=0.2.0, <1.0.0"; the operators are >= > <= < =.
func ParseConstraint(s string) (Constraint, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var c Constraint
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		i := strings.IndexFunc(part, func(r rune) bool { return !strings.ContainsRune("<>=", r) })
		if i < 0 {
			return nil, fmt.Errorf("invalid constraint %q", s)
		}
		op := part[:i]
		switch op {
		case ">=", ">", "<=", "<", "=":
		default:
			return nil, fmt.Errorf("invalid constraint %q: want >=, >, <=, < or =", s)
		}
		v, err := Parse(strings.TrimSpace(part[i:]))
		if err != nil {
			return nil, fmt.Errorf("invalid constraint %q: %w", s, err)
		}
		c = append(c, clause{op, v})
	}
	return c, nil
}

// Allows reports whether v satisfies every clause.
func (c Constraint) Allows(v Version) bool {
	for _, cl := range c {
		d := Compare(v, cl.v)
		var ok bool
		switch cl.op {
		case ">=":
			ok = d >= 0
		case ">":
			ok = d > 0
		case "<=":
			ok = d <= 0
		case "<":
			ok = d < 0
		case "=":
			ok = d == 0
		}
		if !ok {
			return false
		}
	}
	return true
}

// String renders the constraint as written in course.yaml.
func (c Constraint) String() string {
	parts := make([]string, len(c))
	for i, cl := range c {
		v := fmt.Sprintf("%d.%d.%d", cl.v.Major, cl.v.Minor, cl.v.Patch)
		if cl.v.Pre != "" {
			v += "-" + cl.v.Pre
		}
		parts[i] = cl.op + v
	}
	return strings.Join(parts, ", ")
}
