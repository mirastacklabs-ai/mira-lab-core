// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

const (
	defaultMaxBytes = 256 << 20
	maxEntries      = 10000
)

// allowed are the only top-level names of a course that are installed.
var allowed = []string{"course.yaml", "labs", "teacher", "dashboards", "LICENSE", "README.md"}

// budget caps what one source may hold.
type budget struct {
	max, left int64
	entries   int
}

func newBudget(maxBytes int64) budget { return budget{max: maxBytes, left: maxBytes} }

func (b *budget) entry() error {
	if b.entries++; b.entries > maxEntries {
		return fmt.Errorf("the course has more than %d entries", maxEntries)
	}
	return nil
}

func (b *budget) take(n int64) error {
	if n > b.left {
		return fmt.Errorf("the course is larger than %d bytes", b.max)
	}
	b.left -= n
	return nil
}

// capReader fails, rather than ends, once r yields more than max bytes.
type capReader struct {
	r         io.Reader
	max, left int64
}

func newCapReader(r io.Reader, maxBytes int64) *capReader { return &capReader{r, maxBytes, maxBytes} }

func (c *capReader) Read(p []byte) (int, error) {
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	if int64(n) > c.left {
		return 0, fmt.Errorf("the archive is larger than %d bytes", c.max)
	}
	c.left -= int64(n)
	return n, err
}

// archiveLimit bounds a whole archive, compressed or not: the content plus tar headers and padding.
func archiveLimit(maxBytes int64) int64 { return maxBytes + maxEntries*1536 + 1<<20 }

// writeFile creates name in root from r, within b. It never overwrites.
func writeFile(root *os.Root, name string, r io.Reader, b *budget) error {
	if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, b.left+1))
	if err == nil {
		err = b.take(n)
	}
	return errors.Join(err, f.Close())
}

func special(name string) error {
	return fmt.Errorf("%q is a link or special file; only regular files and directories are allowed", name)
}

// copyDir copies the allowed part of the course directory src into dst. .git is never copied.
func copyDir(ctx context.Context, src string, dst *os.Root, maxBytes int64) error {
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// Before walking anything: a directory without a manifest is no course, and may hold anything.
	if fi, err := root.Lstat("course.yaml"); err != nil || !fi.Mode().IsRegular() {
		return errors.Join(fmt.Errorf("%s is not a course: it needs a course.yaml file", src), err)
	}
	b := newBudget(maxBytes)
	for _, top := range allowed {
		switch fi, err := root.Lstat(top); {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return err
		case !fi.IsDir() && !fi.Mode().IsRegular(): // WalkDir would follow a link given as its root
			return special(top)
		}
		err := fs.WalkDir(root.FS(), top, func(name string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case ctx.Err() != nil:
				return ctx.Err()
			case d.Name() == ".git":
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			case !d.IsDir() && !d.Type().IsRegular():
				return special(name)
			}
			if err := b.entry(); err != nil {
				return err
			}
			if d.IsDir() {
				return dst.MkdirAll(name, 0o755)
			}
			f, err := root.Open(name)
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			return writeFile(dst, name, f, &b)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// safeName refuses absolute paths, any "..", and the characters '\' and NUL, then cleans name.
func safeName(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") ||
		slices.Contains(strings.Split(name, "/"), "..") {
		return "", fmt.Errorf("unsafe path %q in the archive", name)
	}
	return path.Clean(name), nil
}

// cleanName is safeName for a path that is installed, which may hold no ':' either.
func cleanName(name string) (string, error) {
	if strings.Contains(name, ":") {
		return "", fmt.Errorf("unsafe path %q in the archive", name)
	}
	return safeName(name)
}

// walkTar calls fn for every entry of the .tar.gz file, with its cleaned name. Anything that is not a regular file or
// a directory, any unsafe path and more than maxEntries entries (global headers included) is an error.
func walkTar(ctx context.Context, file string, maxBytes int64, fn func(name string, h *tar.Header, r io.Reader) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("not a .tar.gz: %w", err)
	}
	tr := tar.NewReader(newCapReader(gz, archiveLimit(maxBytes)))
	count := newBudget(maxBytes)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the archive: %w", err)
		}
		if err := count.entry(); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue // git archive (GitHub tarballs) writes one; it is no file
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
			return special(h.Name)
		}
		name, err := safeName(h.Name)
		if err != nil {
			return err
		}
		if name == "." {
			if h.Typeflag != tar.TypeDir {
				return fmt.Errorf("unsafe path %q in the archive", h.Name)
			}
			continue
		}
		if err := fn(name, h, tr); err != nil {
			return err
		}
	}
}

// extractTar copies the allowed part of the .tar.gz file into dst. A single top directory is stripped if course.yaml
// is not at the root. The first pass checks every entry and the caps, so nothing is written for a refused archive.
func extractTar(ctx context.Context, file string, dst *os.Root, maxBytes int64) error {
	b := newBudget(maxBytes)
	tops := map[string]bool{} // top-level name -> is a directory
	manifest := false
	var colons []string
	err := walkTar(ctx, file, maxBytes, func(name string, h *tar.Header, _ io.Reader) error {
		top, _, nested := strings.Cut(name, "/")
		tops[top] = tops[top] || nested || h.Typeflag == tar.TypeDir
		manifest = manifest || name == "course.yaml"
		if strings.Contains(name, ":") {
			colons = append(colons, name)
		}
		if h.Typeflag == tar.TypeReg {
			return b.take(h.Size)
		}
		return nil
	})
	if err != nil {
		return err
	}
	prefix := ""
	if !manifest && len(tops) == 1 {
		for top, dir := range tops {
			if dir {
				prefix = top + "/"
			}
		}
	}
	// installed returns the path below the course root of an archive name that is copied.
	installed := func(name string) (string, bool) {
		rel, ok := strings.CutPrefix(name, prefix)
		parts := strings.Split(rel, "/")
		return rel, ok && slices.Contains(allowed, parts[0]) && !slices.Contains(parts, ".git")
	}
	for _, name := range colons {
		if _, ok := installed(name); ok {
			_, err := cleanName(name)
			return err
		}
	}
	b = newBudget(maxBytes)
	return walkTar(ctx, file, maxBytes, func(name string, h *tar.Header, r io.Reader) error {
		rel, ok := installed(name)
		if !ok {
			return nil
		}
		if h.Typeflag == tar.TypeDir {
			return dst.MkdirAll(rel, 0o755)
		}
		return writeFile(dst, rel, r, &b)
	})
}
