// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// SourceKind says where `course add` reads a course from.
type SourceKind int

// The kinds of source.
const (
	Dir SourceKind = iota
	Tarball
	URL
)

// Source is a parsed `course add` argument. Ref is an absolute path or an https URL.
type Source struct {
	Kind SourceKind
	Ref  string
}

// NameURL is where the course with a bare name is downloaded from.
const NameURL = "https://github.com/mirastacklabs-ai/clab-mira-%s/releases/latest/download/course.tar.gz"

// ParseSource reads a local directory, a .tar.gz/.tgz file, an https URL or a bare course name. An existing path
// wins over a name; stat is os.Stat.
func ParseSource(arg string, stat func(string) (fs.FileInfo, error)) (Source, error) {
	if strings.Contains(arg, "://") {
		if err := checkHTTPS(arg); err != nil {
			return Source{}, err
		}
		return Source{URL, arg}, nil
	}
	unknown := fmt.Errorf("%q is not a directory, a .tar.gz file, an https URL or a course name", arg)
	fi, err := stat(arg)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if labspec.ValidCourseID(arg) != nil {
			return Source{}, unknown
		}
		return Source{URL, fmt.Sprintf(NameURL, arg)}, nil
	case err != nil:
		return Source{}, err
	}
	kind := Dir
	if !fi.IsDir() {
		if !fi.Mode().IsRegular() || !strings.HasSuffix(arg, ".tar.gz") && !strings.HasSuffix(arg, ".tgz") {
			return Source{}, unknown
		}
		kind = Tarball
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return Source{}, err
	}
	return Source{kind, abs}, nil
}

// redact is u without user info, query and fragment, any of which may hold a token.
func redact(u *url.URL) string {
	c := *u
	c.User, c.RawQuery, c.ForceQuery, c.Fragment, c.RawFragment = nil, "", false, "", ""
	return c.String()
}

func checkHTTPS(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return errors.New("invalid URL: https only") // the parse error would echo any password in raw
	case u.Scheme != "https":
		return fmt.Errorf("%s: https only", redact(u))
	case u.Host == "":
		return fmt.Errorf("%s: no host in URL", redact(u))
	}
	return nil
}

// HTTPSGet returns an Installer.Get that downloads with client (nil = a client with a 10 minute limit). It refuses
// anything but https, redirects included.
func HTTPSGet(client *http.Client) func(context.Context, string) (io.ReadCloser, error) {
	c := http.Client{Timeout: 10 * time.Minute}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return checkHTTPS(req.URL.String())
	}
	return func(ctx context.Context, raw string) (io.ReadCloser, error) {
		if err := checkHTTPS(raw); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.Do(req)
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) { // its URL, maybe a redirect target, keeps the query
				err = ue.Err
			}
			return nil, fmt.Errorf("download %s: %w", redact(req.URL), err)
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("%s: %s", redact(req.URL), resp.Status)
		}
		return resp.Body, nil
	}
}
