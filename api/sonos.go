package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"log"
	"mime"
	"net"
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

type SonosSpeakerState struct {
	Name           string `json:"name"`
	Reachable      bool   `json:"reachable"`
	TransportState string `json:"transportState"`
	Volume         int    `json:"volume"`
	Muted          bool   `json:"muted"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Album          string `json:"album"`
	HasArt         bool   `json:"hasArt"`
}

type SonosStateResponse struct {
	Configured bool                `json:"configured"`
	Error      string              `json:"error,omitempty"`
	FetchedAt  string              `json:"fetchedAt"`
	Speakers   []SonosSpeakerState `json:"speakers"`
}

type SonosFavorite struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	HasArt bool   `json:"hasArt"`
}

type SonosFavoritesResponse struct {
	Configured bool            `json:"configured"`
	Items      []SonosFavorite `json:"items"`
}

type sonosSpeaker struct {
	Name string
	IP   string
}

type sonosItem struct {
	public   SonosFavorite
	objectID string
	uri      string
	meta     string
	artPath  string
	sourceIP string
}

type sonosSnapshot struct {
	resp    SonosStateResponse
	artPath map[string]string
}

type sonosFavoritesSnapshot struct {
	items []sonosItem
	byID  map[string]sonosItem
}

type sonosFault struct{ code string }

func (e *sonosFault) Error() string { return "upnp fault " + e.code }

type didlEntry struct {
	ID            string   `xml:"id,attr"`
	Title         string   `xml:"title"`
	Creator       string   `xml:"creator"`
	Album         string   `xml:"album"`
	Class         string   `xml:"class"`
	Art           []string `xml:"albumArtURI"`
	Res           []string `xml:"res"`
	ResMD         string   `xml:"resMD"`
	StreamContent string   `xml:"streamContent"`
}

type didlLite struct {
	Items      []didlEntry `xml:"item"`
	Containers []didlEntry `xml:"container"`
}

const (
	sonosMaxSpeakers       = 16
	sonosNameRunes         = 40
	sonosTextRunes         = 200
	sonosMaxBodyBytes      = 4 << 10
	sonosMaxSOAPBytes      = 2 << 20
	sonosArtMaxBytes       = 2 << 20
	sonosMaxArtPath        = 2048
	sonosMaxBrowse         = 100
	sonosControlPerMinute  = 60
	sonosWorkers           = 4
	sonosSpeakerTimeout    = 3 * time.Second
	sonosPlayTimeout       = 8 * time.Second
	sonosStateTTL          = 2 * time.Second
	sonosFavoritesTTL      = 60 * time.Second
	sonosAVTransportPath   = "/MediaRenderer/AVTransport/Control"
	sonosRenderingPath     = "/MediaRenderer/RenderingControl/Control"
	sonosContentDirPath    = "/MediaServer/ContentDirectory/Control"
	sonosDescriptionPath   = "/xml/device_description.xml"
	sonosAVTransportURN    = "urn:schemas-upnp-org:service:AVTransport:1"
	sonosRenderingURN      = "urn:schemas-upnp-org:service:RenderingControl:1"
	sonosContentDirURN     = "urn:schemas-upnp-org:service:ContentDirectory:1"
	sonosPlaylistContainer = "object.container.playlistContainer"
)

var (
	sonosPort      = 1400
	sonosTransport = &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: time.Second}).DialContext,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	}
	sonosHTTPClient = &http.Client{
		Transport: sonosTransport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	sonosArtClient = &http.Client{
		Transport: sonosTransport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	sonosControlLimiter = &slidingLimiter{max: sonosControlPerMinute, window: time.Minute}
	sonosUDNRe          = regexp.MustCompile(`^uuid:(RINCON_[0-9A-Za-z]{8,40})$`)
	sonosItemIDRe       = regexp.MustCompile(`^[0-9a-f]{16}$`)
	sonosArtTypes       = map[string]bool{"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true}

	sonosCacheMu  sync.Mutex
	sonosFetchMu  sync.Mutex
	sonosCache    *sonosSnapshot
	sonosCacheAt  time.Time
	sonosCacheGen int

	sonosFavMu    sync.Mutex
	sonosFavCache *sonosFavoritesSnapshot
	sonosFavAt    time.Time

	sonosUDNMu    sync.Mutex
	sonosUDNCache = map[string]string{}
)

// resetSonosState clears caches and the rate limit (used by tests).
func resetSonosState() {
	sonosCacheMu.Lock()
	sonosCache, sonosCacheAt = nil, time.Time{}
	sonosCacheGen++
	sonosCacheMu.Unlock()
	sonosFavMu.Lock()
	sonosFavCache, sonosFavAt = nil, time.Time{}
	sonosFavMu.Unlock()
	sonosUDNMu.Lock()
	sonosUDNCache = map[string]string{}
	sonosUDNMu.Unlock()
	sonosControlLimiter.mu.Lock()
	sonosControlLimiter.hits = nil
	sonosControlLimiter.mu.Unlock()
}

// parseSonosSpeakers validates "Name=ip,Name=ip" and accepts only private or loopback addresses.
func parseSonosSpeakers(raw string) ([]sonosSpeaker, error) {
	out := []sonosSpeaker{}
	seenName := map[string]bool{}
	seenIP := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, ipText, ok := strings.Cut(part, "=")
		if !ok {
			return nil, errors.New("each speaker must be name=ip")
		}
		name = strings.TrimSpace(name)
		if !utf8.ValidString(name) || name != cleanText(name) || name == "" || utf8.RuneCountInString(name) > sonosNameRunes {
			return nil, errors.New("speaker names must be 1-40 characters")
		}
		ip := net.ParseIP(strings.TrimSpace(ipText))
		if ip == nil || !(ip.IsPrivate() || ip.IsLoopback()) {
			return nil, errors.New("speaker addresses must be private or loopback IPs")
		}
		key := strings.ToLower(name)
		if seenName[key] || seenIP[ip.String()] {
			return nil, errors.New("duplicate speaker")
		}
		seenName[key], seenIP[ip.String()] = true, true
		out = append(out, sonosSpeaker{Name: name, IP: ip.String()})
		if len(out) > sonosMaxSpeakers {
			return nil, errors.New("too many speakers")
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no speakers")
	}
	return out, nil
}

// sonosSettings returns the speakers, whether the slide is usable, and a short setup error.
func sonosSettings() ([]sonosSpeaker, bool, string) {
	raw := strings.TrimSpace(os.Getenv("SONOS_SPEAKERS"))
	if raw == "" {
		return nil, false, ""
	}
	cfg, _, _, err := config.LoadNormalizedConfig()
	if err != nil || cfg.Slides.Sonos == nil || !*cfg.Slides.Sonos {
		return nil, false, ""
	}
	speakers, err := parseSonosSpeakers(raw)
	if err != nil {
		log.Printf("[sonos] SONOS_SPEAKERS is invalid: %v", err)
		return nil, false, "SONOS_SPEAKERS is invalid"
	}
	return speakers, true, ""
}

// SonosHandler serves /api/sonos (and /api/sonos/<action> via cmd/devserver).
func SonosHandler(w http.ResponseWriter, r *http.Request) {
	if !auth.RequireAuth(w, r) {
		return
	}
	action, ok := sonosAction(r)
	if !ok {
		auth.WriteJSONError(w, http.StatusNotFound, "not found")
		return
	}
	wantMethod := http.MethodGet
	if action == "control" {
		wantMethod = http.MethodPost
	}
	if r.Method != wantMethod {
		auth.WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	speakers, configured, setupErr := sonosSettings()
	switch action {
	case "state":
		handleSonosState(w, speakers, configured, setupErr)
	case "art":
		handleSonosArt(w, r, speakers, configured)
	case "favorites":
		handleSonosFavorites(w, speakers, configured)
	case "control":
		handleSonosControl(w, r, speakers, configured)
	}
}

// sonosAction resolves the action from a /api/sonos/<action> sub-path or ?action=.
func sonosAction(r *http.Request) (string, bool) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/sonos"), "/")
	if action == "" {
		action = r.URL.Query().Get("action")
	}
	switch action {
	case "":
		if r.Method == http.MethodPost {
			return "control", true
		}
		return "state", true
	case "state", "art", "favorites", "control":
		return action, true
	}
	return "", false
}

func writeSonosJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func findSonosSpeaker(speakers []sonosSpeaker, name string) (sonosSpeaker, bool) {
	for _, s := range speakers {
		if s.Name == name {
			return s, true
		}
	}
	return sonosSpeaker{}, false
}

func invalidateSonosState() {
	sonosCacheMu.Lock()
	sonosCache, sonosCacheAt = nil, time.Time{}
	sonosCacheGen++
	sonosCacheMu.Unlock()
}

// sonosSnapshotFor returns cached state or queries every speaker, one fetch at a time.
func sonosSnapshotFor(speakers []sonosSpeaker) *sonosSnapshot {
	sonosCacheMu.Lock()
	if sonosCache != nil && time.Since(sonosCacheAt) < sonosStateTTL {
		s := sonosCache
		sonosCacheMu.Unlock()
		return s
	}
	sonosCacheMu.Unlock()

	sonosFetchMu.Lock()
	defer sonosFetchMu.Unlock()
	sonosCacheMu.Lock()
	if sonosCache != nil && time.Since(sonosCacheAt) < sonosStateTTL {
		s := sonosCache
		sonosCacheMu.Unlock()
		return s
	}
	gen := sonosCacheGen
	sonosCacheMu.Unlock()

	states := make([]SonosSpeakerState, len(speakers))
	arts := make([]string, len(speakers))
	sem := make(chan struct{}, sonosWorkers)
	var wg sync.WaitGroup
	for i := range speakers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			states[i], arts[i] = querySonosSpeaker(speakers[i])
		}(i)
	}
	wg.Wait()
	snap := &sonosSnapshot{
		resp:    SonosStateResponse{Configured: true, FetchedAt: time.Now().UTC().Format(time.RFC3339), Speakers: states},
		artPath: map[string]string{},
	}
	for i, s := range speakers {
		if arts[i] != "" {
			snap.artPath[s.Name] = arts[i]
		}
	}
	sonosCacheMu.Lock()
	if gen == sonosCacheGen {
		sonosCache, sonosCacheAt = snap, time.Now()
	}
	sonosCacheMu.Unlock()
	return snap
}

func handleSonosState(w http.ResponseWriter, speakers []sonosSpeaker, configured bool, setupErr string) {
	if !configured {
		writeSonosJSON(w, http.StatusOK, SonosStateResponse{Error: setupErr, FetchedAt: time.Now().UTC().Format(time.RFC3339), Speakers: []SonosSpeakerState{}})
		return
	}
	writeSonosJSON(w, http.StatusOK, sonosSnapshotFor(speakers).resp)
}

// querySonosSpeaker reads transport, track, volume and mute; any failure marks the speaker unreachable.
func querySonosSpeaker(s sonosSpeaker) (SonosSpeakerState, string) {
	st := SonosSpeakerState{Name: s.Name, TransportState: "stopped"}
	ctx, cancel := context.WithTimeout(context.Background(), sonosSpeakerTimeout)
	defer cancel()
	transport, err := sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "GetTransportInfo", [][2]string{{"InstanceID", "0"}})
	if err != nil {
		log.Printf("[sonos] %s: state unavailable", s.Name)
		return st, ""
	}
	pos, err := sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "GetPositionInfo", [][2]string{{"InstanceID", "0"}})
	if err != nil {
		log.Printf("[sonos] %s: track unavailable", s.Name)
		return st, ""
	}
	vol, err := sonosCall(ctx, s.IP, sonosRenderingPath, sonosRenderingURN, "GetVolume", [][2]string{{"InstanceID", "0"}, {"Channel", "Master"}})
	if err != nil {
		log.Printf("[sonos] %s: volume unavailable", s.Name)
		return st, ""
	}
	mute, err := sonosCall(ctx, s.IP, sonosRenderingPath, sonosRenderingURN, "GetMute", [][2]string{{"InstanceID", "0"}, {"Channel", "Master"}})
	if err != nil {
		log.Printf("[sonos] %s: mute unavailable", s.Name)
		return st, ""
	}
	st.Reachable = true
	st.TransportState = sonosTransportLabel(transport["CurrentTransportState"])
	if v, err := strconv.Atoi(strings.TrimSpace(vol["CurrentVolume"])); err == nil && v >= 0 && v <= 100 {
		st.Volume = v
	}
	st.Muted = strings.TrimSpace(mute["CurrentMute"]) == "1"
	art := ""
	st.Title, st.Artist, st.Album, art = sonosTrackInfo(pos["TrackURI"], pos["TrackMetaData"], s.IP)
	st.HasArt = art != ""
	return st, art
}

func sonosTransportLabel(raw string) string {
	switch strings.TrimSpace(raw) {
	case "PLAYING":
		return "playing"
	case "PAUSED_PLAYBACK":
		return "paused"
	case "TRANSITIONING":
		return "transitioning"
	}
	return "stopped"
}

// sonosTrackInfo pulls title, artist, album and a validated art path from the DIDL-Lite track metadata.
func sonosTrackInfo(trackURI, meta, ip string) (string, string, string, string) {
	var title, artist, album, art string
	if e, ok := parseDIDLFirst(meta); ok {
		title, artist, album = e.Title, e.Creator, e.Album
		if sc := cleanText(e.StreamContent); sc != "" && artist == "" {
			if a, t, ok := strings.Cut(sc, " - "); ok {
				artist, title = a, t
			} else {
				title = sc
			}
		}
		if len(e.Art) > 0 {
			art = sonosArtPath(e.Art[0], ip)
		}
	}
	if strings.HasPrefix(title, "x-sonos") || strings.HasPrefix(title, "x-rincon") {
		title = ""
	}
	if title == "" {
		switch {
		case strings.HasPrefix(trackURI, "x-sonos-htastream:"):
			title = "TV"
		case strings.HasPrefix(trackURI, "x-rincon-stream:"):
			title = "Line-in"
		}
	}
	clip := func(s string) string { return clipRunes(cleanText(s), sonosTextRunes) }
	return clip(title), clip(artist), clip(album), art
}

func parseDIDL(meta string) (didlLite, bool) {
	var d didlLite
	meta = strings.TrimSpace(meta)
	if meta == "" || meta == "NOT_IMPLEMENTED" {
		return d, false
	}
	if err := xml.Unmarshal([]byte(meta), &d); err != nil {
		return d, false
	}
	return d, true
}

func parseDIDLFirst(meta string) (didlEntry, bool) {
	d, ok := parseDIDL(meta)
	if !ok {
		return didlEntry{}, false
	}
	if len(d.Items) > 0 {
		return d.Items[0], true
	}
	if len(d.Containers) > 0 {
		return d.Containers[0], true
	}
	return didlEntry{}, false
}

// sonosArtPath keeps only /getaa, /img/ or /i/ paths on the speaker itself, or "" when unusable.
func sonosArtPath(raw, ip string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > sonosMaxArtPath {
		return ""
	}
	for _, r := range raw {
		if r < 0x21 || r == 0x7f || r == '\\' {
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return ""
	}
	if u.Scheme != "" || u.Host != "" {
		if u.Scheme != "http" || u.Host != net.JoinHostPort(ip, strconv.Itoa(sonosPort)) {
			return ""
		}
	}
	p := u.EscapedPath()
	if strings.Contains(p, "..") || strings.Contains(p, "//") || strings.Contains(strings.ToLower(p), "%2e") {
		return ""
	}
	if !(p == "/getaa" || strings.HasPrefix(p, "/img/") || strings.HasPrefix(p, "/i/")) {
		return ""
	}
	if u.RawQuery != "" {
		return p + "?" + u.RawQuery
	}
	return p
}

func handleSonosArt(w http.ResponseWriter, r *http.Request, speakers []sonosSpeaker, configured bool) {
	if !configured {
		auth.WriteJSONError(w, http.StatusNotFound, "not found")
		return
	}
	q := r.URL.Query()
	var ip, path string
	if itemID := q.Get("item"); itemID != "" {
		item, ok := lookupSonosItem(speakers, itemID)
		if !ok || item.artPath == "" {
			auth.WriteJSONError(w, http.StatusNotFound, "no art")
			return
		}
		ip, path = item.sourceIP, item.artPath
	} else {
		s, ok := findSonosSpeaker(speakers, q.Get("speaker"))
		if !ok {
			auth.WriteJSONError(w, http.StatusNotFound, "unknown speaker")
			return
		}
		path = sonosSnapshotFor(speakers).artPath[s.Name]
		if path == "" {
			auth.WriteJSONError(w, http.StatusNotFound, "no art")
			return
		}
		ip = s.IP
	}
	resp, err := sonosArtClient.Get("http://" + net.JoinHostPort(ip, strconv.Itoa(sonosPort)) + path)
	if err != nil {
		auth.WriteJSONError(w, http.StatusBadGateway, "art unavailable")
		return
	}
	defer resp.Body.Close()
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	ct = strings.ToLower(ct)
	if resp.StatusCode != http.StatusOK || !sonosArtTypes[ct] {
		auth.WriteJSONError(w, http.StatusBadGateway, "art unavailable")
		return
	}
	img, err := io.ReadAll(io.LimitReader(resp.Body, sonosArtMaxBytes+1))
	if err != nil || len(img) > sonosArtMaxBytes || len(img) == 0 {
		auth.WriteJSONError(w, http.StatusBadGateway, "art unavailable")
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(img)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img)
}

func handleSonosFavorites(w http.ResponseWriter, speakers []sonosSpeaker, configured bool) {
	if !configured {
		writeSonosJSON(w, http.StatusOK, SonosFavoritesResponse{Items: []SonosFavorite{}})
		return
	}
	snap, err := sonosFavoritesFor(speakers, false)
	if err != nil {
		auth.WriteJSONError(w, http.StatusBadGateway, "No speaker responded")
		return
	}
	items := make([]SonosFavorite, 0, len(snap.items))
	for _, it := range snap.items {
		items = append(items, it.public)
	}
	writeSonosJSON(w, http.StatusOK, SonosFavoritesResponse{Configured: true, Items: items})
}

// sonosFavoritesFor returns cached favorites and playlists, browsing the first speaker that answers.
func sonosFavoritesFor(speakers []sonosSpeaker, force bool) (*sonosFavoritesSnapshot, error) {
	sonosFavMu.Lock()
	defer sonosFavMu.Unlock()
	if !force && sonosFavCache != nil && time.Since(sonosFavAt) < sonosFavoritesTTL {
		return sonosFavCache, nil
	}
	for _, s := range speakers {
		items, err := browseSonosFavorites(s)
		if err != nil {
			log.Printf("[sonos] %s: favorites unavailable", s.Name)
			continue
		}
		snap := &sonosFavoritesSnapshot{items: items, byID: map[string]sonosItem{}}
		for _, it := range items {
			snap.byID[it.public.ID] = it
		}
		sonosFavCache, sonosFavAt = snap, time.Now()
		return snap, nil
	}
	return nil, errors.New("no speaker responded")
}

// lookupSonosItem finds an item the server listed earlier, re-browsing once if the cache is stale.
func lookupSonosItem(speakers []sonosSpeaker, id string) (sonosItem, bool) {
	if !sonosItemIDRe.MatchString(id) {
		return sonosItem{}, false
	}
	sonosFavMu.Lock()
	snap := sonosFavCache
	fresh := snap != nil && time.Since(sonosFavAt) < sonosFavoritesTTL
	sonosFavMu.Unlock()
	if snap != nil {
		if it, ok := snap.byID[id]; ok {
			return it, true
		}
	}
	if fresh {
		return sonosItem{}, false
	}
	snap, err := sonosFavoritesFor(speakers, true)
	if err != nil {
		return sonosItem{}, false
	}
	it, ok := snap.byID[id]
	return it, ok
}

func browseSonosFavorites(s sonosSpeaker) ([]sonosItem, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*sonosSpeakerTimeout)
	defer cancel()
	out := []sonosItem{}
	for _, src := range []struct{ objectID, kind string }{{"FV:2", "favorite"}, {"SQ:", "playlist"}} {
		res, err := sonosCall(ctx, s.IP, sonosContentDirPath, sonosContentDirURN, "Browse", [][2]string{
			{"ObjectID", src.objectID}, {"BrowseFlag", "BrowseDirectChildren"}, {"Filter", "*"},
			{"StartingIndex", "0"}, {"RequestedCount", strconv.Itoa(sonosMaxBrowse)}, {"SortCriteria", ""},
		})
		if err != nil {
			return nil, err
		}
		out = append(out, parseSonosBrowse(res["Result"], src.kind, s.IP)...)
	}
	return out, nil
}

// parseSonosBrowse maps Browse DIDL-Lite to playable items with server-issued ids.
func parseSonosBrowse(result, kind, ip string) []sonosItem {
	d, ok := parseDIDL(result)
	if !ok {
		return nil
	}
	entries := append(append([]didlEntry{}, d.Items...), d.Containers...)
	out := []sonosItem{}
	for _, e := range entries {
		if len(out) >= sonosMaxBrowse {
			break
		}
		title := clipRunes(cleanText(e.Title), sonosTextRunes)
		uri := ""
		if len(e.Res) > 0 {
			uri = strings.TrimSpace(e.Res[0])
		}
		if title == "" || uri == "" || e.ID == "" {
			continue
		}
		art := ""
		if len(e.Art) > 0 {
			art = sonosArtPath(e.Art[0], ip)
		}
		sum := sha256.Sum256([]byte(kind + "\x00" + e.ID + "\x00" + uri))
		out = append(out, sonosItem{
			public:   SonosFavorite{ID: hex.EncodeToString(sum[:8]), Title: title, Kind: kind, HasArt: art != ""},
			objectID: e.ID,
			uri:      uri,
			meta:     e.ResMD,
			artPath:  art,
			sourceIP: ip,
		})
	}
	return out
}

type sonosControlBody struct {
	Speaker string          `json:"speaker"`
	Command string          `json:"command"`
	Value   json.RawMessage `json:"value"`
	ItemID  string          `json:"itemId"`
}

// parseSonosControl checks the command and its value; it returns the SOAP argument value or "".
func parseSonosControl(raw []byte) (sonosControlBody, string, string) {
	var b sonosControlBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return b, "", "invalid body"
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		return b, "", "invalid body"
	}
	val := strings.TrimSpace(string(b.Value))
	hasValue := val != "" && val != "null"
	switch b.Command {
	case "play", "pause", "next", "previous":
		if hasValue || b.ItemID != "" {
			return b, "", "this command takes no value"
		}
		return b, "", ""
	case "volume":
		n, err := strconv.Atoi(val)
		if err != nil || n < 0 || n > 100 || b.ItemID != "" {
			return b, "", "volume must be an integer from 0 to 100"
		}
		return b, strconv.Itoa(n), ""
	case "mute":
		if (val != "true" && val != "false") || b.ItemID != "" {
			return b, "", "mute must be true or false"
		}
		if val == "true" {
			return b, "1", ""
		}
		return b, "0", ""
	case "play-item":
		if hasValue || !sonosItemIDRe.MatchString(b.ItemID) {
			return b, "", "itemId is required"
		}
		return b, "", ""
	}
	return b, "", "unknown command"
}

func handleSonosControl(w http.ResponseWriter, r *http.Request, speakers []sonosSpeaker, configured bool) {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		auth.WriteJSONError(w, http.StatusForbidden, "cross-site requests are not allowed")
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		auth.WriteJSONError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, sonosMaxBodyBytes))
	if err != nil {
		auth.WriteJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	body, arg, msg := parseSonosControl(raw)
	if msg != "" {
		auth.WriteJSONError(w, http.StatusBadRequest, msg)
		return
	}
	if !configured {
		auth.WriteJSONError(w, http.StatusServiceUnavailable, "Sonos is not configured")
		return
	}
	s, ok := findSonosSpeaker(speakers, body.Speaker)
	if !ok {
		auth.WriteJSONError(w, http.StatusNotFound, "unknown speaker")
		return
	}
	if !sonosControlLimiter.allow(time.Now()) {
		w.Header().Set("Retry-After", "60")
		auth.WriteJSONError(w, http.StatusTooManyRequests, "Too many commands, try again in a minute")
		return
	}
	if body.Command == "play-item" {
		item, ok := lookupSonosItem(speakers, body.ItemID)
		if !ok {
			auth.WriteJSONError(w, http.StatusNotFound, "unknown item")
			return
		}
		err = playSonosItem(s, item)
	} else {
		err = runSonosCommand(s, body.Command, arg)
	}
	invalidateSonosState()
	if err != nil {
		var f *sonosFault
		if errors.As(err, &f) {
			msg := "The speaker refused the command"
			if body.Command == "play-item" {
				msg = "This " + sonosKindNoun(body.ItemID, speakers) + " can't be started from here"
			}
			log.Printf("[sonos] %s %s: fault %s", s.Name, body.Command, f.code)
			auth.WriteJSONError(w, http.StatusConflict, msg)
			return
		}
		log.Printf("[sonos] %s %s: speaker did not respond", s.Name, body.Command)
		auth.WriteJSONError(w, http.StatusBadGateway, "Speaker did not respond")
		return
	}
	writeSonosJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func sonosKindNoun(id string, speakers []sonosSpeaker) string {
	if it, ok := lookupSonosItem(speakers, id); ok && it.public.Kind == "playlist" {
		return "playlist"
	}
	return "favorite"
}

func runSonosCommand(s sonosSpeaker, command, arg string) error {
	ctx, cancel := context.WithTimeout(context.Background(), sonosSpeakerTimeout)
	defer cancel()
	inst := [2]string{"InstanceID", "0"}
	var err error
	switch command {
	case "play":
		_, err = sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "Play", [][2]string{inst, {"Speed", "1"}})
	case "pause":
		_, err = sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "Pause", [][2]string{inst})
	case "next":
		_, err = sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "Next", [][2]string{inst})
	case "previous":
		_, err = sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "Previous", [][2]string{inst})
	case "volume":
		_, err = sonosCall(ctx, s.IP, sonosRenderingPath, sonosRenderingURN, "SetVolume", [][2]string{inst, {"Channel", "Master"}, {"DesiredVolume", arg}})
	case "mute":
		_, err = sonosCall(ctx, s.IP, sonosRenderingPath, sonosRenderingURN, "SetMute", [][2]string{inst, {"Channel", "Master"}, {"DesiredMute", arg}})
	default:
		err = errors.New("unknown command")
	}
	return err
}

// sonosNeedsQueue reports whether an item must go through the queue rather than SetAVTransportURI.
func sonosNeedsQueue(item sonosItem) bool {
	if item.public.Kind == "playlist" || strings.HasPrefix(item.uri, "x-rincon-cpcontainer:") || strings.HasPrefix(item.uri, "file:///jffs/settings/savedqueues.rsq") {
		return true
	}
	if e, ok := parseDIDLFirst(item.meta); ok && strings.HasPrefix(e.Class, "object.container") {
		return true
	}
	return false
}

// playSonosItem starts a listed favorite or playlist: radio and tracks directly, containers via the queue.
func playSonosItem(s sonosSpeaker, item sonosItem) error {
	ctx, cancel := context.WithTimeout(context.Background(), sonosPlayTimeout)
	defer cancel()
	inst := [2]string{"InstanceID", "0"}
	if !sonosNeedsQueue(item) {
		if _, err := sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "SetAVTransportURI", [][2]string{inst, {"CurrentURI", item.uri}, {"CurrentURIMetaData", item.meta}}); err != nil {
			return err
		}
	} else {
		udn, err := sonosDeviceUDN(ctx, s.IP)
		if err != nil {
			return err
		}
		meta := item.meta
		if item.public.Kind == "playlist" || meta == "" {
			meta = sonosContainerDIDL(item)
		}
		if _, err := sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "RemoveAllTracksFromQueue", [][2]string{inst}); err != nil {
			return err
		}
		if _, err := sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "AddURIToQueue", [][2]string{
			inst, {"EnqueuedURI", item.uri}, {"EnqueuedURIMetaData", meta}, {"DesiredFirstTrackNumberEnqueued", "0"}, {"EnqueueAsNext", "0"},
		}); err != nil {
			return err
		}
		if _, err := sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "SetAVTransportURI", [][2]string{inst, {"CurrentURI", "x-rincon-queue:" + udn + "#0"}, {"CurrentURIMetaData", ""}}); err != nil {
			return err
		}
	}
	_, err := sonosCall(ctx, s.IP, sonosAVTransportPath, sonosAVTransportURN, "Play", [][2]string{inst, {"Speed", "1"}})
	return err
}

// sonosContainerDIDL builds the minimal DIDL-Lite Sonos expects when queueing a saved playlist.
func sonosContainerDIDL(item sonosItem) string {
	var id, title bytes.Buffer
	_ = xml.EscapeText(&id, []byte(item.objectID))
	_ = xml.EscapeText(&title, []byte(item.public.Title))
	return `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">` +
		`<item id="` + id.String() + `" parentID="SQ:" restricted="true"><dc:title>` + title.String() + `</dc:title>` +
		`<upnp:class>` + sonosPlaylistContainer + `</upnp:class>` +
		`<desc id="cdudn" nameSpace="urn:schemas-rinconnetworks-com:metadata-1-0/">RINCON_AssociatedZPUDN</desc></item></DIDL-Lite>`
}

