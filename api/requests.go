package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"glance/auth"
	"glance/config"
)

// /api/requests backs the Requests slide with Jellyseerr. JELLYSEERR_URL and JELLYSEERR_API_KEY
// come only from the environment and the key is only sent upstream in X-Api-Key. Routes:
// GET /api/requests (recent), GET ?action=search&q=, GET ?action=poster&path=, POST /api/requests.
// The devserver also accepts /api/requests/recent, /api/requests/search and /api/requests/poster.
// Every helper lives in this file because Vercel treats each .go file in api/ as an entrypoint.

type RequestsMedia struct {
	ID           int    `json:"id"`
	MediaType    string `json:"mediaType"`
	Title        string `json:"title"`
	Year         string `json:"year"`
	PosterPath   string `json:"posterPath"`
	Overview     string `json:"overview"`
	Availability string `json:"availability"`
}

type RequestsSearchResponse struct {
	Configured bool            `json:"configured"`
	Query      string          `json:"query"`
	Results    []RequestsMedia `json:"results"`
}

type RequestsItem struct {
	ID           int    `json:"id"`
	MediaType    string `json:"mediaType"`
	TmdbID       int    `json:"tmdbId"`
	Title        string `json:"title"`
	Year         string `json:"year"`
	PosterPath   string `json:"posterPath"`
	Status       string `json:"status"`
	Availability string `json:"availability"`
	RequestedBy  string `json:"requestedBy"`
	CreatedAt    string `json:"createdAt"`
}

type RequestsRecentResponse struct {
	Configured bool           `json:"configured"`
	FetchedAt  string         `json:"fetchedAt"`
	Requests   []RequestsItem `json:"requests"`
}

type RequestsCreateResponse struct {
	OK     bool   `json:"ok"`
	Status string `json:"status"`
}

type jellyMediaInfo struct {
	MediaType string `json:"mediaType"`
	TmdbID    int    `json:"tmdbId"`
	Status    int    `json:"status"`
}

type jellySearchResult struct {
	ID           int             `json:"id"`
	MediaType    string          `json:"mediaType"`
	Title        string          `json:"title"`
	Name         string          `json:"name"`
	ReleaseDate  string          `json:"releaseDate"`
	FirstAirDate string          `json:"firstAirDate"`
	PosterPath   string          `json:"posterPath"`
	Overview     string          `json:"overview"`
	MediaInfo    *jellyMediaInfo `json:"mediaInfo"`
}

type jellyUser struct {
	DisplayName      string `json:"displayName"`
	Username         string `json:"username"`
	PlexUsername     string `json:"plexUsername"`
	JellyfinUsername string `json:"jellyfinUsername"`
}

type jellyRequest struct {
	ID          int            `json:"id"`
	Status      int            `json:"status"`
	CreatedAt   string         `json:"createdAt"`
	Media       jellyMediaInfo `json:"media"`
	RequestedBy jellyUser      `json:"requestedBy"`
}

type requestsTitle struct {
	Title      string
	Year       string
	PosterPath string
}

type requestsCacheEntry struct {
	at    time.Time
	value interface{}
}

// requestsBoundedCache is a small TTL cache that never holds more than max entries.
type requestsBoundedCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]requestsCacheEntry
}

type slidingLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   []time.Time
}

type requestsUpstreamError struct {
	status  int
	message string
}

func (e *requestsUpstreamError) Error() string { return e.message }

const (
	requestsMaxQueryRunes   = 100
	requestsMaxBodyBytes    = 4 << 10
	requestsOverviewRunes   = 300
	requestsTitleRunes      = 200
	requestsNameRunes       = 40
	requestsMaxResults      = 20
	requestsRecentTake      = 12
	requestsMaxUpstream     = 1 << 20
	requestsPosterMaxBytes  = 1 << 20
	requestsCreatePerMinute = 10
	requestsSearchPerMinute = 60
	requestsTitleCacheMax   = 500
	requestsSearchCacheMax  = 64
	requestsLookupWorkers   = 4
)

