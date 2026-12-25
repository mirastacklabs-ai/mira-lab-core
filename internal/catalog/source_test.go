// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSource(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, f := range []string{"x.tar.gz", "x.tgz", "plain.txt"} {
		write(t, filepath.Join(dir, f), "x")
	}
	if err := os.Mkdir("course", 0o755); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		arg  string
		kind SourceKind
		ref  string
	}{
		{"course", Dir, filepath.Join(wd, "course")},
		{filepath.Join(dir, "course"), Dir, filepath.Join(dir, "course")},
		{"x.tar.gz", Tarball, filepath.Join(wd, "x.tar.gz")},
		{"x.tgz", Tarball, filepath.Join(wd, "x.tgz")},
		{"https://h/c.tar.gz", URL, "https://h/c.tar.gz"},
		{"compute", URL, fmt.Sprintf(NameURL, "compute")},
	} {
		got, err := ParseSource(tc.arg, os.Stat)
		if err != nil || got != (Source{Kind: tc.kind, Ref: tc.ref}) {
			t.Errorf("%s: got %+v, %v", tc.arg, got, err)
		}
	}
	for arg, want := range map[string]string{
		"http://h/c.tar.gz": "https only",
		"HTTP://h/c.tar.gz": "https only",
		"ftp://h/c.tar.gz":  "https only",
		"file:///etc":       "https only",
		"https:///c.tar.gz": "no host",
		"Compute!":          "not a",
		"":                  "not a",
		"missing.tar.gz":    "not a",
		"plain.txt":         "not a",
	} {
		if _, err := ParseSource(arg, os.Stat); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", arg, err, want)
		}
	}
}

func TestErrorsHideTokens(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	get := HTTPSGet(srv.Client())
	raw := strings.Replace(srv.URL, "https://", "https://user:secret@", 1) + "/c.tar.gz?token=secret#secret"
	check := func(what string, err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: err = %v", what, err)
		}
	}
	_, err := get(context.Background(), raw)
	check("404", err)
	srv.Close()
	_, err = get(context.Background(), raw)
	check("no server", err)
	_, err = get(context.Background(), "http://h/c?token=secret#secret")
	check("plain http", err)
}

func TestHTTPSGet(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "plain") }))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = io.WriteString(w, "body")
		case "/hop":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/down":
			http.Redirect(w, r, plain.URL, http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	get := HTTPSGet(srv.Client())
	for _, path := range []string{"/ok", "/hop"} {
		rc, err := get(context.Background(), srv.URL+path)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if string(data) != "body" {
			t.Errorf("%s: %q", path, data)
		}
	}
	for url, want := range map[string]string{plain.URL: "https only", srv.URL + "/down": "https only", srv.URL + "/no": "404"} {
		if _, err := get(context.Background(), url); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", url, err, want)
		}
	}
}
