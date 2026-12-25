// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

type match struct {
	course *Course
	lab    *labspec.Lab
}

// matches returns the labs of co that name (lowercase) means: the one with that id, else those with that alias.
func matches(co *Course, name string) []match {
	var byAlias []match
	for _, l := range co.Labs {
		if strings.ToLower(l.ID) == name {
			return []match{{co, l}}
		}
		if l.Alias() == name {
			byAlias = append(byAlias, match{co, l})
		}
	}
	return byAlias
}

// Resolve finds the lab that name means: "<course>/<lab>", or a bare id or alias that is unique among the usable
// courses or, if several have it, that the current course has. It never guesses.
func (c *Catalog) Resolve(name string) (*Course, *labspec.Lab, error) {
	n := strings.ToLower(name)
	courses := c.Courses
	var found []match
	if id, labName, qualified := strings.Cut(n, "/"); qualified {
		co, err := c.Get(id)
		if err != nil {
			return nil, nil, err
		}
		if co.Err != nil {
			return nil, nil, fmt.Errorf("course %s is broken: %w", co.ID, co.Err)
		}
		courses = []*Course{co}
		found = matches(co, labName)
	} else {
		if _, err := c.selected(); err != nil {
			return nil, nil, err
		}
		for _, co := range courses {
			if co.Err == nil {
				found = append(found, matches(co, n)...)
			}
		}
		if len(found) > 1 {
			cur, err := c.Current()
			switch {
			case errors.Is(err, ErrNoCourse):
			case err != nil:
				return nil, nil, err
			default:
				if own := matches(cur, n); len(own) == 1 {
					found = own
				}
			}
		}
	}
	switch len(found) {
	case 1:
		return found[0].course, found[0].lab, nil
	case 0:
		var all []string
		for _, co := range courses {
			if co.Err == nil {
				for _, l := range co.Labs {
					all = append(all, l.QualifiedID())
				}
			}
		}
		return nil, nil, fmt.Errorf("unknown lab %q (available: %s); see mira lab list --all", name, strings.Join(all, ", "))
	}
	var ids []string
	for _, m := range found {
		ids = append(ids, m.lab.QualifiedID())
	}
	return nil, nil, fmt.Errorf("ambiguous lab %q: %s; name it as <course>/<lab>", name, strings.Join(ids, ", "))
}