var (
	jellyHTTPClient = &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	posterHTTPClient  = newPublicOnlyClient(10 * time.Second)
	tmdbPosterBaseURL = "https://image.tmdb.org/t/p/w185"
	posterPathRe      = regexp.MustCompile(`^/[A-Za-z0-9]{10,64}\.(jpg|png)$`)

	requestsCreateLimiter = &slidingLimiter{max: requestsCreatePerMinute, window: time.Minute}
	requestsSearchLimiter = &slidingLimiter{max: requestsSearchPerMinute, window: time.Minute}

	requestsTitles      = &requestsBoundedCache{ttl: 24 * time.Hour, max: requestsTitleCacheMax}
	requestsSearchCache = &requestsBoundedCache{ttl: 5 * time.Minute, max: requestsSearchCacheMax}
	requestsListCache   = &requestsBoundedCache{ttl: 30 * time.Second, max: 1}

	errRequestsUnreachable = &requestsUpstreamError{status: http.StatusBadGateway, message: "Jellyseerr is unreachable"}
)

// resetRequestsState clears caches and rate limits (used by tests).
func resetRequestsState() {
	for _, c := range []*requestsBoundedCache{requestsTitles, requestsSearchCache, requestsListCache} {
		c.clear()
	}
	for _, l := range []*slidingLimiter{requestsCreateLimiter, requestsSearchLimiter} {
		l.mu.Lock()
		l.hits = nil
		l.mu.Unlock()
	}
}

