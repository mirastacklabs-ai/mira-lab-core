// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/semver"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// Installer adds and removes installed courses.
type Installer struct {
	Layout      Layout
	CoreVersion string                                                       // "dev" (or "") skips the core: check
	EmbeddedID  string                                                       // the built-in course, which cannot be installed or removed
	Get         func(ctx context.Context, url string) (io.ReadCloser, error) // https only; nil = HTTPSGet(nil)
	Now         func() time.Time                                             // nil = time.Now
	MaxBytes    int64                                                        // 0 = 256 MiB
	Warn        io.Writer                                                    // nil = discard
	BodyTimeout time.Duration                                                // one download, body included; 0 = 10 min
}

const defaultBodyTimeout = 10 * time.Minute

// Result is what Add installed.
type Result struct {
	Course   *Course
	Previous string // the version replaced, "" on a first install
}

func (i Installer) warnf(format string, args ...any) {
	if i.Warn != nil {
		_, _ = fmt.Fprintf(i.Warn, "warning: "+format+"\n", args...)
	}
}

func (i Installer) maxBytes() int64 {
	if i.MaxBytes > 0 {
		return i.MaxBytes
	}
	return defaultMaxBytes
}

// sweep deletes what killed runs left below courses/. The caller holds the lock, so nothing there is in use.
func sweep(courses string) error {
	for _, pattern := range []string{".staging-*", ".old-*"} {
		stale, err := filepath.Glob(filepath.Join(courses, pattern))
		if err != nil {
			return err
		}
		for _, p := range stale {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// refuseRdmaSource fails for a local source inside clab-mira-rdma's home, which core never reads.
func refuseRdmaSource(src Source) error {
	if src.Kind == URL {
		return nil
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(src.Ref)
	if err != nil {
		return err
	}
	if lab.InRdmaHome(abs, user, runtime.GOOS) {
		return fmt.Errorf("%s is inside the home of clab-mira-rdma: copy the course elsewhere", src.Ref)
	}
	return nil
}

// Add installs or upgrades a course. The new tree is staged and validated first, so a failure leaves an installed
// course as it was; progress is never touched. It refuses to upgrade a course that has the active lab of any context.
func (i Installer) Add(ctx context.Context, src Source) (Result, error) {
	if src.Kind == URL {
		if err := checkHTTPS(src.Ref); err != nil {
			return Result{}, err
		}
	}
	if err := refuseRdmaSource(src); err != nil {
		return Result{}, err
	}
	unlock, err := lockHome(ctx, i.Layout.Root)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	courses := i.Layout.courses()
	if err := os.MkdirAll(courses, 0o755); err != nil {
		return Result{}, err
	}
	if err := sweep(courses); err != nil {
		return Result{}, err
	}
	staging, err := os.MkdirTemp(courses, ".staging-*")
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(staging) }() // gone already after a successful swap
	if err := i.stage(ctx, src, staging); err != nil {
		return Result{}, err
	}
	m, err := i.validate(staging)
	if err != nil {
		return Result{}, err
	}
	info, err := json.Marshal(sourceInfo{Source: recorded(src), Version: m.Version, Installed: i.now().UTC().Format(time.RFC3339)})
	if err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(staging, sourceFile), append(info, '\n'), 0o644); err != nil {
		return Result{}, err
	}
	if err := os.Chmod(staging, 0o755); err != nil { // MkdirTemp makes it private
		return Result{}, err
	}
	if _, err := os.Lstat(i.Layout.Content(m.ID)); err == nil { // an upgrade
		if err := i.refuseActive(m.ID); err != nil {
			return Result{}, err
		}
	}
	previous, err := i.swap(m.ID, staging)
	if err != nil {
		return Result{}, err
	}
	return Result{Course: loadInstalled(i.Layout, m.ID, i.CoreVersion), Previous: previous}, nil
}

func (i Installer) now() time.Time {
	if i.Now != nil {
		return i.Now()
	}
	return time.Now()
}

// Check validates a course source exactly as Add would and installs nothing; it needs no Layout. The course is read
// from a temporary copy that is gone on return: its Dashboards are nil and the files of its Labs cannot be read.
func (i Installer) Check(ctx context.Context, src Source) (*Course, error) {
	if src.Kind == URL {
		if err := checkHTTPS(src.Ref); err != nil {
			return nil, err
		}
	}
	if err := refuseRdmaSource(src); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "mira-check-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	staging := filepath.Join(tmp, "content")
	if err := os.Mkdir(staging, 0o755); err != nil {
		return nil, err
	}
	if err := i.stage(ctx, src, staging); err != nil {
		return nil, err
	}
	m, err := i.validate(staging)
	if err != nil {
		return nil, err
	}
	co := loadContent(staging, m.ID, i.CoreVersion)
	if co.Err != nil {
		return nil, co.Err
	}
	co.Source, co.Dashboards = recorded(src), nil
	return co, nil
}

// recorded is the source as saved and shown: a URL without its credentials.
func recorded(src Source) string {
	if u, err := url.Parse(src.Ref); src.Kind == URL && err == nil {
		return redact(u)
	}
	return src.Ref
}

// stage fills the empty directory staging from src.
func (i Installer) stage(ctx context.Context, src Source, staging string) error {
	root, err := os.OpenRoot(staging)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	switch src.Kind {
	case Dir:
		return copyDir(ctx, src.Ref, root, i.maxBytes())
	case Tarball:
		return extractTar(ctx, src.Ref, root, i.maxBytes())
	case URL:
		file, err := i.download(ctx, src.Ref, filepath.Dir(staging))
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(file) }()
		return extractTar(ctx, file, root, i.maxBytes())
	}
	return fmt.Errorf("unknown source kind %d", src.Kind)
}

// download saves url to a temporary file in dir and returns its path.
func (i Installer) download(ctx context.Context, url, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(i.BodyTimeout, defaultBodyTimeout))
	defer cancel()
	get := i.Get
	if get == nil {
		get = HTTPSGet(nil)
	}
	body, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	f, err := os.CreateTemp(dir, ".staging-*.tar.gz")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, newCapReader(body, archiveLimit(i.maxBytes())))
	if err := errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("download: %w", err)
	}
	return f.Name(), nil
}

