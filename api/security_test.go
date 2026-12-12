package handler

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFetchParsedICSErrorOmitsSecretURL(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	secretURL := srv.URL + "/private/basic.ics?token=s3cr3t-token"
	srv.Close()

	_, _, err := fetchParsedICSCached(secretURL, time.UTC, true)
	if err == nil {
		t.Fatal("expected a connection error from the closed server")
	}
	for _, leaked := range []string{"s3cr3t-token", "/private/", srv.URL} {
		if strings.Contains(err.Error(), leaked) {
			t.Fatalf("error leaks %q: %v", leaked, err)
		}
	}
}

func TestRedactURLErrorKeepsNonURLErrors(t *testing.T) {
	plain := net.UnknownNetworkError("x")
	if got := redactURLError(plain); got != error(plain) {
		t.Fatalf("expected non-url errors to pass through, got %v", got)
	}
	if redactURLError(nil) != nil {
		t.Fatal("expected nil to stay nil")
	}
}

func TestIsPublicIP(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":         true,
		"2606:4700::1111": true,
		"127.0.0.1":       false,
		"::1":             false,
		"10.1.2.3":        false,
		"172.16.0.9":      false,
		"192.168.1.1":     false,
		"169.254.169.254": false,
		"100.64.0.1":      false,
		"0.0.0.0":         false,
		"fe80::1":         false,
		"fd00::1":         false,
		"::ffff:10.0.0.1": false,
		"224.0.0.1":       false,
	}
	for addr, want := range cases {
		if got := isPublicIP(net.ParseIP(addr)); got != want {
			t.Errorf("isPublicIP(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestPublicOnlyClientBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request must not reach a loopback server")
	}))
	defer srv.Close()

	_, err := newPublicOnlyClient(2 * time.Second).Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "non-public address") {
		t.Fatalf("expected the dial to be blocked, got %v", err)
	}
}
