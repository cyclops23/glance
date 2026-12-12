package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	requestsTestKey    = "super-secret-jelly-key-0123456789"
	requestsTestConfig = `{
	"cities": [{"id":"sf","name":"San Francisco","region":"CA","lat":37.77,"lon":-122.42,"timezone":"America/Los_Angeles"}],
	"slides": {"requests": true}
}`
)

type fakeJellyCall struct {
	Method string
	Path   string
	Query  string
	Key    string
	Body   string
}

type fakeJelly struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []fakeJellyCall
	// createStatus is the status the fake returns for POST /api/v1/request
	createStatus int
	// failAll makes every endpoint return this status with a body that echoes the key
	failAll int
}

func (f *fakeJelly) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeJelly) last() fakeJellyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return fakeJellyCall{}
	}
	return f.calls[len(f.calls)-1]
}

func newFakeJelly(t *testing.T) *fakeJelly {
	t.Helper()
	f := &fakeJelly{createStatus: http.StatusCreated}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, fakeJellyCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Key: r.Header.Get("X-Api-Key"), Body: string(body)})
		failAll := f.failAll
		createStatus := f.createStatus
		f.mu.Unlock()
		if r.Header.Get("X-Api-Key") != requestsTestKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if failAll != 0 {
			w.WriteHeader(failAll)
			_, _ = w.Write([]byte(`{"message":"boom key=` + requestsTestKey + ` url=` + r.URL.String() + `"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/search":
			_, _ = w.Write([]byte(`{"page":1,"totalPages":1,"results":[
				{"id":603,"mediaType":"movie","title":"The Matrix","releaseDate":"1999-03-31","posterPath":"/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg","overview":"` + strings.Repeat("A long overview. ", 40) + `","popularity":99,"mediaInfo":{"status":5,"requests":[{"requestedBy":{"email":"admin@example.com","plexToken":"tok"}}]}},
				{"id":1399,"mediaType":"tv","name":"Game of Thrones","firstAirDate":"2011-04-17","posterPath":"/../../etc/passwd","overview":"Seven kingdoms."},
				{"id":6384,"mediaType":"person","name":"Keanu Reeves","profilePath":"/x.jpg"},
				{"id":0,"mediaType":"movie","title":"Bad id"},
				{"id":550,"mediaType":"movie","title":"Fight Club","releaseDate":"","posterPath":null,"mediaInfo":{"status":2}}
			]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/request":
			w.WriteHeader(createStatus)
			_, _ = w.Write([]byte(`{"id":7,"status":1,"media":{"tmdbId":603}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/request":
			_, _ = w.Write([]byte(`{"pageInfo":{"results":2},"results":[
				{"id":11,"status":2,"createdAt":"2026-12-12T10:00:00.000Z","media":{"mediaType":"movie","tmdbId":603,"status":3},"requestedBy":{"displayName":"Anders","email":"anders@example.com","plexToken":"plex-secret"}},
				{"id":12,"status":1,"createdAt":"2026-12-11T10:00:00.000Z","media":{"mediaType":"tv","tmdbId":1399,"status":2},"requestedBy":{"username":"kid","email":"kid@example.com"}}
			]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/movie/603":
			_, _ = w.Write([]byte(`{"id":603,"title":"The Matrix","releaseDate":"1999-03-31","posterPath":"/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tv/1399":
			_, _ = w.Write([]byte(`{"id":1399,"name":"Game of Thrones","firstAirDate":"2011-04-17","posterPath":"/1XS1oqL89opfnbLl8WnZY1O1uJx.jpg"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// captureLog redirects the standard logger into a buffer for the rest of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	var mu sync.Mutex
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func setupRequestsEnv(t *testing.T, baseURL, key string) {
	t.Helper()
	t.Setenv("GLANCE_PASSCODE", "")
	t.Setenv("VERCEL", "")
	t.Setenv("JELLYSEERR_URL", baseURL)
	t.Setenv("JELLYSEERR_API_KEY", key)
	cfgPath := filepath.Join(t.TempDir(), "dashboard.config.json")
	if err := os.WriteFile(cfgPath, []byte(requestsTestConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLANCE_DEV_CONFIG_PATH", cfgPath)
	resetRequestsState()
	t.Cleanup(resetRequestsState)
}

func doRequests(t *testing.T, method, target, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rd)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	RequestsHandler(rec, req)
	return rec
}

func assertNoLeak(t *testing.T, where string, text string, baseURL string) {
	t.Helper()
	if strings.Contains(text, requestsTestKey) {
		t.Fatalf("%s leaks the API key: %s", where, text)
	}
	if baseURL != "" && strings.Contains(text, baseURL) {
		t.Fatalf("%s leaks the upstream URL: %s", where, text)
	}
}

func TestRequestsSearchWhitelistsFieldsAndDropsPeople(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	logs := captureLog(t)

	rec := doRequests(t, http.MethodGet, "/api/requests?action=search&q=the+matrix%21", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("unexpected Cache-Control %q", cc)
	}
	call := f.last()
	if call.Path != "/api/v1/search" || call.Key != requestsTestKey {
		t.Fatalf("unexpected upstream call %+v", call)
	}
	if strings.Contains(call.Query, requestsTestKey) || !strings.Contains(call.Query, "query=the%20matrix%21") || !strings.Contains(call.Query, "page=1") {
		t.Fatalf("unexpected upstream query %q", call.Query)
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	results := raw["results"].([]interface{})
	if len(results) != 3 {
		t.Fatalf("expected movie, tv and movie (person and bad id dropped), got %d: %s", len(results), rec.Body.String())
	}
	allowed := map[string]bool{"id": true, "mediaType": true, "title": true, "year": true, "posterPath": true, "overview": true, "availability": true}
	for _, r := range results {
		for k := range r.(map[string]interface{}) {
			if !allowed[k] {
				t.Fatalf("field %q must not reach the browser: %s", k, rec.Body.String())
			}
		}
	}
	var parsed RequestsSearchResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
	m := parsed.Results[0]
	if m.ID != 603 || m.MediaType != "movie" || m.Title != "The Matrix" || m.Year != "1999" || m.Availability != "available" {
		t.Fatalf("unexpected movie %+v", m)
	}
	if m.PosterPath != "/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg" {
		t.Fatalf("expected valid poster path kept, got %q", m.PosterPath)
	}
	if n := len([]rune(m.Overview)); n > requestsOverviewRunes+1 || n < 100 {
		t.Fatalf("overview should be trimmed to about %d runes, got %d", requestsOverviewRunes, n)
	}
	tv := parsed.Results[1]
	if tv.MediaType != "tv" || tv.Title != "Game of Thrones" || tv.Year != "2011" || tv.PosterPath != "" || tv.Availability != "" {
		t.Fatalf("unexpected tv result (unsafe poster path must be dropped): %+v", tv)
	}
	if parsed.Results[2].Availability != "pending" || parsed.Results[2].Year != "" {
		t.Fatalf("unexpected pending result %+v", parsed.Results[2])
	}
	for _, leak := range []string{"admin@example.com", "plexToken", "Keanu"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("response leaks %q", leak)
		}
	}
	assertNoLeak(t, "search response", rec.Body.String(), f.srv.URL)
	assertNoLeak(t, "log output", logs.String(), "")
}

func TestRequestsSearchValidatesQuery(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	for _, target := range []string{
		"/api/requests?action=search&q=",
		"/api/requests?action=search&q=%20%20",
		"/api/requests?action=search&q=" + strings.Repeat("a", requestsMaxQueryRunes+1),
	} {
		rec := doRequests(t, http.MethodGet, target, "", "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d", target, rec.Code)
		}
	}
	rec := doRequests(t, http.MethodGet, "/api/requests?action=search&q="+strings.Repeat("a", requestsMaxQueryRunes), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("a query of exactly the max length must pass, got %d", rec.Code)
	}
	if f.count() != 1 {
		t.Fatalf("invalid queries must not reach upstream, calls=%d", f.count())
	}
}

func TestRequestsSearchIsCachedAndClearedByCreate(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	doRequests(t, http.MethodGet, "/api/requests?action=search&q=Matrix", "", "")
	doRequests(t, http.MethodGet, "/api/requests?action=search&q=matrix", "", "")
	if f.count() != 1 {
		t.Fatalf("expected one upstream search for a repeated query, got %d", f.count())
	}
	rec := doRequests(t, http.MethodPost, "/api/requests", "application/json", `{"mediaType":"movie","mediaId":603}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	doRequests(t, http.MethodGet, "/api/requests?action=search&q=matrix", "", "")
	if f.count() != 3 {
		t.Fatalf("a new request must clear the search cache, calls=%d", f.count())
	}
}

func TestRequestsUnconfiguredMakesNoUpstreamCall(t *testing.T) {
	f := newFakeJelly(t)
	cases := []struct {
		name, url, key string
	}{
		{"missing key", f.srv.URL, ""},
		{"missing url", "", requestsTestKey},
		{"bad scheme", "ftp://example.com", requestsTestKey},
		{"url with credentials", strings.Replace(f.srv.URL, "http://", "http://u:p@", 1), requestsTestKey},
	}
	for _, c := range cases {
		setupRequestsEnv(t, c.url, c.key)
		for _, target := range []string{"/api/requests", "/api/requests?action=search&q=matrix"} {
			rec := doRequests(t, http.MethodGet, target, "", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: expected 200, got %d", c.name, target, rec.Code)
			}
			var parsed map[string]interface{}
			_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
			if parsed["configured"] != false {
				t.Fatalf("%s %s: expected configured:false, got %s", c.name, target, rec.Body.String())
			}
		}
		rec := doRequests(t, http.MethodPost, "/api/requests", "application/json", `{"mediaType":"movie","mediaId":603}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: expected 503 for create, got %d", c.name, rec.Code)
		}
		rec = doRequests(t, http.MethodGet, "/api/requests?action=poster&path=/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", "", "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404 for poster, got %d", c.name, rec.Code)
		}
	}
	if f.count() != 0 {
		t.Fatalf("expected no upstream calls, got %d", f.count())
	}
}

func TestRequestsDisabledSlideIsUnconfigured(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	cfgPath := filepath.Join(t.TempDir(), "off.json")
	_ = os.WriteFile(cfgPath, []byte(`{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}]}`), 0o600)
	t.Setenv("GLANCE_DEV_CONFIG_PATH", cfgPath)
	rec := doRequests(t, http.MethodGet, "/api/requests", "", "")
	if !strings.Contains(rec.Body.String(), `"configured":false`) || f.count() != 0 {
		t.Fatalf("slides.requests false must disable the endpoint, got %s (calls=%d)", rec.Body.String(), f.count())
	}
}

func TestRequestsCreateValidation(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	cases := []struct {
		name        string
		contentType string
		body        string
		want        int
	}{
		{"bad mediaType", "application/json", `{"mediaType":"person","mediaId":5}`, http.StatusBadRequest},
		{"uppercase mediaType", "application/json", `{"mediaType":"Movie","mediaId":5}`, http.StatusBadRequest},
		{"missing mediaType", "application/json", `{"mediaId":5}`, http.StatusBadRequest},
		{"string id", "application/json", `{"mediaType":"movie","mediaId":"5"}`, http.StatusBadRequest},
		{"non numeric id", "application/json", `{"mediaType":"movie","mediaId":"abc"}`, http.StatusBadRequest},
		{"negative id", "application/json", `{"mediaType":"movie","mediaId":-5}`, http.StatusBadRequest},
		{"zero id", "application/json", `{"mediaType":"movie","mediaId":0}`, http.StatusBadRequest},
		{"fractional id", "application/json", `{"mediaType":"movie","mediaId":5.5}`, http.StatusBadRequest},
		{"exponent id", "application/json", `{"mediaType":"movie","mediaId":1e3}`, http.StatusBadRequest},
		{"huge id", "application/json", `{"mediaType":"movie","mediaId":99999999999999999999}`, http.StatusBadRequest},
		{"missing id", "application/json", `{"mediaType":"movie"}`, http.StatusBadRequest},
		{"not json", "application/json", `mediaType=movie`, http.StatusBadRequest},
		{"array body", "application/json", `[1,2]`, http.StatusBadRequest},
		{"trailing data", "application/json", `{"mediaType":"movie","mediaId":5} {}`, http.StatusBadRequest},
		{"form content type", "application/x-www-form-urlencoded", `{"mediaType":"movie","mediaId":5}`, http.StatusUnsupportedMediaType},
		{"text content type", "text/plain", `{"mediaType":"movie","mediaId":5}`, http.StatusUnsupportedMediaType},
		{"missing content type", "", `{"mediaType":"movie","mediaId":5}`, http.StatusUnsupportedMediaType},
		{"oversized body", "application/json", `{"mediaType":"movie","mediaId":5,"pad":"` + strings.Repeat("x", requestsMaxBodyBytes) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		rec := doRequests(t, http.MethodPost, "/api/requests", c.contentType, c.body)
		if rec.Code != c.want {
			t.Errorf("%s: expected %d, got %d: %s", c.name, c.want, rec.Code, rec.Body.String())
		}
	}
	if f.count() != 0 {
		t.Fatalf("invalid creates must not reach upstream, calls=%d", f.count())
	}
}

func TestRequestsCreateForwardsOnlyWhitelistedFields(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	logs := captureLog(t)

	rec := doRequests(t, http.MethodPost, "/api/requests", "application/json; charset=utf-8",
		`{"mediaType":"tv","mediaId":1399,"userId":1,"is4k":true,"seasons":[1],"rootFolder":"/etc","serverId":9}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	call := f.last()
	if call.Method != http.MethodPost || call.Path != "/api/v1/request" || call.Key != requestsTestKey {
		t.Fatalf("unexpected upstream call %+v", call)
	}
	var sent map[string]interface{}
	if err := json.Unmarshal([]byte(call.Body), &sent); err != nil {
		t.Fatalf("upstream body is not json: %q", call.Body)
	}
	if len(sent) != 3 || sent["mediaType"] != "tv" || sent["mediaId"] != float64(1399) || sent["seasons"] != "all" {
		t.Fatalf("expected only mediaType, mediaId and seasons=all upstream, got %s", call.Body)
	}

	rec = doRequests(t, http.MethodPost, "/api/requests?action=create", "application/json", `{"mediaType":"movie","mediaId":603,"seasons":"all"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}
	sent = map[string]interface{}{}
	_ = json.Unmarshal([]byte(f.last().Body), &sent)
	if len(sent) != 2 || sent["mediaType"] != "movie" || sent["mediaId"] != float64(603) {
		t.Fatalf("movie requests must not carry seasons, got %s", f.last().Body)
	}
	if !strings.Contains(rec.Body.String(), `"status":"pending"`) {
		t.Fatalf("expected the new request status in the response, got %s", rec.Body.String())
	}
	assertNoLeak(t, "create response", rec.Body.String(), f.srv.URL)
	assertNoLeak(t, "log output", logs.String(), "")
}

func TestRequestsUpstreamErrorsAreShortAndSafe(t *testing.T) {
	cases := []struct {
		upstream int
		want     int
		msg      string
	}{
		{http.StatusConflict, http.StatusConflict, "Already requested"},
		{http.StatusUnauthorized, http.StatusBadGateway, "Jellyseerr rejected the API key"},
		{http.StatusForbidden, http.StatusBadGateway, "Jellyseerr refused the request"},
		{http.StatusTooManyRequests, http.StatusBadGateway, "Jellyseerr is busy, try again later"},
		{http.StatusInternalServerError, http.StatusBadGateway, "Jellyseerr error (HTTP 500)"},
	}
	for _, c := range cases {
		f := newFakeJelly(t)
		setupRequestsEnv(t, f.srv.URL, requestsTestKey)
		logs := captureLog(t)
		f.failAll = c.upstream

		rec := doRequests(t, http.MethodPost, "/api/requests", "application/json", `{"mediaType":"movie","mediaId":603}`)
		var parsed map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
		if rec.Code != c.want || parsed["error"] != c.msg {
			t.Errorf("upstream %d on create: got %d %q, want %d %q", c.upstream, rec.Code, parsed["error"], c.want, c.msg)
		}
		assertNoLeak(t, "create error", rec.Body.String(), f.srv.URL)

		if c.upstream != http.StatusConflict {
			for _, target := range []string{"/api/requests?action=search&q=x", "/api/requests"} {
				rec = doRequests(t, http.MethodGet, target, "", "")
				_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
				if rec.Code != c.want || parsed["error"] != c.msg {
					t.Errorf("upstream %d on %s: got %d %q", c.upstream, target, rec.Code, rec.Body.String())
				}
				assertNoLeak(t, target+" error", rec.Body.String(), f.srv.URL)
			}
		}
		assertNoLeak(t, "log output", logs.String(), "")
	}
}

func TestRequestsUnreachableUpstreamIsSafe(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	setupRequestsEnv(t, base, requestsTestKey)
	logs := captureLog(t)
	for _, rec := range []*httptest.ResponseRecorder{
		doRequests(t, http.MethodGet, "/api/requests?action=search&q=x", "", ""),
		doRequests(t, http.MethodGet, "/api/requests", "", ""),
		doRequests(t, http.MethodPost, "/api/requests", "application/json", `{"mediaType":"movie","mediaId":603}`),
	} {
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "Jellyseerr is unreachable") {
			t.Fatalf("expected a short unreachable error, got %d %s", rec.Code, rec.Body.String())
		}
		assertNoLeak(t, "unreachable error", rec.Body.String(), base)
		if strings.Contains(rec.Body.String(), "127.0.0.1") {
			t.Fatalf("error leaks the upstream address: %s", rec.Body.String())
		}
	}
	assertNoLeak(t, "log output", logs.String(), "")
}

func TestRequestsUpstreamRedirectIsNotFollowed(t *testing.T) {
	var leaked int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "" {
			atomic.AddInt32(&leaked, 1)
		}
	}))
	defer other.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()
	setupRequestsEnv(t, redirector.URL, requestsTestKey)
	rec := doRequests(t, http.MethodGet, "/api/requests?action=search&q=x", "", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for a redirect, got %d", rec.Code)
	}
	if atomic.LoadInt32(&leaked) != 0 {
		t.Fatal("the API key must never follow a redirect")
	}
}

func TestRequestsRecentListsTitlesAndCachesLookups(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	logs := captureLog(t)

	rec := doRequests(t, http.MethodGet, "/api/requests", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var parsed RequestsRecentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if !parsed.Configured || len(parsed.Requests) != 2 {
		t.Fatalf("unexpected response %s", rec.Body.String())
	}
	a, b := parsed.Requests[0], parsed.Requests[1]
	if a.Title != "The Matrix" || a.Year != "1999" || a.Status != "approved" || a.Availability != "processing" || a.RequestedBy != "Anders" || a.MediaType != "movie" || a.TmdbID != 603 {
		t.Fatalf("unexpected first request %+v", a)
	}
	if b.Title != "Game of Thrones" || b.Status != "pending" || b.RequestedBy != "kid" || b.PosterPath != "/1XS1oqL89opfnbLl8WnZY1O1uJx.jpg" {
		t.Fatalf("unexpected second request %+v", b)
	}
	if a.CreatedAt != "2026-12-12T10:00:00Z" {
		t.Fatalf("unexpected createdAt %q", a.CreatedAt)
	}
	listCall := false
	for _, c := range f.calls {
		if c.Path == "/api/v1/request" && c.Method == http.MethodGet {
			listCall = true
			if c.Query != "take=12&skip=0&sort=added" {
				t.Fatalf("unexpected list query %q", c.Query)
			}
		}
	}
	if !listCall {
		t.Fatal("expected an upstream list call")
	}
	for _, leak := range []string{"anders@example.com", "plex-secret", "email"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("response leaks %q", leak)
		}
	}

	before := f.count()
	requestsListCache.mu.Lock()
	requestsListCache.entries = map[string]requestsCacheEntry{}
	requestsListCache.mu.Unlock()
	doRequests(t, http.MethodGet, "/api/requests", "", "")
	if got := f.count() - before; got != 1 {
		t.Fatalf("titles must be cached: expected only the list call, got %d calls", got)
	}
	assertNoLeak(t, "recent response", rec.Body.String(), f.srv.URL)
	assertNoLeak(t, "log output", logs.String(), "")
}

func TestRequestsTitleCacheIsBounded(t *testing.T) {
	resetRequestsState()
	defer resetRequestsState()
	for i := 1; i <= requestsTitleCacheMax+50; i++ {
		storeRequestsTitle("movie:"+itoa(i), requestsTitle{Title: "x"})
	}
	requestsTitles.mu.Lock()
	n := len(requestsTitles.entries)
	requestsTitles.mu.Unlock()
	if n > requestsTitleCacheMax {
		t.Fatalf("title cache grew to %d entries (max %d)", n, requestsTitleCacheMax)
	}
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestRequestsRequireAuth(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	t.Setenv("GLANCE_PASSCODE", "2468")
	t.Setenv("GLANCE_SESSION_SECRET", "test-session-secret-0123456789abcdef")
	for _, c := range []struct{ method, target, ct, body string }{
		{http.MethodGet, "/api/requests", "", ""},
		{http.MethodGet, "/api/requests?action=search&q=x", "", ""},
		{http.MethodGet, "/api/requests?action=poster&path=/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", "", ""},
		{http.MethodPost, "/api/requests", "application/json", `{"mediaType":"movie","mediaId":603}`},
		{http.MethodPost, "/api/requests", "text/plain", `x`},
		{http.MethodDelete, "/api/requests", "", ""},
	} {
		rec := doRequests(t, c.method, c.target, c.ct, c.body)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: expected 401, got %d", c.method, c.target, rec.Code)
		}
	}
	if f.count() != 0 {
		t.Fatalf("unauthenticated calls must not reach upstream, calls=%d", f.count())
	}
}

func TestRequestsRoutingAndMethods(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	cases := []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/api/requests/search?q=matrix", http.StatusOK},
		{http.MethodGet, "/api/requests/recent", http.StatusOK},
		{http.MethodGet, "/api/requests?action=recent", http.StatusOK},
		{http.MethodGet, "/api/requests/unknown", http.StatusNotFound},
		{http.MethodGet, "/api/requests?action=unknown", http.StatusNotFound},
		{http.MethodPut, "/api/requests", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/requests", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/requests?action=search&q=x", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/requests/poster", http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		rec := doRequests(t, c.method, c.target, "application/json", "")
		if rec.Code != c.want {
			t.Errorf("%s %s: expected %d, got %d", c.method, c.target, c.want, rec.Code)
		}
	}
}

func TestRequestsCrossSiteCreateIsRejected(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	req := httptest.NewRequest(http.MethodPost, "/api/requests", strings.NewReader(`{"mediaType":"movie","mediaId":603}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	RequestsHandler(rec, req)
	if rec.Code != http.StatusForbidden || f.count() != 0 {
		t.Fatalf("expected 403 without an upstream call, got %d (calls=%d)", rec.Code, f.count())
	}
}

func TestRequestsCreateRateLimit(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	for i := 0; i < requestsCreatePerMinute; i++ {
		rec := doRequests(t, http.MethodPost, "/api/requests", "application/json", `{"mediaType":"movie","mediaId":603}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("request %d: expected 201, got %d", i+1, rec.Code)
		}
	}
	rec := doRequests(t, http.MethodPost, "/api/requests", "application/json", `{"mediaType":"movie","mediaId":603}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d", rec.Code)
	}
	if f.count() != requestsCreatePerMinute {
		t.Fatalf("expected %d upstream creates, got %d", requestsCreatePerMinute, f.count())
	}

	l := &slidingLimiter{max: 2, window: time.Minute}
	now := time.Now()
	if !l.allow(now) || !l.allow(now) || l.allow(now) {
		t.Fatal("limiter must allow exactly max hits in a window")
	}
	if !l.allow(now.Add(61 * time.Second)) {
		t.Fatal("limiter must allow again once the window has passed")
	}
}

func TestRequestsPosterPathValidation(t *testing.T) {
	good := []string{"/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", "/abcdefghij.png", "/" + strings.Repeat("a", 64) + ".jpg"}
	bad := []string{
		"", "/", "/short.jpg", "/../x", "/../../etc/passwd.jpg", "/a/../f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg",
		"//evil.com/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", "https://evil.com/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg",
		"/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg?x=1", "/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg#x", "/f89U3ADr1oiB1s9GkdPOEpXUk5H.gif",
		"/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg\n", "f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", "/f89U3ADr1oiB1s9G%2e%2e.jpg",
		"/" + strings.Repeat("a", 65) + ".jpg", "/f89U3ADr1oiB1s9GkdPOEpXUk5H.JPG", "/f89U3ADr1o-B1s9GkdPOEpXUk5H.jpg",
	}
	for _, p := range good {
		if !validPosterPath(p) {
			t.Errorf("expected %q to be accepted", p)
		}
	}
	for _, p := range bad {
		if validPosterPath(p) {
			t.Errorf("expected %q to be rejected", p)
		}
	}
}

func TestRequestsPosterProxy(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	var hits int32
	var gotPath, gotKey, gotCookie string
	img := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		gotPath = r.URL.Path
		gotKey = r.Header.Get("X-Api-Key")
		gotCookie = r.Header.Get("Cookie")
		if strings.Contains(r.URL.Path, "huge") {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(bytes.Repeat([]byte("x"), requestsPosterMaxBytes+10))
			return
		}
		if strings.Contains(r.URL.Path, "html") {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<script>alert(1)</script>"))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("\xff\xd8\xff fake jpeg"))
	}))
	defer img.Close()
	origBase, origClient := tmdbPosterBaseURL, posterHTTPClient
	tmdbPosterBaseURL = img.URL + "/t/p/w185"
	posterHTTPClient = img.Client()
	defer func() { tmdbPosterBaseURL, posterHTTPClient = origBase, origClient }()

	req := httptest.NewRequest(http.MethodGet, "/api/requests?action=poster&path=%2Ff89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", nil)
	req.Header.Set("Cookie", "glance_auth=abc")
	rec := httptest.NewRecorder()
	RequestsHandler(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "\xff\xd8\xff fake jpeg" {
		t.Fatalf("expected the image, got %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("Cache-Control") != "private, max-age=86400" {
		t.Fatalf("unexpected headers %v", rec.Header())
	}
	if gotPath != "/t/p/w185/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg" || gotKey != "" || gotCookie != "" {
		t.Fatalf("unexpected poster fetch path=%q key=%q cookie=%q", gotPath, gotKey, gotCookie)
	}

	for _, p := range []string{"%2F..%2Fx", "https%3A%2F%2Fevil.com%2Fa.jpg", "%2Ff89U3ADr1oiB1s9GkdPOEpXUk5H.jpg%3Fx%3D1", ""} {
		rec = doRequests(t, http.MethodGet, "/api/requests?action=poster&path="+p, "", "")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("path %q: expected 400, got %d", p, rec.Code)
		}
	}
	before := atomic.LoadInt32(&hits)
	if before != 1 {
		t.Fatalf("invalid paths must not be fetched, hits=%d", before)
	}

	rec = doRequests(t, http.MethodGet, "/api/requests?action=poster&path=/hugehugehuge1.jpg", "", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("oversized poster: expected 502, got %d", rec.Code)
	}
	rec = doRequests(t, http.MethodGet, "/api/requests?action=poster&path=/htmlhtmlhtml1.jpg", "", "")
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "script") {
		t.Fatalf("non-image poster: expected 502 without the body, got %d %q", rec.Code, rec.Body.String())
	}
}

func TestRequestsPosterClientIsPublicOnly(t *testing.T) {
	f := newFakeJelly(t)
	setupRequestsEnv(t, f.srv.URL, requestsTestKey)
	var hits int32
	img := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
	}))
	defer img.Close()
	origBase := tmdbPosterBaseURL
	tmdbPosterBaseURL = img.URL + "/t/p/w185"
	defer func() { tmdbPosterBaseURL = origBase }()
	rec := doRequests(t, http.MethodGet, "/api/requests?action=poster&path=/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", "", "")
	if rec.Code != http.StatusBadGateway || atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("the default poster client must refuse loopback, got %d hits=%d", rec.Code, hits)
	}
	assertNoLeak(t, "poster error", rec.Body.String(), img.URL)
}