// sonosDeviceUDN reads RINCON_<id> from the speaker's device description (cached per address).
func sonosDeviceUDN(ctx context.Context, ip string) (string, error) {
	sonosUDNMu.Lock()
	udn, ok := sonosUDNCache[ip]
	sonosUDNMu.Unlock()
	if ok {
		return udn, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(ip, strconv.Itoa(sonosPort))+sonosDescriptionPath, nil)
	if err != nil {
		return "", err
	}
	resp, err := sonosHTTPClient.Do(req)
	if err != nil {
		return "", errors.New("speaker unreachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("device description unavailable")
	}
	var desc struct {
		UDN string `xml:"device>UDN"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&desc); err != nil {
		return "", errors.New("invalid device description")
	}
	m := sonosUDNRe.FindStringSubmatch(strings.TrimSpace(desc.UDN))
	if m == nil {
		return "", errors.New("invalid device description")
	}
	sonosUDNMu.Lock()
	sonosUDNCache[ip] = m[1]
	sonosUDNMu.Unlock()
	return m[1], nil
}

// sonosCall sends one SOAP action and returns the response arguments by element name.
func sonosCall(ctx context.Context, ip, path, urn, action string, args [][2]string) (map[string]string, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:`)
	b.WriteString(action + ` xmlns:u="` + urn + `">`)
	for _, a := range args {
		b.WriteString("<" + a[0] + ">")
		_ = xml.EscapeText(&b, []byte(a[1]))
		b.WriteString("</" + a[0] + ">")
	}
	b.WriteString(`</u:` + action + `></s:Body></s:Envelope>`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+net.JoinHostPort(ip, strconv.Itoa(sonosPort))+path, strings.NewReader(b.String()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", `"`+urn+"#"+action+`"`)
	resp, err := sonosHTTPClient.Do(req)
	if err != nil {
		return nil, errors.New("speaker unreachable")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, sonosMaxSOAPBytes+1))
	if err != nil || len(raw) > sonosMaxSOAPBytes {
		return nil, errors.New("speaker response too large")
	}
	fields, fault := parseSOAPBody(raw)
	if resp.StatusCode != http.StatusOK {
		if fault != "" {
			return nil, &sonosFault{code: fault}
		}
		return nil, errors.New("speaker error")
	}
	if fields == nil {
		return nil, errors.New("invalid speaker response")
	}
	return fields, nil
}

// parseSOAPBody returns the response arguments, or the UPnP error code of a fault.
func parseSOAPBody(raw []byte) (map[string]string, string) {
	var env struct {
		Body struct {
			Inner []byte `xml:",innerxml"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, ""
	}
	var resp struct {
		XMLName xml.Name
		Fields  []struct {
			XMLName xml.Name
			Value   string `xml:",chardata"`
		} `xml:",any"`
		Code string `xml:"detail>UPnPError>errorCode"`
	}
	if err := xml.Unmarshal(env.Body.Inner, &resp); err != nil {
		return nil, ""
	}
	if resp.XMLName.Local == "Fault" {
		code := strings.TrimSpace(resp.Code)
		if code == "" {
			code = "unknown"
		}
		return nil, code
	}
	out := map[string]string{}
	for _, f := range resp.Fields {
		out[f.XMLName.Local] = f.Value
	}
	return out, ""
}
