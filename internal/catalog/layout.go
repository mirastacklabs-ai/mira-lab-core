// SPDX-License-Identifier: Apache-2.0

// Package catalog knows core's home: the installed courses plus the optional embedded one, the current course,
// lab-name resolution, and install and remove.
package catalog

import "path/filepath"

// embeddedDir is the directory under courses/ reserved for the embedded course's progress. It is never a course.
const embeddedDir = "_embedded"

// Layout names the files below core's home ($MIRA_LAB_HOME).
type Layout struct{ Root string }

// State is the global lab state file.
func (l Layout) State() string { return filepath.Join(l.Root, "state.json") }

// Current is the file naming the selected course.
func (l Layout) Current() string { return filepath.Join(l.Root, "current") }

func (l Layout) courses() string { return filepath.Join(l.Root, "courses") }

// CourseDir is the directory of one course.
func (l Layout) CourseDir(id string) string { return filepath.Join(l.courses(), id) }

// Content is the installed course itself; an upgrade swaps it.
func (l Layout) Content(id string) string { return filepath.Join(l.CourseDir(id), "content") }

// Progress is the course's progress file; it outlives upgrades and removal.
func (l Layout) Progress(id string) string { return filepath.Join(l.CourseDir(id), "progress.json") }