// validate applies the rules of Open, the core: constraint and the built-in id to the staged tree.
func (i Installer) validate(staging string) (*labspec.CourseManifest, error) {
	m, err := labspec.LoadCourseManifest(os.DirFS(staging))
	var fields *labspec.FieldError
	if err != nil && (m == nil || !errors.As(err, &fields)) {
		return nil, err
	}
	// Before the fields and the labs: a course for a newer core may use values and lab.yaml keys this one does not know.
	if err := i.checkCore(m); err != nil {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if m.ID == i.EmbeddedID {
		return nil, fmt.Errorf("course id %q is the built-in course of this binary; it cannot be installed", m.ID)
	}
	if _, err := loadLabs(staging, m.ID); err != nil {
		return nil, err
	}
	return m, nil
}

func (i Installer) checkCore(m *labspec.CourseManifest) error {
	if m.Core == "" {
		return nil
	}
	if i.CoreVersion == "dev" || i.CoreVersion == "" {
		i.warnf("dev build: core version not checked (%s wants %s)", m.ID, m.Core)
		return nil
	}
	v, err := semver.Parse(i.CoreVersion)
	if err != nil {
		return fmt.Errorf("core version: %w", err)
	}
	c, err := semver.ParseConstraint(m.Core)
	if err != nil {
		return err
	}
	if !c.Allows(v) {
		return fmt.Errorf("%s needs mira-lab-core %s; this is %s", m.ID, c, i.CoreVersion)
	}
	return nil
}

// discard moves p out of the way in one step, then deletes it. It returns the function that deletes, and the new
// path, from which the caller may move it back.
func (i Installer) discard(p string) (moved string, remove func(), err error) {
	trash, err := os.MkdirTemp(i.Layout.courses(), ".old-*")
	if err != nil {
		return "", nil, err
	}
	moved = filepath.Join(trash, "old")
	if err := os.Rename(p, moved); err != nil {
		_ = os.Remove(trash)
		return "", nil, err
	}
	return moved, func() {
		if err := os.RemoveAll(trash); err != nil {
			i.warnf("could not delete %s: %v", trash, err)
		}
	}, nil
}

// swap makes staging the content of course id and returns the version it replaced.
func (i Installer) swap(id, staging string) (previous string, err error) {
	dir, content := i.Layout.CourseDir(id), i.Layout.Content(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	var old string
	remove := func() {}
	switch _, err := os.Lstat(content); {
	case err == nil:
		previous = installedVersion(content)
		if old, remove, err = i.discard(content); err != nil {
			return "", err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return "", err
	}
	if err := os.Rename(staging, content); err != nil {
		if old != "" {
			if failed := i.restore(old, content, err); failed != nil {
				return "", failed
			}
			remove()
		}
		_ = os.Remove(dir) // only if empty
		return "", err
	}
	remove()
	return previous, nil
}

// restore moves the previous install old back to content after the swap failed with cause; nil means it is back. If it
// cannot, the install is kept beside content, where the next add does not sweep it.
func (i Installer) restore(old, content string, cause error) error {
	back := os.Rename(old, content)
	if back == nil {
		return nil
	}
	kept, err := os.MkdirTemp(filepath.Dir(content), "content.previous-*")
	if err == nil {
		err = os.Rename(old, filepath.Join(kept, "content"))
	}
	if err != nil {
		return errors.Join(cause, back, fmt.Errorf("the previous install is left in %s, which the next add deletes: %w", old, err))
	}
	var link *os.LinkError
	if errors.As(back, &link) { // its paths name the directory the install has left
		back = link.Err
	}
	return errors.Join(cause, fmt.Errorf("the previous install is kept in %s: %w", filepath.Join(kept, "content"), back))
}

func installedVersion(content string) string {
	if v := readSource(content).Version; v != "" {
		return v
	}
	if m, err := labspec.LoadCourseManifest(os.DirFS(content)); err == nil {
		return m.Version
	}
	return "unknown"
}

// Remove uninstalls a course. It keeps progress.json unless purge, and refuses while the course has the active lab of
// any docker context.
func (i Installer) Remove(ctx context.Context, id string, purge bool) error {
	id = strings.ToLower(id)
	if id == i.EmbeddedID && id != "" {
		return fmt.Errorf("%s is the built-in course of this binary; it cannot be removed", id)
	}
	if err := labspec.ValidCourseID(id); err != nil { // also keeps the paths below courses/
		return err
	}
	unlock, err := lockHome(ctx, i.Layout.Root)
	if err != nil {
		return err
	}
	defer unlock()
	target := i.Layout.Content(id)
	if purge {
		target = i.Layout.CourseDir(id)
	}
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("course %q is not installed", id)
	} else if err != nil {
		return err
	}
	if err := i.refuseActive(id); err != nil {
		return err
	}
	_, remove, err := i.discard(target)
	if err != nil {
		return err
	}
	remove()
	if !purge {
		_ = os.Remove(i.Layout.CourseDir(id)) // only if no progress is left
	}
	current, err := os.ReadFile(i.Layout.Current())
	if errors.Is(err, fs.ErrNotExist) || err == nil && strings.TrimSpace(string(current)) != id {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Remove(i.Layout.Current())
}

// refuseActive fails if a lab of course id is running. An unreadable state file also refuses: it may hold one.
func (i Installer) refuseActive(id string) error {
	data, err := os.ReadFile(i.Layout.State())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st struct {
		Active map[string]struct{ Lab, Course string } `json:"active"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("%s is corrupt (%w); remove it and run `mira lab stop`", i.Layout.State(), err)
	}
	for _, a := range st.Active {
		if a.Course == id {
			return fmt.Errorf("stop the active lab %s/%s first", id, a.Lab)
		}
	}
	return nil
}