// allow records a hit and reports whether it fits within max hits per window.
func (l *slidingLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.hits[:0]
	for _, t := range l.hits {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	l.hits = kept
	if len(l.hits) >= l.max {
		return false
	}
	l.hits = append(l.hits, now)
	return true
}

func (c *requestsBoundedCache) get(key string) (interface{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) >= c.ttl {
		return nil, false
	}
	return e.value, true
}

// set stores a value, first dropping expired entries and then the oldest one when full.
func (c *requestsBoundedCache) set(key string, v interface{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]requestsCacheEntry{}
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.max {
		oldestKey := ""
		var oldest time.Time
		for k, e := range c.entries {
			if time.Since(e.at) >= c.ttl {
				delete(c.entries, k)
				continue
			}
			if oldestKey == "" || e.at.Before(oldest) {
				oldestKey, oldest = k, e.at
			}
		}
		if len(c.entries) >= c.max && oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = requestsCacheEntry{at: time.Now(), value: v}
}

func (c *requestsBoundedCache) clear() {
	c.mu.Lock()
	c.entries = map[string]requestsCacheEntry{}
	c.mu.Unlock()
}

func storeRequestsTitle(key string, t requestsTitle) {
	requestsTitles.set(key, t)
}

// jellyseerrSettings returns the API base and key, or false when the slide or either env var is unusable.
func jellyseerrSettings() (string, string, bool) {
	key := strings.TrimSpace(os.Getenv("JELLYSEERR_API_KEY"))
	raw := strings.TrimSpace(os.Getenv("JELLYSEERR_URL"))
	if key == "" || raw == "" {
		return "", "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", false
	}
	cfg, _, _, err := config.LoadNormalizedConfig()
	if err != nil || cfg.Slides.Requests == nil || !*cfg.Slides.Requests {
		return "", "", false
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/") + "/api/v1", key, true
}

// RequestsHandler serves /api/requests on Vercel (and locally via cmd/devserver).
func RequestsHandler(w http.ResponseWriter, r *http.Request) {
	if !auth.RequireAuth(w, r) {
		return
	}
	action, ok := requestsAction(r)
	if !ok {
		auth.WriteJSONError(w, http.StatusNotFound, "not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if action == "create" {
			auth.WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
	case http.MethodPost:
		if action != "create" {
			auth.WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
	default:
		auth.WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	base, key, configured := jellyseerrSettings()
	switch action {
	case "recent":
		handleRequestsRecent(w, base, key, configured)
	case "search":
		handleRequestsSearch(w, r, base, key, configured)
	case "poster":
		handleRequestsPoster(w, r, configured)
	case "create":
		handleRequestsCreate(w, r, base, key, configured)
	}
}

// requestsAction resolves the action from a /api/requests/<action> sub-path or ?action=.
func requestsAction(r *http.Request) (string, bool) {
	sub := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/requests"), "/")
	action := sub
	if sub == "" {
		action = r.URL.Query().Get("action")
	}
	switch action {
	case "":
		if r.Method == http.MethodPost {
			return "create", true
		}
		return "recent", true
	case "recent", "search", "poster":
		return action, true
	case "create":
		if sub != "" {
			return "", false
		}
		return action, true
	}
	return "", false
}

func writeRequestsJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeRequestsError(w http.ResponseWriter, err error) {
	var ue *requestsUpstreamError
	if errors.As(err, &ue) {
		auth.WriteJSONError(w, ue.status, ue.message)
		return
	}
	auth.WriteJSONError(w, http.StatusBadGateway, "Jellyseerr error")
}

func handleRequestsSearch(w http.ResponseWriter, r *http.Request, base, key string, configured bool) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		auth.WriteJSONError(w, http.StatusBadRequest, "Type something to search for")
		return
	}
	if !utf8.ValidString(q) || utf8.RuneCountInString(q) > requestsMaxQueryRunes {
		auth.WriteJSONError(w, http.StatusBadRequest, "Search is too long")
		return
	}
	if !configured {
		writeRequestsJSON(w, http.StatusOK, RequestsSearchResponse{Query: q, Results: []RequestsMedia{}})
		return
	}
	cacheKey := strings.ToLower(q)
	if v, ok := requestsSearchCache.get(cacheKey); ok {
		writeRequestsJSON(w, http.StatusOK, RequestsSearchResponse{Configured: true, Query: q, Results: v.([]RequestsMedia)})
		return
	}
	if !requestsSearchLimiter.allow(time.Now()) {
		w.Header().Set("Retry-After", "60")
		auth.WriteJSONError(w, http.StatusTooManyRequests, "Too many searches, try again in a minute")
		return
	}
	query := "query=" + strings.ReplaceAll(url.QueryEscape(q), "+", "%20") + "&page=1"
	var body struct {
		Results []jellySearchResult `json:"results"`
	}
	if err := jellyGet(base, key, "/search?"+query, &body); err != nil {
		writeRequestsError(w, err)
		return
	}
	results := mapSearchResults(body.Results)
	requestsSearchCache.set(cacheKey, results)
	writeRequestsJSON(w, http.StatusOK, RequestsSearchResponse{Configured: true, Query: q, Results: results})
}

// mapSearchResults keeps movies and shows with a valid id and copies only whitelisted fields.
func mapSearchResults(in []jellySearchResult) []RequestsMedia {
	out := make([]RequestsMedia, 0, len(in))
	for _, r := range in {
		if (r.MediaType != "movie" && r.MediaType != "tv") || r.ID <= 0 {
			continue
		}
		title, date := r.Title, r.ReleaseDate
		if r.MediaType == "tv" {
			title, date = r.Name, r.FirstAirDate
		}
		avail := ""
		if r.MediaInfo != nil {
			avail = availabilityLabel(r.MediaInfo.Status)
		}
		out = append(out, RequestsMedia{
			ID:           r.ID,
			MediaType:    r.MediaType,
			Title:        clipRunes(cleanText(title), requestsTitleRunes),
			Year:         yearOf(date),
			PosterPath:   safePosterPath(r.PosterPath),
			Overview:     clipRunes(cleanText(r.Overview), requestsOverviewRunes),
			Availability: avail,
		})
		if len(out) >= requestsMaxResults {
			break
		}
	}
	return out
}

func handleRequestsRecent(w http.ResponseWriter, base, key string, configured bool) {
	if !configured {
		writeRequestsJSON(w, http.StatusOK, RequestsRecentResponse{FetchedAt: time.Now().UTC().Format(time.RFC3339), Requests: []RequestsItem{}})
		return
	}
	if v, ok := requestsListCache.get("recent"); ok {
		writeRequestsJSON(w, http.StatusOK, v)
		return
	}
	var body struct {
		Results []jellyRequest `json:"results"`
	}
	path := "/request?take=" + strconv.Itoa(requestsRecentTake) + "&skip=0&sort=added"
	if err := jellyGet(base, key, path, &body); err != nil {
		writeRequestsError(w, err)
		return
	}
	items := make([]RequestsItem, 0, len(body.Results))
	for _, jr := range body.Results {
		mt := jr.Media.MediaType
		if (mt != "movie" && mt != "tv") || jr.Media.TmdbID <= 0 {
			continue
		}
		items = append(items, RequestsItem{
			ID:           jr.ID,
			MediaType:    mt,
			TmdbID:       jr.Media.TmdbID,
			Status:       requestStatusLabel(jr.Status),
			Availability: availabilityLabel(jr.Media.Status),
			RequestedBy:  requesterName(jr.RequestedBy),
			CreatedAt:    normalizeTimestamp(jr.CreatedAt),
		})
		if len(items) >= requestsRecentTake {
			break
		}
	}
	fillRequestTitles(base, key, items)
	resp := RequestsRecentResponse{Configured: true, FetchedAt: time.Now().UTC().Format(time.RFC3339), Requests: items}
	requestsListCache.set("recent", resp)
	writeRequestsJSON(w, http.StatusOK, resp)
}

// fillRequestTitles looks up titles (cached for a day) with a few parallel workers.
func fillRequestTitles(base, key string, items []RequestsItem) {
	sem := make(chan struct{}, requestsLookupWorkers)
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		go func(it *RequestsItem) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			t := lookupRequestTitle(base, key, it.MediaType, it.TmdbID)
			it.Title, it.Year, it.PosterPath = t.Title, t.Year, t.PosterPath
		}(&items[i])
	}
	wg.Wait()
}

func lookupRequestTitle(base, key, mediaType string, tmdbID int) requestsTitle {
	cacheKey := mediaType + ":" + strconv.Itoa(tmdbID)
	if v, ok := requestsTitles.get(cacheKey); ok {
		return v.(requestsTitle)
	}
	var body struct {
		Title        string `json:"title"`
		Name         string `json:"name"`
		ReleaseDate  string `json:"releaseDate"`
		FirstAirDate string `json:"firstAirDate"`
		PosterPath   string `json:"posterPath"`
	}
	if err := jellyGet(base, key, "/"+mediaType+"/"+strconv.Itoa(tmdbID), &body); err != nil {
		return requestsTitle{Title: "Unknown title"}
	}
	t := requestsTitle{Title: body.Title, Year: yearOf(body.ReleaseDate), PosterPath: safePosterPath(body.PosterPath)}
	if mediaType == "tv" {
		t.Title, t.Year = body.Name, yearOf(body.FirstAirDate)
	}
	t.Title = clipRunes(cleanText(t.Title), requestsTitleRunes)
	if t.Title == "" {
		t.Title = "Unknown title"
	}
	storeRequestsTitle(cacheKey, t)
	return t
}

func handleRequestsCreate(w http.ResponseWriter, r *http.Request, base, key string, configured bool) {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		auth.WriteJSONError(w, http.StatusForbidden, "cross-site requests are not allowed")
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		auth.WriteJSONError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, requestsMaxBodyBytes))
	if err != nil {
		auth.WriteJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	mediaType, mediaID, ok := parseCreateBody(raw)
	if !ok {
		auth.WriteJSONError(w, http.StatusBadRequest, "mediaType must be movie or tv and mediaId a positive integer")
		return
	}
	if !configured {
		auth.WriteJSONError(w, http.StatusServiceUnavailable, "Requests are not configured")
		return
	}
	if !requestsCreateLimiter.allow(time.Now()) {
		w.Header().Set("Retry-After", "60")
		auth.WriteJSONError(w, http.StatusTooManyRequests, "Too many requests, try again in a minute")
		return
	}

	payload := map[string]interface{}{"mediaType": mediaType, "mediaId": mediaID}
	if mediaType == "tv" {
		payload["seasons"] = "all"
	}
	var created struct {
		Status int `json:"status"`
	}
	if err := jellyDo(http.MethodPost, base, key, "/request", payload, &created); err != nil {
		writeRequestsError(w, err)
		return
	}
	requestsSearchCache.clear()
	requestsListCache.clear()
	writeRequestsJSON(w, http.StatusCreated, RequestsCreateResponse{OK: true, Status: requestStatusLabel(created.Status)})
}

// parseCreateBody accepts mediaType "movie" or "tv" and a positive integer mediaId, ignoring other fields.
func parseCreateBody(raw []byte) (string, int, bool) {
	var body struct {
		MediaType string          `json:"mediaType"`
		MediaID   json.RawMessage `json:"mediaId"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", 0, false
	}
	if body.MediaType != "movie" && body.MediaType != "tv" {
		return "", 0, false
	}
	id, err := strconv.ParseInt(string(body.MediaID), 10, 32)
	if err != nil || id <= 0 {
		return "", 0, false
	}
	return body.MediaType, int(id), true
}

func handleRequestsPoster(w http.ResponseWriter, r *http.Request, configured bool) {
	p := r.URL.Query().Get("path")
	if !validPosterPath(p) {
		auth.WriteJSONError(w, http.StatusBadRequest, "invalid poster path")
		return
	}
	if !configured {
		auth.WriteJSONError(w, http.StatusNotFound, "not found")
		return
	}
	resp, err := posterHTTPClient.Get(tmdbPosterBaseURL + p)
	if err != nil {
		log.Printf("[requests] poster fetch failed: %v", redactURLError(err))
		auth.WriteJSONError(w, http.StatusBadGateway, "poster unavailable")
		return
	}
	defer resp.Body.Close()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") {
		auth.WriteJSONError(w, http.StatusBadGateway, "poster unavailable")
		return
	}
	img, err := io.ReadAll(io.LimitReader(resp.Body, requestsPosterMaxBytes+1))
	if err != nil || len(img) > requestsPosterMaxBytes {
		auth.WriteJSONError(w, http.StatusBadGateway, "poster unavailable")
		return
	}
	outType := "image/jpeg"
	if strings.HasSuffix(p, ".png") {
		outType = "image/png"
	}
	w.Header().Set("Content-Type", outType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(img)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img)
}

func validPosterPath(p string) bool {
	return posterPathRe.MatchString(p)
}

func safePosterPath(p string) string {
	if validPosterPath(p) {
		return p
	}
	return ""
}

func jellyGet(base, key, path string, out interface{}) error {
	return jellyDo(http.MethodGet, base, key, path, nil, out)
}

// jellyDo calls Jellyseerr and maps failures to short messages without the URL, key or upstream body.
func jellyDo(method, base, key, path string, payload interface{}, out interface{}) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, base+path, body)
	if err != nil {
		return errRequestsUnreachable
	}
	req.Header.Set("X-Api-Key", key)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := jellyHTTPClient.Do(req)
	if err != nil {
		log.Printf("[requests] %s %s failed: %v", method, logPath(path), redactURLError(err))
		return errRequestsUnreachable
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		log.Printf("[requests] %s %s: upstream status %d", method, logPath(path), resp.StatusCode)
		return upstreamStatusError(resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, requestsMaxUpstream)).Decode(out); err != nil {
		log.Printf("[requests] %s %s: invalid response", method, logPath(path))
		return &requestsUpstreamError{status: http.StatusBadGateway, message: "Jellyseerr sent an invalid response"}
	}
	return nil
}

// logPath drops the query string so search terms are not written to logs.
func logPath(p string) string {
	if i := strings.IndexByte(p, '?'); i >= 0 {
		return p[:i]
	}
	return p
}

func upstreamStatusError(status int) error {
	switch {
	case status == http.StatusConflict:
		return &requestsUpstreamError{status: http.StatusConflict, message: "Already requested"}
	case status == http.StatusUnauthorized:
		return &requestsUpstreamError{status: http.StatusBadGateway, message: "Jellyseerr rejected the API key"}
	case status == http.StatusForbidden:
		return &requestsUpstreamError{status: http.StatusBadGateway, message: "Jellyseerr refused the request"}
	case status == http.StatusTooManyRequests:
		return &requestsUpstreamError{status: http.StatusBadGateway, message: "Jellyseerr is busy, try again later"}
	case status >= 300 && status < 400:
		return &requestsUpstreamError{status: http.StatusBadGateway, message: "Jellyseerr redirected, check JELLYSEERR_URL"}
	}
	return &requestsUpstreamError{status: http.StatusBadGateway, message: fmt.Sprintf("Jellyseerr error (HTTP %d)", status)}
}

func availabilityLabel(status int) string {
	switch status {
	case 2:
		return "pending"
	case 3:
		return "processing"
	case 4:
		return "partial"
	case 5:
		return "available"
	}
	return ""
}

func requestStatusLabel(status int) string {
	switch status {
	case 1:
		return "pending"
	case 2:
		return "approved"
	case 3:
		return "declined"
	case 4:
		return "failed"
	case 5:
		return "completed"
	}
	return "unknown"
}

func requesterName(u jellyUser) string {
	for _, n := range []string{u.DisplayName, u.Username, u.JellyfinUsername, u.PlexUsername} {
		if n = clipRunes(cleanText(n), requestsNameRunes); n != "" && !strings.Contains(n, "@") {
			return n
		}
	}
	return "Someone"
}

func normalizeTimestamp(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func yearOf(date string) string {
	if len(date) < 4 {
		return ""
	}
	if _, err := strconv.Atoi(date[:4]); err != nil {
		return ""
	}
	return date[:4]
}

// cleanText collapses whitespace and drops control characters.
func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n])) + "…"
}
