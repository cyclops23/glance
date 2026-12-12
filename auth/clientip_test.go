package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIPTrustsForwardedHeadersOnlyBehindProxy(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/auth", nil)
	req.RemoteAddr = "10.0.0.5:4000"
	req.Header.Set("X-Real-IP", "1.2.3.4")
	req.Header.Set("X-Forwarded-For", "5.6.7.8")

	t.Setenv("VERCEL", "")
	t.Setenv("GLANCE_TRUST_PROXY", "")
	if got := clientIP(req); got != "10.0.0.5" {
		t.Fatalf("spoofed headers must be ignored without a trusted proxy, got %q", got)
	}

	t.Setenv("VERCEL", "1")
	if got := clientIP(req); got != "1.2.3.4" {
		t.Fatalf("expected forwarded headers on Vercel, got %q", got)
	}
}

func TestClientIPBehindTrustedProxyUsesOnlyForwardedFor(t *testing.T) {
	t.Setenv("VERCEL", "")
	t.Setenv("GLANCE_TRUST_PROXY", "1")

	req := httptest.NewRequest(http.MethodPost, "/api/auth", nil)
	req.RemoteAddr = "172.18.0.2:4000"
	req.Header.Set("X-Real-IP", "6.6.6.6")
	req.Header.Set("X-Forwarded-For", "7.7.7.7, 203.0.113.9")
	if got := clientIP(req); got != "203.0.113.9" {
		t.Fatalf("expected the proxy-appended (rightmost) X-Forwarded-For entry, got %q", got)
	}

	req.Header.Del("X-Forwarded-For")
	if got := clientIP(req); got != "172.18.0.2" {
		t.Fatalf("a client-supplied X-Real-IP must not be trusted behind a proxy, got %q", got)
	}
}
