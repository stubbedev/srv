package httpd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// newTestServer builds a Server over a temp project directory and returns it
// plus the directory. SetTargets is driven directly so the tests exercise the
// serving layer without site metadata.
func newTestServer(t *testing.T, targets map[string]Target, wildcards map[string]Target) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	s := New("127.0.0.1:0")
	s.SetTargets(targets, wildcards)
	return s, root
}

func writeFile(t testing.TB, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, s *Server, host, path string) (int, string, http.Header) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	req.Host = host
	s.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Result().Body)
	return rec.Code, string(body), rec.Header()
}

func TestHostDispatch(t *testing.T) {
	s, _ := newTestServer(t, map[string]Target{
		"a.test": {Root: "/tmp/does-not-exist-a"},
	}, nil)
	// Unknown host never reaches a site directory.
	code, body, _ := get(t, s, "other.test", "/")
	if code != http.StatusNotFound {
		t.Errorf("unknown host: code = %d, want 404 (%s)", code, body)
	}
}

func TestServesProjectFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "hello start page")
	writeFile(t, root, "app.js", "console.log(1)")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"start.local": {Root: root}}, nil)

	code, body, _ := get(t, s, "start.local", "/")
	if code != http.StatusOK || body != "hello start page" {
		t.Errorf("index: code=%d body=%q", code, body)
	}
	code, body, _ = get(t, s, "start.local:443", "/app.js")
	if code != http.StatusOK || body != "console.log(1)" {
		t.Errorf("asset with port-suffixed Host: code=%d body=%q", code, body)
	}
}

func TestWildcardDispatch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "wildcard body")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"foo.test": {Root: root}}, map[string]Target{"foo.test": {Root: root}})

	for _, host := range []string{"foo.test", "app.foo.test"} {
		code, body, _ := get(t, s, host, "/")
		if code != http.StatusOK || body != "wildcard body" {
			t.Errorf("%s: code=%d body=%q", host, code, body)
		}
	}
	// A different apex sharing the suffix must not match.
	if code, _, _ := get(t, s, "evilfoo.test", "/"); code != http.StatusNotFound {
		t.Errorf("evilfoo.test: code = %d, want 404", code)
	}
}

func TestDotfilesAndSensitivePathsDenied(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "ok")
	writeFile(t, root, ".env", "SECRET=1")
	writeFile(t, root, ".git/config", "[core]")
	writeFile(t, root, "deploy.sh", "rm -rf")
	writeFile(t, root, "compose.yml", "services:")
	writeFile(t, root, "node_modules/leftpad/index.js", "x")
	writeFile(t, root, "assets/app.css", "body{}")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"s.test": {Root: root}}, nil)

	for _, path := range []string{"/.env", "/.git/config", "/deploy.sh", "/compose.yml", "/node_modules/leftpad/index.js"} {
		if code, _, _ := get(t, s, "s.test", path); code != http.StatusNotFound {
			t.Errorf("%s: code = %d, want 404", path, code)
		}
	}
	if code, _, _ := get(t, s, "s.test", "/assets/app.css"); code != http.StatusOK {
		t.Errorf("/assets/app.css: code = %d, want 200", code)
	}
}

func TestTraversalCannotEscapeRoot(t *testing.T) {
	base := t.TempDir()
	writeFile(t, base, "outside.html", "escaped")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"s.test": {Root: filepath.Join(base, "site")}}, nil)

	for _, path := range []string{"/../outside.html", "/..%2foutside.html", "/%2e%2e/outside.html"} {
		if code, _, _ := get(t, s, "s.test", path); code != http.StatusNotFound {
			t.Errorf("%s: code = %d, want 404", path, code)
		}
	}
}

func TestSPAFallback(t *testing.T) {
	plain, _ := newTestServer(t, map[string]Target{"p.test": {Root: t.TempDir()}}, nil)
	if code, _, _ := get(t, plain, "p.test", "/missing/route"); code != http.StatusNotFound {
		t.Errorf("non-SPA miss: code = %d, want 404", code)
	}

	spa := t.TempDir()
	writeFile(t, spa, "index.html", "spa shell")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"s.test": {Root: spa, SPA: true}}, nil)
	code, body, _ := get(t, s, "s.test", "/missing/route")
	if code != http.StatusOK || body != "spa shell" {
		t.Errorf("SPA fallback: code=%d body=%q", code, body)
	}
	// nginx parity: try_files $uri $uri/ /index.html serves the shell for any
	// miss, extension or not — even would-be assets.
	code, body, _ = get(t, s, "s.test", "/nope.js")
	if code != http.StatusOK || body != "spa shell" {
		t.Errorf("SPA fallback for extension miss: code=%d body=%q", code, body)
	}
}

