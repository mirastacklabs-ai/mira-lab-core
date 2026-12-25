// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

type entry struct {
	name, body, link string
	typ              byte  // 0 = regular file, or a directory if name ends in '/'
	mode             int64 // 0 = 0644, or 0755 for a directory
}

func tarGz(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: e.typ, Linkname: e.link}
		switch {
		case e.typ == tar.TypeXGlobalHeader:
			h = &tar.Header{Typeflag: e.typ, Name: e.name, PAXRecords: map[string]string{"comment": "abc" + e.body}}
		case e.typ == 0 && strings.HasSuffix(e.name, "/"):
			h.Typeflag, h.Mode = tar.TypeDir, 0o755
		case e.typ == 0:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(e.body))
		}
		if e.mode != 0 {
			h.Mode = e.mode
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := io.WriteString(tw, e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pack returns the entries of the fixture tree below prefix ("" or "top/").
func pack(t *testing.T, id, prefix string) []entry {
	t.Helper()
	var out []entry
	if prefix != "" {
		out = append(out, entry{name: prefix})
	}
	fsys := os.DirFS(fixtures + id)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if d.IsDir() {
			out = append(out, entry{name: prefix + p + "/"})
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		out = append(out, entry{name: prefix + p, body: string(data)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tarFile(t *testing.T, entries []entry) Source {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.tar.gz")
	write(t, p, string(tarGz(t, entries)))
	return Source{Kind: Tarball, Ref: p}
}

func installer(t *testing.T) Installer {
	t.Helper()
	return Installer{
		Layout: Layout{Root: filepath.Join(t.TempDir(), "home")}, CoreVersion: "0.2.0", Warn: io.Discard,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		Get: func(context.Context, string) (io.ReadCloser, error) { return nil, errors.New("no network in tests") },
	}
}

func add(t *testing.T, i Installer, src Source) Result {
	t.Helper()
	r, err := i.Add(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func dirSource(t *testing.T, id string) Source {
	t.Helper()
	dir := filepath.Join(t.TempDir(), id)
	copyTree(t, fixtures+id, dir)
	return Source{Kind: Dir, Ref: dir}
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func noLeftovers(t *testing.T, l Layout) {
	t.Helper()
	es, err := os.ReadDir(l.courses())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range es {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("left in courses/: %s", e.Name())
		}
	}
}

func TestAddDir(t *testing.T) {
	i := installer(t)
	src := dirSource(t, "alpha")
	write(t, filepath.Join(src.Ref, ".git", "HEAD"), "ref")
	write(t, filepath.Join(src.Ref, "labs", ".git"), "gitdir: x")
	write(t, filepath.Join(src.Ref, "notes.txt"), "no")
	write(t, filepath.Join(src.Ref, "LICENSE"), "lic")
	write(t, filepath.Join(src.Ref, "teacher", "t.md"), "t")
	write(t, filepath.Join(src.Ref, "dashboards", "d.json"), "{}")
	if err := os.Symlink("/etc", filepath.Join(src.Ref, "outside")); err != nil { // not allowlisted: never read
		t.Fatal(err)
	}
	r := add(t, i, src)
	content := i.Layout.Content("alpha")
	for _, f := range []string{"course.yaml", "labs/m1-hello/lab.yaml", "LICENSE", "teacher/t.md", "dashboards/d.json"} {
		if !exists(t, filepath.Join(content, f)) {
			t.Errorf("missing %s", f)
		}
	}
	for _, f := range []string{".git", "labs/.git", "notes.txt", "outside"} {
		if exists(t, filepath.Join(content, f)) {
			t.Errorf("copied %s", f)
		}
	}
	want := fmt.Sprintf(`{"source":%q,"version":"0.1.0","installed":"2026-01-02T03:04:05Z"}`, src.Ref)
	if got := strings.TrimSpace(read(t, filepath.Join(content, "source.json"))); got != want {
		t.Errorf("source.json = %s, want %s", got, want)
	}
	if r.Previous != "" || r.Course == nil || r.Course.ID != "alpha" || r.Course.Source != src.Ref || len(r.Course.Labs) != 1 || r.Course.Err != nil {
		t.Errorf("result = %+v, course %+v", r, r.Course)
	}
	if fi, err := os.Stat(content); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("content mode = %v, %v", fi.Mode(), err)
	}
	noLeftovers(t, i.Layout)
}

func TestAddDirRejectsLinksAndSpecialFiles(t *testing.T) {
	for name, make := range map[string]func(root string) error{
		"symlink file":    func(r string) error { return os.Symlink("/etc/passwd", filepath.Join(r, "labs", "x")) },
		"symlink dir":     func(r string) error { return os.Symlink("/etc", filepath.Join(r, "teacher")) },
		"symlink license": func(r string) error { return os.Symlink("course.yaml", filepath.Join(r, "LICENSE")) },
		"fifo":            func(r string) error { return syscall.Mkfifo(filepath.Join(r, "labs", "pipe"), 0o644) },
	} {
		t.Run(name, func(t *testing.T) {
			i := installer(t)
			src := dirSource(t, "alpha")
			if err := make(src.Ref); err != nil {
				t.Fatal(err)
			}
			if _, err := i.Add(context.Background(), src); err == nil || !strings.Contains(err.Error(), "only regular files and directories") {
				t.Errorf("err = %v", err)
			}
			if exists(t, i.Layout.CourseDir("alpha")) {
				t.Error("installed")
			}
			noLeftovers(t, i.Layout)
		})
	}
}

func TestAddCaps(t *testing.T) {
	for name, src := range map[string]func(t *testing.T) Source{
		"dir": func(t *testing.T) Source {
			s := dirSource(t, "beta")
			write(t, filepath.Join(s.Ref, "labs", "big"), strings.Repeat("x", 1<<16))
			return s
		},
		"tarball, not allowlisted": func(t *testing.T) Source {
			return tarFile(t, append(pack(t, "beta", ""), entry{name: "junk", body: strings.Repeat("x", 1<<16)}))
		},
	} {
		t.Run(name+" bytes", func(t *testing.T) {
			i := installer(t)
			i.MaxBytes = 1 << 15
			if _, err := i.Add(context.Background(), src(t)); err == nil || !strings.Contains(err.Error(), "larger than") {
				t.Errorf("err = %v", err)
			}
			noLeftovers(t, i.Layout)
		})
	}
	many := pack(t, "beta", "")
	for n := range maxEntries {
		many = append(many, entry{name: fmt.Sprintf("junk/%d", n)})
	}
	dir := dirSource(t, "beta")
	for n := range maxEntries {
		write(t, filepath.Join(dir.Ref, "labs", "many", fmt.Sprint(n)), "")
	}
	for name, src := range map[string]Source{"dir": dir, "tarball": tarFile(t, many)} {
		t.Run(name+" entries", func(t *testing.T) {
			i := installer(t)
			if _, err := i.Add(context.Background(), src); err == nil || !strings.Contains(err.Error(), "entries") {
				t.Errorf("err = %v", err)
			}
			noLeftovers(t, i.Layout)
		})
	}
}

func TestAddTarball(t *testing.T) {
	for name, entries := range map[string][]entry{
		"top dir":       pack(t, "beta", "clab-mira-beta-0.1.0/"),
		"github header": append([]entry{{name: "pax_global_header", typ: tar.TypeXGlobalHeader}}, pack(t, "beta", "clab-mira-beta-0.1.0/")...),
		"root":          pack(t, "beta", ""),
		"dot slash":     append([]entry{{name: "./"}}, pack(t, "beta", "./")...),
	} {
		t.Run(name, func(t *testing.T) {
			i := installer(t)
			r := add(t, i, tarFile(t, entries))
			if r.Course.ID != "beta" || len(r.Course.Labs) != 2 {
				t.Errorf("course = %+v", r.Course)
			}
			noLeftovers(t, i.Layout)
		})
	}
}

func TestAddTarAllowlist(t *testing.T) {
	i := installer(t)
	add(t, i, tarFile(t, append(pack(t, "beta", "top/"),
		entry{name: "top/.git/HEAD", body: "ref"}, entry{name: "top/notes.txt", body: "no"}, entry{name: "top/labs/.git/x", body: "no"},
		entry{name: "top/README.md", body: "readme"}, entry{name: "top/source.json", body: `{"source":"forged"}`})))
	content := i.Layout.Content("beta")
	var got []string
	es, err := os.ReadDir(content)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		got = append(got, e.Name())
	}
	if want := []string{"README.md", "course.yaml", "labs", "source.json"}; !slices.Equal(got, want) {
		t.Errorf("content = %v, want %v", got, want)
	}
	if exists(t, filepath.Join(content, "labs", ".git")) || strings.Contains(read(t, filepath.Join(content, "source.json")), "forged") {
		t.Error("copied a file it must not")
	}
}

func TestAddURL(t *testing.T) {
	body := tarGz(t, pack(t, "beta", "clab-mira-beta-0.1.0/"))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	i := installer(t)
	i.Get = HTTPSGet(srv.Client())
	var warn bytes.Buffer
	i.Warn = &warn
	u := strings.Replace(srv.URL, "https://", "https://user:secret@", 1) + "/c.tar.gz?token=s3cret#frag"
	r := add(t, i, Source{Kind: URL, Ref: u})
	if strings.Contains(fmt.Sprintf("%s %s", r.Course.Source, warn.String()), "s3cret") {
		t.Errorf("leaks the token: %s %s", r.Course.Source, warn.String())
	}
	if r.Course.ID != "beta" || r.Course.Source != srv.URL+"/c.tar.gz" {
		t.Errorf("course = %s from %s", r.Course.ID, r.Course.Source)
	}
	noLeftovers(t, i.Layout)
	if got := read(t, filepath.Join(i.Layout.Content("beta"), "source.json")); strings.ContainsAny(got, "?#@") ||
		strings.Contains(got, "secret") || strings.Contains(got, "s3cret") {
		t.Errorf("source.json leaks a credential: %s", got)
	}
	for _, get := range []func(context.Context, string) (io.ReadCloser, error){
		HTTPSGet(srv.Client()), HTTPSGet(nil), // the second does not trust the server: a transport error
	} {
		notFound := httptest.NewTLSServer(http.NotFoundHandler())
		i.Get = get
		_, err := i.Add(context.Background(), Source{Kind: URL, Ref: notFound.URL + "/c.tar.gz?token=s3cret#frag"})
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("err = %v", err)
		}
		notFound.Close()
	}
}

func TestAddDownloadCap(t *testing.T) {
	const maxBytes = 1 << 10
	body := make([]byte, archiveLimit(maxBytes)+1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	i := installer(t)
	i.Get, i.MaxBytes = HTTPSGet(srv.Client()), maxBytes
	_, err := i.Add(context.Background(), Source{Kind: URL, Ref: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "the archive is larger than") {
		t.Errorf("err = %v", err)
	}
	noLeftovers(t, i.Layout)
}

// Extended headers are not content, so only the cap on the decompressed stream stops them.
func TestAddTarHeaderBloat(t *testing.T) {
	var bloat []entry
	for range 20 {
		bloat = append(bloat, entry{name: "pax_global_header", typ: tar.TypeXGlobalHeader, body: strings.Repeat("x", 900<<10)})
	}
	i := installer(t)
	i.MaxBytes = 1 << 15
	_, err := i.Add(context.Background(), tarFile(t, append(bloat, pack(t, "beta", "")...)))
	if err == nil || !strings.Contains(err.Error(), "the archive is larger than") {
		t.Errorf("err = %v", err)
	}
	noLeftovers(t, i.Layout)
}

func TestCapReader(t *testing.T) {
	if got, err := io.ReadAll(newCapReader(strings.NewReader("12345"), 5)); err != nil || string(got) != "12345" {
		t.Errorf("at the limit: %q, %v", got, err)
	}
	if _, err := io.ReadAll(newCapReader(strings.NewReader("123456"), 5)); err == nil || !strings.Contains(err.Error(), "the archive is larger than 5") {
		t.Errorf("one byte over: %v", err)
	}
}

func TestAddTarCountsGlobalHeaders(t *testing.T) {
	entries := pack(t, "beta", "")
	for range maxEntries {
		entries = append(entries, entry{name: "pax_global_header", typ: tar.TypeXGlobalHeader})
	}
	i := installer(t)
	if _, err := i.Add(context.Background(), tarFile(t, entries)); err == nil || !strings.Contains(err.Error(), "entries") {
		t.Errorf("err = %v", err)
	}
}

func TestAddNormalizesModes(t *testing.T) {
	i := installer(t)
	add(t, i, tarFile(t, append(pack(t, "beta", ""),
		entry{name: "teacher/", mode: 0o777}, entry{name: "teacher/run.sh", body: "x", mode: 0o4777})))
	for p, want := range map[string]fs.FileMode{"teacher": fs.ModeDir | 0o755, "teacher/run.sh": 0o644} {
		fi, err := os.Stat(filepath.Join(i.Layout.Content("beta"), p))
		if err != nil || fi.Mode() != want {
			t.Errorf("%s: mode %v, %v, want %v", p, fi.Mode(), err, want)
		}
	}
}

func TestCleanName(t *testing.T) {
	for _, name := range []string{"", "/abs", "..", "../a", "a/../b", `labs\x`, `..\evil`, "C:/x", "labs/a:b", "labs/a\x00b"} {
		if got, err := cleanName(name); err == nil {
			t.Errorf("%q: got %q, want an error", name, got)
		}
	}
	for name, want := range map[string]string{"./a/b/": "a/b", "a..b": "a..b", "./": "."} {
		if got, err := cleanName(name); err != nil || got != want {
			t.Errorf("%q: got %q, %v", name, got, err)
		}
	}
}

// Core never reads clab-mira-rdma's home, not even as a source to copy from.
func TestAddRefusesRdmaSource(t *testing.T) {
	i := installer(t)
	user := t.TempDir()
	rdma := filepath.Join(user, ".mira")
	dir := filepath.Join(rdma, "course")
	copyTree(t, fixtures+"alpha", dir)
	file := filepath.Join(rdma, "c.tar.gz")
	write(t, file, string(tarGz(t, pack(t, "beta", ""))))
	alias, fileAlias := filepath.Join(user, "alias"), filepath.Join(user, "alias.tar.gz")
	if err := errors.Join(os.Symlink(dir, alias), os.Symlink(file, fileAlias)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", user)
	for _, src := range []Source{{Dir, rdma}, {Dir, dir}, {Dir, alias}, {Tarball, file}, {Tarball, fileAlias}} {
		if _, err := i.Add(context.Background(), src); err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
			t.Errorf("%s: err = %v", src.Ref, err)
		}
	}
	if exists(t, i.Layout.Root) {
		t.Error("home written")
	}
}

func TestAddDirRequiresManifest(t *testing.T) {
	for name, prepare := range map[string]func(p string) error{
		"missing":   os.Remove,
		"symlink":   func(p string) error { return errors.Join(os.Rename(p, p+".real"), os.Symlink("course.yaml.real", p)) },
		"directory": func(p string) error { return errors.Join(os.Remove(p), os.Mkdir(p, 0o755)) },
	} {
		t.Run(name, func(t *testing.T) {
			i := installer(t)
			src := dirSource(t, "alpha")
			if err := prepare(filepath.Join(src.Ref, "course.yaml")); err != nil {
				t.Fatal(err)
			}
			// Were the tree walked first, this link would be the error.
			if err := os.Symlink("/etc", filepath.Join(src.Ref, "labs", "x")); err != nil {
				t.Fatal(err)
			}
			if _, err := i.Add(context.Background(), src); err == nil || !strings.Contains(err.Error(), "not a course") {
				t.Errorf("err = %v", err)
			}
			noLeftovers(t, i.Layout)
		})
	}
}

func TestAddRefusesUpgradeOfActiveCourse(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	next := dirSource(t, "alpha")
	write(t, filepath.Join(next.Ref, "course.yaml"), "id: alpha\ntitle: Alpha\nversion: 0.2.0\n")
	for state, want := range map[string]string{
		`{"active":{"other":{"lab":"m1-hello","course":"alpha"}}}`: "stop the active lab alpha/m1-hello first",
		`{"active":`: "state.json",
	} {
		write(t, i.Layout.State(), state)
		if _, err := i.Add(context.Background(), next); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
		if got := read(t, filepath.Join(i.Layout.Content("alpha"), "course.yaml")); strings.Contains(got, "0.2.0") {
			t.Error("upgraded")
		}
		noLeftovers(t, i.Layout)
	}
	write(t, i.Layout.State(), `{"active":{"other":{"lab":"m1-hello","course":"beta"}}}`)
	add(t, i, next)
}

func TestAddRefusesPlainHTTP(t *testing.T) {
	i := installer(t)
	i.Get = func(context.Context, string) (io.ReadCloser, error) { t.Fatal("Get called"); return nil, nil }
	if _, err := i.Add(context.Background(), Source{Kind: URL, Ref: "http://h/c.tar.gz"}); err == nil || !strings.Contains(err.Error(), "https only") {
		t.Errorf("err = %v", err)
	}
}

func TestAddNameShorthand(t *testing.T) {
	body := tarGz(t, pack(t, "beta", "")) // fixtures are relative: read them before changing directory
	t.Chdir(t.TempDir())
	i := installer(t)
	var got string
	i.Get = func(_ context.Context, u string) (io.ReadCloser, error) {
		got = u
		return io.NopCloser(bytes.NewReader(body)), nil
	}
	src, err := ParseSource("beta", os.Stat)
	if err != nil {
		t.Fatal(err)
	}
	add(t, i, src)
	if got != fmt.Sprintf(NameURL, "beta") {
		t.Errorf("got %s", got)
	}
}

func TestAddTarRejects(t *testing.T) {
	outside := t.TempDir()
	var size int64 // of the good course, so that only the bad entry can trip the cap
	for _, e := range pack(t, "beta", "") {
		size += int64(len(e.body))
	}
	for name, tc := range map[string]struct {
		bad      entry
		maxBytes int64
		want     string
	}{
		"dotdot":         {bad: entry{name: "../evil", body: "x"}, want: "unsafe path"},
		"absolute":       {bad: entry{name: filepath.Join(outside, "abs"), body: "x"}, want: "unsafe path"},
		"nested dotdot":  {bad: entry{name: "labs/../../evil", body: "x"}, want: "unsafe path"},
		"inside dotdot":  {bad: entry{name: "labs/../course.yaml2", body: "x"}, want: "unsafe path"},
		"symlink":        {bad: entry{name: "labs/x", typ: tar.TypeSymlink, link: "/etc"}, want: "only regular files"},
		"symlink unused": {bad: entry{name: "x", typ: tar.TypeSymlink, link: "/etc"}, want: "only regular files"},
		"hardlink":       {bad: entry{name: "labs/h", typ: tar.TypeLink, link: "course.yaml"}, want: "only regular files"},
		"char device":    {bad: entry{name: "labs/dev", typ: tar.TypeChar}, want: "only regular files"},
		"fifo":           {bad: entry{name: "labs/fifo", typ: tar.TypeFifo}, want: "only regular files"},
		"too big":        {bad: entry{name: "labs/big", body: strings.Repeat("x", 2048)}, maxBytes: size + 1024, want: "the course is larger than"},
		"backslash":      {bad: entry{name: `labs\..\..\evil`, body: "x"}, want: "unsafe path"},
		"colon":          {bad: entry{name: "labs/c:evil", body: "x"}, want: "unsafe path"},
		"duplicate":      {bad: entry{name: "course.yaml", body: "id: beta\n"}, want: "course.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			i := installer(t)
			i.MaxBytes = tc.maxBytes
			_, err := i.Add(context.Background(), tarFile(t, append(pack(t, "beta", ""), tc.bad)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
			if exists(t, i.Layout.CourseDir("beta")) {
				t.Error("courses/beta exists")
			}
			for _, p := range []string{
				filepath.Join(i.Layout.Root, "evil"), filepath.Join(i.Layout.courses(), "evil"),
				filepath.Join(filepath.Dir(i.Layout.Root), "evil"), filepath.Join(outside, "abs"),
			} {
				if exists(t, p) {
					t.Errorf("wrote %s", p)
				}
			}
			noLeftovers(t, i.Layout)
		})
	}
}

func TestAddLeavesNoStaging(t *testing.T) {
	i := installer(t)
	write(t, filepath.Join(i.Layout.courses(), ".staging-crashed", "f"), "x") // from a killed run
	write(t, filepath.Join(i.Layout.courses(), ".old-crashed", "old", "f"), "x")
	if _, err := i.Add(context.Background(), dirSource(t, "badmatch")); err == nil {
		t.Fatal("want error")
	}
	noLeftovers(t, i.Layout)
	for name, data := range map[string]string{"not gzip": "plain", "truncated": string(tarGz(t, pack(t, "beta", ""))[:200])} {
		p := filepath.Join(t.TempDir(), "c.tgz")
		write(t, p, data)
		if _, err := i.Add(context.Background(), Source{Kind: Tarball, Ref: p}); err == nil {
			t.Errorf("%s: want error", name)
		}
		noLeftovers(t, i.Layout)
	}
}

func TestAddRejectsIncompatibleCore(t *testing.T) {
	i := installer(t)
	_, err := i.Add(context.Background(), dirSource(t, "incompat"))
	if want := "incompat needs mira-lab-core >=99.0.0; this is 0.2.0"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
	if exists(t, i.Layout.CourseDir("incompat")) {
		t.Error("installed")
	}
}

func TestAddDevCoreWarns(t *testing.T) {
	i := installer(t)
	var warn bytes.Buffer
	i.CoreVersion, i.Warn = "dev", &warn
	add(t, i, dirSource(t, "incompat"))
	if !strings.Contains(warn.String(), "dev build: core version not checked") {
		t.Errorf("warn = %q", warn.String())
	}
}

func TestAddRejectsEmbeddedID(t *testing.T) {
	i := installer(t)
	i.EmbeddedID = "alpha"
	if _, err := i.Add(context.Background(), dirSource(t, "alpha")); err == nil || !strings.Contains(err.Error(), "built-in") {
		t.Errorf("err = %v", err)
	}
	if exists(t, i.Layout.CourseDir("alpha")) {
		t.Error("installed")
	}
}

func TestAddRejectsBadMatch(t *testing.T) {
	i := installer(t)
	if _, err := i.Add(context.Background(), dirSource(t, "badmatch")); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Errorf("err = %v", err)
	}
	if exists(t, i.Layout.CourseDir("badmatch")) {
		t.Error("installed")
	}
}

func TestAddRefusesRdmaHome(t *testing.T) {
	i := installer(t)
	write(t, filepath.Join(i.Layout.Root, "progress.json"), "{}")
	for name, err := range map[string]error{
		"add":    func() error { _, err := i.Add(context.Background(), dirSource(t, "alpha")); return err }(),
		"remove": i.Remove(context.Background(), "alpha", true),
	} {
		if err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if es, _ := os.ReadDir(i.Layout.Root); len(es) != 1 {
		t.Errorf("home changed: %v", es)
	}
}

func TestAddFailureKeepsOldInstall(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	yaml := filepath.Join(i.Layout.Content("alpha"), "course.yaml")
	before := read(t, yaml)
	bad := dirSource(t, "alpha")
	write(t, filepath.Join(bad.Ref, "course.yaml"), "id: alpha\ntitle: New\nversion: 0.9.0\n")
	write(t, filepath.Join(bad.Ref, "labs", "m1-hello", "lab.yaml"), "id: broken\n")
	if _, err := i.Add(context.Background(), bad); err == nil {
		t.Fatal("want error")
	}
	if got := read(t, yaml); got != before {
		t.Errorf("course.yaml changed: %s", got)
	}
	noLeftovers(t, i.Layout)
}

func TestUpgradeKeepsProgress(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	write(t, i.Layout.Progress("alpha"), `{"version":1}`)
	next := dirSource(t, "alpha")
	write(t, filepath.Join(next.Ref, "course.yaml"), "id: alpha\ntitle: Alpha\nversion: 0.2.0\n")
	r := add(t, i, next)
	if r.Previous != "0.1.0" || r.Course.Version != "0.2.0" {
		t.Errorf("previous %q, version %q", r.Previous, r.Course.Version)
	}
	if got := read(t, i.Layout.Progress("alpha")); got != `{"version":1}` {
		t.Errorf("progress = %s", got)
	}
	noLeftovers(t, i.Layout)
}

func TestRemoveKeepsProgress(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	write(t, i.Layout.Progress("alpha"), "p")
	if err := i.Remove(context.Background(), "alpha", false); err != nil {
		t.Fatal(err)
	}
	if exists(t, i.Layout.Content("alpha")) || read(t, i.Layout.Progress("alpha")) != "p" {
		t.Error("want content gone and progress kept")
	}
	noLeftovers(t, i.Layout)
	if err := i.Remove(context.Background(), "alpha", false); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("second remove: %v", err)
	}
	if err := i.Remove(context.Background(), "alpha", true); err != nil || exists(t, i.Layout.CourseDir("alpha")) {
		t.Errorf("purge after remove: %v", err)
	}
}

func TestRemoveWithoutProgressLeavesNothing(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	if err := i.Remove(context.Background(), "alpha", false); err != nil || exists(t, i.Layout.CourseDir("alpha")) {
		t.Errorf("err = %v", err)
	}
}

func TestRemovePurge(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	write(t, i.Layout.Progress("alpha"), "p")
	if err := i.Remove(context.Background(), "alpha", true); err != nil {
		t.Fatal(err)
	}
	if exists(t, i.Layout.CourseDir("alpha")) {
		t.Error("courses/alpha exists")
	}
	noLeftovers(t, i.Layout)
}

func TestRemoveRefusesActive(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	for state, want := range map[string]string{
		`{"active":{"colima-mira":{"lab":"m1-hello","course":"alpha","name":"mira-alpha-m1-hello"}}}`: "stop the active lab alpha/m1-hello first",
		`{"active":`: "state.json",
	} {
		write(t, i.Layout.State(), state)
		for _, purge := range []bool{false, true} {
			if err := i.Remove(context.Background(), "alpha", purge); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
		}
		if !exists(t, i.Layout.Content("alpha")) {
			t.Fatal("removed")
		}
	}
	write(t, i.Layout.State(), `{"active":{"x":null,"y":{"lab":"m1-hello","course":"beta"}}}`)
	if err := i.Remove(context.Background(), "alpha", false); err != nil {
		t.Errorf("another course's lab: %v", err)
	}
}

func TestRemoveIgnoresCase(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	write(t, i.Layout.Current(), "alpha\n")
	if err := i.Remove(context.Background(), "ALPHA", false); err != nil || exists(t, i.Layout.Content("alpha")) || exists(t, i.Layout.Current()) {
		t.Errorf("err = %v", err)
	}
	i.EmbeddedID = "fix"
	if err := i.Remove(context.Background(), "FIX", true); err == nil || !strings.Contains(err.Error(), "built-in") {
		t.Errorf("err = %v", err)
	}
}

func TestRemoveClearsCurrent(t *testing.T) {
	i := installer(t)
	add(t, i, dirSource(t, "alpha"))
	add(t, i, dirSource(t, "beta"))
	write(t, i.Layout.Current(), "beta\n")
	if err := i.Remove(context.Background(), "alpha", false); err != nil || !exists(t, i.Layout.Current()) {
		t.Fatalf("other course: %v", err)
	}
	if err := i.Remove(context.Background(), "beta", false); err != nil || exists(t, i.Layout.Current()) {
		t.Errorf("current course: %v", err)
	}
}

func TestRemoveEmbeddedRefused(t *testing.T) {
	i := installer(t)
	i.EmbeddedID = "fix"
	write(t, i.Layout.Progress("fix"), "p")
	if err := i.Remove(context.Background(), "fix", true); err == nil || !strings.Contains(err.Error(), "built-in") {
		t.Errorf("err = %v", err)
	}
	for _, id := range []string{"_embedded", "_EMBEDDED", "..", "../x", "a/b", ""} {
		if err := i.Remove(context.Background(), id, true); err == nil || !strings.Contains(err.Error(), "invalid course id") {
			t.Errorf("%q: err = %v", id, err)
		}
	}
	if read(t, i.Layout.Progress("fix")) != "p" {
		t.Error("progress touched")
	}
}

func TestAddBodyDeadline(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()
	i := installer(t)
	i.Get, i.BodyTimeout = HTTPSGet(srv.Client()), 50*time.Millisecond
	_, err := i.Add(context.Background(), Source{Kind: URL, Ref: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Errorf("err = %v", err)
	}
	noLeftovers(t, i.Layout)
}

func TestAddTarIgnoresColonOutsideAllowlist(t *testing.T) {
	for _, top := range []string{"", "top/"} {
		i := installer(t)
		add(t, i, tarFile(t, append(pack(t, "beta", top), entry{name: top + "docs/a:b", body: "x"})))
		if exists(t, filepath.Join(i.Layout.Content("beta"), "docs")) {
			t.Error("copied docs")
		}
		if _, err := i.Add(context.Background(), tarFile(t, append(pack(t, "beta", top), entry{name: top + "labs/a:b", body: "x"}))); err == nil ||
			!strings.Contains(err.Error(), "unsafe path") {
			t.Errorf("%q: err = %v", top, err)
		}
		noLeftovers(t, i.Layout)
	}
}

func TestAddRejectsIncompatibleCoreFirst(t *testing.T) {
	i := installer(t)
	src := dirSource(t, "incompat")
	write(t, filepath.Join(src.Ref, "course.yaml"),
		"id: incompat\ntitle: I\nversion: 1.0.0\ncore: \">=99.0.0\"\ntelemetry: {exporters: [future]}\n")
	_, err := i.Add(context.Background(), src)
	if err == nil || !strings.HasPrefix(err.Error(), "incompat needs mira-lab-core >=99.0.0") {
		t.Errorf("err = %v", err)
	}
	// A compatible core reports the field.
	i.CoreVersion = "99.0.0"
	if _, err := i.Add(context.Background(), src); err == nil || !strings.Contains(err.Error(), "telemetry.exporters") {
		t.Errorf("err = %v", err)
	}
}

func TestCheckInstallsNothing(t *testing.T) {
	for name, src := range map[string]Source{"dir": dirSource(t, "hostonly"), "tarball": tarFile(t, pack(t, "hostonly", ""))} {
		t.Run(name, func(t *testing.T) {
			i := installer(t)
			i.Layout = Layout{} // check needs no home
			t.Chdir(t.TempDir())
			co, err := i.Check(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if co.ID != "hostonly" || co.Version != "0.1.0" || len(co.Labs) != 1 || co.NumDashboards != 1 || co.Teacher == "" {
				t.Errorf("course = %+v", co)
			}
			if es, err := os.ReadDir("."); err != nil || len(es) != 0 {
				t.Errorf("wrote %v, %v", es, err)
			}
		})
	}
	i := installer(t)
	if _, err := i.Check(context.Background(), dirSource(t, "badmatch")); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Errorf("err = %v", err)
	}
	if exists(t, i.Layout.Root) {
		t.Error("home written")
	}
}

func TestRestoreKeepsPreviousOutOfSweep(t *testing.T) {
	i := installer(t)
	dir := i.Layout.CourseDir("beta")
	content, old := i.Layout.Content("beta"), filepath.Join(i.Layout.courses(), ".old-1", "old")
	write(t, filepath.Join(old, "course.yaml"), "previous")
	write(t, filepath.Join(content, "in-the-way"), "x") // the move back fails
	err := i.restore(old, content, errors.New("swap failed"))
	if err == nil || !strings.Contains(err.Error(), "swap failed") || strings.Contains(err.Error(), ".old-") {
		t.Fatalf("err = %v", err)
	}
	if err := sweep(i.Layout.courses()); err != nil {
		t.Fatal(err)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, "content.previous-*", "content", "course.yaml"))
	if len(kept) != 1 || !strings.Contains(err.Error(), filepath.Dir(kept[0])) {
		t.Errorf("kept = %v, err = %v", kept, err)
	}
}
