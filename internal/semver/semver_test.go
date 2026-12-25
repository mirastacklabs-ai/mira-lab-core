// SPDX-License-Identifier: Apache-2.0

package semver

import "testing"

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Version
		ok   bool
	}{
		{"0.2.0", Version{Minor: 2}, true},
		{"v1.2.3", Version{Major: 1, Minor: 2, Patch: 3}, true},
		{"1.2.3-rc.1", Version{Major: 1, Minor: 2, Patch: 3, Pre: "rc.1"}, true},
		{"1.2.3+abc", Version{Major: 1, Minor: 2, Patch: 3}, true},
		{"1.2.3+a.b-c.01", Version{Major: 1, Minor: 2, Patch: 3}, true},
		{"1.2.3-rc+a.b", Version{Major: 1, Minor: 2, Patch: 3, Pre: "rc"}, true},
		{"1.2.3+a..b", Version{}, false},
		{"1.2.3+.", Version{}, false},
		{"1.2.3+a.", Version{}, false},
		{"1.2.3+", Version{}, false},
		{"1.0", Version{}, false},
		{"x", Version{}, false},
		{"01.2.3", Version{}, false},
		{"", Version{}, false},
		{"1.2.3-", Version{}, false},
		{"1.2.-3", Version{}, false},
		{"1.2.3-01", Version{}, false},
		{"1.2.3-rc.01", Version{}, false},
		{"1.2.3-0", Version{Major: 1, Minor: 2, Patch: 3, Pre: "0"}, true},
		{"1.2.3-0a", Version{Major: 1, Minor: 2, Patch: 3, Pre: "0a"}, true},
		{"1.2.3--5", Version{Major: 1, Minor: 2, Patch: 3, Pre: "-5"}, true},
	} {
		got, err := Parse(tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v, ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

func TestCompare(t *testing.T) {
	for _, tc := range []struct{ lo, hi string }{
		{"1.2.3-rc.1", "1.2.3"},
		{"1.2.3-alpha", "1.2.3-beta"},
		{"1.2.3-2", "1.2.3-10"},
		{"0.9.9", "0.10.0"},
		{"1.2.3-1", "1.2.3-alpha"},
		{"1.2.3-rc", "1.2.3-rc.1"},
		{"1.2.3-9", "1.2.3--5"},
	} {
		lo, hi := mustParse(t, tc.lo), mustParse(t, tc.hi)
		if Compare(lo, hi) != -1 || Compare(hi, lo) != 1 || Compare(lo, lo) != 0 {
			t.Errorf("want %s < %s", tc.lo, tc.hi)
		}
	}
}

func TestConstraint(t *testing.T) {
	for _, tc := range []struct {
		c             string
		allow, refuse []string
	}{
		{">=0.2.0", []string{"0.2.0", "0.3.0"}, []string{"0.1.9"}},
		{">=0.2.0, <1.0.0", []string{"0.9.9"}, []string{"1.0.0", "0.1.0"}},
		{"=0.2.0", []string{"0.2.0"}, []string{"0.2.1"}},
		{">0.2.0", []string{"0.2.1"}, []string{"0.2.0"}},
		{"<=0.2.0", []string{"0.2.0"}, []string{"0.2.1"}},
		{"", []string{"0.0.1", "99.0.0"}, nil},
	} {
		c, err := ParseConstraint(tc.c)
		if err != nil {
			t.Fatalf("ParseConstraint(%q): %v", tc.c, err)
		}
		if c.String() != tc.c {
			t.Errorf("String() = %q, want %q", c.String(), tc.c)
		}
		for _, v := range tc.allow {
			if !c.Allows(mustParse(t, v)) {
				t.Errorf("%q should allow %s", tc.c, v)
			}
		}
		for _, v := range tc.refuse {
			if c.Allows(mustParse(t, v)) {
				t.Errorf("%q should refuse %s", tc.c, v)
			}
		}
	}
	for _, bad := range []string{"~1.0", ">= ", "=>1.0.0", "1.0.0", ">=1.0.0,"} {
		if _, err := ParseConstraint(bad); err == nil {
			t.Errorf("ParseConstraint(%q): want error", bad)
		}
	}
}

func mustParse(t *testing.T, s string) Version {
	t.Helper()
	v, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