func TestDirectoryWithoutIndexNotListed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "sub/file.txt", "x")
	s, _ := newTestServer(t, map[string]Target{"s.test": {Root: root}}, nil)
	if code, _, _ := get(t, s, "s.test", "/sub/"); code != http.StatusNotFound {
		t.Errorf("dir without index: code = %d, want 404", code)
	}
}

func TestCustom404Page(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "404.html", "custom not found")
	s, _ := newTestServer(t, map[string]Target{"s.test": {Root: root}}, nil)
	code, body, _ := get(t, s, "s.test", "/nothing")
	if code != http.StatusNotFound || body != "custom not found" {
		t.Errorf("custom 404: code=%d body=%q", code, body)
	}
}

func TestCacheHeaders(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "app.css", "body{}")
	writeFile(t, root, "index.html", "hi")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"s.test": {Root: root, Cache: true}}, nil)

	_, _, h := get(t, s, "s.test", "/app.css")
	if cc := h.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("asset Cache-Control = %q, want immutable", cc)
	}
	_, _, h = get(t, s, "s.test", "/")
	if cc := h.Get("Cache-Control"); cc != "" {
		t.Errorf("non-asset Cache-Control = %q, want unset", cc)
	}

	nocache := t.TempDir()
	writeFile(t, nocache, "app.css", "body{}")
	s2 := New("127.0.0.1:0")
	s2.SetTargets(map[string]Target{"s.test": {Root: nocache}}, nil)
	_, _, h = get(t, s2, "s.test", "/app.css")
	if cc := h.Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Errorf("no-cache mode Cache-Control = %q", cc)
	}
}

// A Cache+SPA site serves index.html for a missing asset URL; that response
// must not carry the immutable asset header, or the shell is pinned at the
// asset's URL for a year and deploys can never replace it. The custom 404
// page is the same story.
func TestCacheHeadersNeverStampFallbacks(t *testing.T) {
	spa := t.TempDir()
	writeFile(t, spa, "index.html", "shell")
	writeFile(t, spa, "404.html", "gone")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"s.test": {Root: spa, Cache: true, SPA: true}}, nil)

	code, _, h := get(t, s, "s.test", "/missing.js")
	if code != http.StatusOK {
		t.Fatalf("SPA fallback: code = %d", code)
	}
	if cc := h.Get("Cache-Control"); strings.Contains(cc, "immutable") {
		t.Errorf("SPA fallback Cache-Control = %q, must not be immutable", cc)
	}

	plain := t.TempDir()
	writeFile(t, plain, "404.html", "gone")
	s2 := New("127.0.0.1:0")
	s2.SetTargets(map[string]Target{"p.test": {Root: plain, Cache: true}}, nil)
	_, _, h = get(t, s2, "p.test", "/missing.css")
	if cc := h.Get("Cache-Control"); strings.Contains(cc, "immutable") {
		t.Errorf("custom 404 Cache-Control = %q, must not be immutable", cc)
	}
}

func TestCORS(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "hi")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"s.test": {Root: root, CORS: true}}, nil)

	_, _, h := get(t, s, "s.test", "/")
	if aco := h.Get("Access-Control-Allow-Origin"); aco != "*" {
		t.Errorf("Allow-Origin = %q, want *", aco)
	}

	// A preflight 204 without the CORS set always fails the browser's check;
	// the nginx renderer emits these headers on its 204 too.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodOptions, "http://s.test/", nil)
	req.Host = "s.test"
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("OPTIONS preflight: code = %d, want 204", rec.Code)
	}
	for name, want := range map[string]string{
		"Access-Control-Allow-Origin":  "*",
		"Access-Control-Allow-Methods": "GET, POST, OPTIONS, HEAD",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("preflight %s = %q, want %q", name, got, want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "hi")
	s, _ := newTestServer(t, map[string]Target{"s.test": {Root: root}}, nil)
	_, _, h := get(t, s, "s.test", "/")
	for _, name := range []string{"X-Frame-Options", "X-Content-Type-Options", "X-XSS-Protection"} {
		if h.Get(name) == "" {
			t.Errorf("missing security header %s", name)
		}
	}
}

