package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newStaticTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"index.html":    "<html>app</html>",
		"assets/a.js":   "console.log(1)",
		"sw.js":         "self.skipWaiting()",
		"../outside.js": "secret",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func serve(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestStaticHandler(t *testing.T) {
	h := staticHandler(newStaticTestDir(t))

	if rec := serve(h, "/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "app") {
		t.Fatalf("expected index at /, got %d %q", rec.Code, rec.Body.String())
	}
	if rec := serve(h, "/some/client/route"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "app") {
		t.Fatalf("expected SPA fallback, got %d %q", rec.Code, rec.Body.String())
	}
	if rec := serve(h, "/assets/missing.js"); rec.Code != 404 {
		t.Fatalf("expected 404 for a missing asset, got %d", rec.Code)
	}
	if rec := serve(h, "/../outside.js"); strings.Contains(rec.Body.String(), "secret") {
		t.Fatal("path traversal escaped the static dir")
	}
	if rec := serve(h, "/assets/a.js"); !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable cache for assets, got %q", rec.Header().Get("Cache-Control"))
	}
	if rec := serve(h, "/sw.js"); rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store for sw.js, got %q", rec.Header().Get("Cache-Control"))
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := serve(h, "/api/anything")
	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestCheckListenSafety(t *testing.T) {
	cases := []struct {
		bind     string
		required bool
		wantErr  bool
	}{
		{"127.0.0.1", false, false},
		{"localhost", false, false},
		{"::1", false, false},
		{"0.0.0.0", false, true},
		{"", false, true},
		{"192.168.1.20", false, true},
		{"0.0.0.0", true, false},
	}
	for _, c := range cases {
		if err := checkListenSafety(c.bind, c.required); (err != nil) != c.wantErr {
			t.Errorf("checkListenSafety(%q, %v) error = %v, wantErr %v", c.bind, c.required, err, c.wantErr)
		}
	}
}
