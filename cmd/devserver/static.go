package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// securityHeaders adds the headers vercel.json sets, so self-hosted runs get them too.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// staticHandler serves the built app from dir; extensionless unknown paths fall back to index.html.
func staticHandler(dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if rel == "" {
			rel = "index.html"
		}
		file := filepath.Join(dir, filepath.FromSlash(rel))
		if st, err := os.Stat(file); err != nil || st.IsDir() {
			if path.Ext(rel) != "" {
				http.NotFound(w, r)
				return
			}
			rel = "index.html"
			file = filepath.Join(dir, rel)
		}
		if strings.HasPrefix(rel, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		http.ServeFile(w, r, file)
	})
}

// checkListenSafety refuses to listen beyond loopback unless a passcode is required.
func checkListenSafety(bind string, authRequired bool) error {
	if authRequired || bind == "localhost" {
		return nil
	}
	if ip := net.ParseIP(bind); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("refusing to listen on %q without GLANCE_PASSCODE: the API would be open to the network", bind)
}