func TestAccessLogging(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "hi")
	var buf bytes.Buffer
	zl := zerolog.New(&buf)
	s := New("127.0.0.1:0")
	s.Logger = &zl
	s.SetTargets(map[string]Target{"s.test": {Name: "s.test", Root: root}}, nil)

	get(t, s, "s.test", "/")
	get(t, s, "s.test", "/missing")

	var events []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err == nil {
			events = append(events, e)
		}
	}
	if len(events) != 2 {
		t.Fatalf("want 2 access events, got %d: %s", len(events), buf.String())
	}
	hit := events[0]
	if hit["site"] != "s.test" || hit["method"] != "GET" || hit["path"] != "/" || hit["status"] != float64(http.StatusOK) {
		t.Errorf("unexpected hit event: %v", hit)
	}
	if hit["level"] != "info" {
		t.Errorf("hit level = %v, want info", hit["level"])
	}
	miss := events[1]
	if miss["path"] != "/missing" || miss["status"] != float64(http.StatusNotFound) {
		t.Errorf("unexpected miss event: %v", miss)
	}
	if miss["level"] != "warn" {
		t.Errorf("miss level = %v, want warn", miss["level"])
	}
	if _, ok := hit["dur_ms"].(float64); !ok {
		t.Errorf("dur_ms missing or not a number: %v", hit["dur_ms"])
	}
}

func TestMethodNotAllowed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "hi")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"s.test": {Root: root}}, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://s.test/", nil)
	req.Host = "s.test"
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: code = %d, want 405", rec.Code)
	}
}

func TestSetTargetsReplacesTable(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "index.html", "hi")
	s := New("127.0.0.1:0")
	s.SetTargets(map[string]Target{"old.test": {Root: root}}, nil)
	if code, _, _ := get(t, s, "old.test", "/"); code != http.StatusOK {
		t.Fatalf("old.test: code = %d, want 200", code)
	}
	s.SetTargets(map[string]Target{"new.test": {Root: root}}, nil)
	if code, _, _ := get(t, s, "old.test", "/"); code != http.StatusNotFound {
		t.Errorf("old.test after re-target: code = %d, want 404", code)
	}
	if code, _, _ := get(t, s, "new.test", "/"); code != http.StatusOK {
		t.Errorf("new.test after re-target: code = %d, want 200", code)
	}
}

// readerFromRecorder is a ResponseWriter that, like net/http's connection
// writer, implements io.ReaderFrom — the hook its sendfile path hangs off.
type readerFromRecorder struct {
	*httptest.ResponseRecorder
	readFromCalls int
}

func (r *readerFromRecorder) ReadFrom(src io.Reader) (int64, error) {
	r.readFromCalls++
	return io.Copy(r.ResponseRecorder, src)
}

// TestFileBodiesKeepSendfilePath guards the static server's throughput: the
// access-log and custom-status wrappers must pass io.ReaderFrom through, or
// http.ServeContent falls back to a userspace copy for every file served.
func TestFileBodiesKeepSendfilePath(t *testing.T) {
	root := t.TempDir()
	body := strings.Repeat("x", 64<<10)
	writeFile(t, root, "big.txt", body)
	writeFile(t, root, "404.html", "custom missing")

	for _, logged := range []bool{false, true} {
		s := New("127.0.0.1:0")
		if logged {
			var buf bytes.Buffer
			zl := zerolog.New(&buf)
			s.Logger = &zl
		}
		s.SetTargets(map[string]Target{"s.test": {Name: "s.test", Root: root}}, nil)

		for path, want := range map[string]struct {
			code int
			body string
		}{
			"/big.txt": {http.StatusOK, body},
			"/missing": {http.StatusNotFound, "custom missing"},
		} {
			rec := &readerFromRecorder{ResponseRecorder: httptest.NewRecorder()}
			req := httptest.NewRequest(http.MethodGet, "http://s.test"+path, nil)
			s.ServeHTTP(rec, req)
			if rec.Code != want.code || rec.Body.String() != want.body {
				t.Errorf("logged=%v %s: code=%d len=%d, want %d len=%d", logged, path, rec.Code, rec.Body.Len(), want.code, len(want.body))
			}
			if rec.readFromCalls == 0 {
				t.Errorf("logged=%v %s: body bypassed the writer's ReadFrom (no sendfile)", logged, path)
			}
		}
	}
}

// The access log must still count bytes copied through ReadFrom.
func TestAccessLogCountsReadFromBytes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "f.txt", "12345")
	var buf bytes.Buffer
	zl := zerolog.New(&buf)
	s := New("127.0.0.1:0")
	s.Logger = &zl
	s.SetTargets(map[string]Target{"s.test": {Name: "s.test", Root: root}}, nil)

	rec := &readerFromRecorder{ResponseRecorder: httptest.NewRecorder()}
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://s.test/f.txt", nil))
	var e map[string]any
	if err := json.Unmarshal(buf.Bytes(), &e); err != nil {
		t.Fatalf("access event: %v (%s)", err, buf.String())
	}
	if e["bytes"] != float64(5) {
		t.Errorf("bytes = %v, want 5", e["bytes"])
	}
}

// Idle keep-alive connections must be reaped, or every client that goes
// quiet pins a socket and a goroutine in the daemon for good.
func TestIdleConnectionsAreBounded(t *testing.T) {
	if s := New("127.0.0.1:0"); s.srv.IdleTimeout <= 0 {
		t.Errorf("IdleTimeout = %v, want a positive bound", s.srv.IdleTimeout)
	}
}

// nginx only blocks the sensitive directories at the top level; a published
// asset directory with the same name deeper in the tree is site content.
func TestSensitiveDirectoriesOnlyAtTopLevel(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "js/vendor/jquery.js", "jq")
	writeFile(t, root, "assets/node_modules/x.js", "x")
	writeFile(t, root, "Vendor/autoload.php", "<?php")
	writeFile(t, root, "config.yml/readme.txt", "dir named like a sensitive file")
	writeFile(t, root, "assets/.hidden/x.js", "x")
	writeFile(t, root, "assets/notes.LOG", "log")
	s, _ := newTestServer(t, map[string]Target{"s.test": {Root: root}}, nil)

	for path, want := range map[string]int{
		"/js/vendor/jquery.js":      http.StatusOK,
		"/assets/node_modules/x.js": http.StatusOK,
		"/config.yml/readme.txt":    http.StatusOK,
		"/Vendor/autoload.php":      http.StatusNotFound,
		"/assets/.hidden/x.js":      http.StatusNotFound,
		"/assets/notes.LOG":         http.StatusNotFound,
	} {
		if code, _, _ := get(t, s, "s.test", path); code != want {
			t.Errorf("%s: code = %d, want %d", path, code, want)
		}
	}
}

// A directory requested without its trailing slash redirects to it, so the
// index's relative links resolve inside the directory; the query survives.
func TestDirectoryWithoutSlashRedirects(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/index.html", "docs index")
	s, _ := newTestServer(t, map[string]Target{"s.test": {Root: root}}, nil)

	code, _, h := get(t, s, "s.test", "/docs?page=2")
	if code != http.StatusMovedPermanently || h.Get("Location") != "/docs/?page=2" {
		t.Errorf("/docs: code=%d Location=%q, want 301 to /docs/?page=2", code, h.Get("Location"))
	}
	code, _, h = get(t, s, "s.test", "//docs")
	if loc := h.Get("Location"); code != http.StatusMovedPermanently || strings.HasPrefix(loc, "//") {
		t.Errorf("//docs: code=%d Location=%q, want a same-host redirect", code, loc)
	}
	if code, body, _ := get(t, s, "s.test", "/docs/"); code != http.StatusOK || body != "docs index" {
		t.Errorf("/docs/: code=%d body=%q", code, body)
	}
}

func TestIndexHTMServed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "legacy/index.htm", "old index")
	s, _ := newTestServer(t, map[string]Target{"s.test": {Root: root}}, nil)
	if code, body, _ := get(t, s, "s.test", "/legacy/"); code != http.StatusOK || body != "old index" {
		t.Errorf("index.htm: code=%d body=%q", code, body)
	}
}

// The custom 404 page is internal: fetched by name it is still a 404.
func TestCustom404PageRequestedDirectlyIs404(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "404.html", "custom not found")
	s, _ := newTestServer(t, map[string]Target{"s.test": {Root: root}}, nil)
	if code, body, _ := get(t, s, "s.test", "/404.html"); code != http.StatusNotFound || body != "custom not found" {
		t.Errorf("/404.html: code=%d body=%q, want the page with 404", code, body)
	}
}
