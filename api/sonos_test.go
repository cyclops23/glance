package handler

import (
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const sonosTestConfig = `{
	"cities": [{"id":"sf","name":"San Francisco","region":"CA","lat":37.77,"lon":-122.42,"timezone":"America/Los_Angeles"}],
	"slides": {"sonos": true}
}`

type fakeSonosCall struct {
	Path   string
	Action string
	Body   string
}

type fakeSonos struct {
	srv       *httptest.Server
	mu        sync.Mutex
	calls     []fakeSonosCall
	transport string
	volume    int
	mute      string
	trackURI  string
	trackMeta string
	faults    map[string]string
	artType   string
	artStatus int
	artBody   string
	favorites string
	playlists string
	redirect  bool
}

func (f *fakeSonos) set(fn func(f *fakeSonos)) {
	f.mu.Lock()
	fn(f)
	f.mu.Unlock()
}

func (f *fakeSonos) actions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, c := range f.calls {
		out = append(out, c.Action)
	}
	return out
}

func (f *fakeSonos) callFor(action string) fakeSonosCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].Action == action {
			return f.calls[i]
		}
	}
	return fakeSonosCall{}
}

func (f *fakeSonos) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

func sonosDIDL(inner string) string {
	return `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">` + inner + `</DIDL-Lite>`
}

var sonosTestTrack = sonosDIDL(`<item id="-1" parentID="-1" restricted="true"><res protocolInfo="sonos.com-http:*:audio/mp4:*">x-sonos-http:song.mp4</res>` +
	`<upnp:albumArtURI>/getaa?s=1&amp;u=x-sonos-http%3asong.mp4</upnp:albumArtURI><upnp:class>object.item.audioItem.musicTrack</upnp:class>` +
	`<dc:title>Clair de Lune</dc:title><dc:creator>Debussy</dc:creator><upnp:album>Suite bergamasque</upnp:album></item>`)

var sonosTestFavorites = sonosDIDL(
	`<item id="FV:2/1" parentID="FV:2" restricted="false"><dc:title>Morning Radio</dc:title><upnp:class>object.itemobject.item.sonos-favorite</upnp:class>` +
		`<upnp:albumArtURI>/getaa?s=1&amp;u=radio</upnp:albumArtURI><r:type>instantPlay</r:type>` +
		`<res protocolInfo="x-sonosapi-stream:*:*:*">x-sonosapi-stream:s1234?sid=254&amp;flags=8224</res>` +
		`<r:resMD>` + html.EscapeString(sonosDIDL(`<item id="F00092020s1234" parentID="L" restricted="true"><dc:title>Morning Radio</dc:title><upnp:class>object.item.audioItem.audioBroadcast</upnp:class></item>`)) + `</r:resMD></item>` +
		`<item id="FV:2/2" parentID="FV:2" restricted="false"><dc:title>Chill Album</dc:title><upnp:class>object.itemobject.item.sonos-favorite</upnp:class>` +
		`<upnp:albumArtURI>https://i.scdn.co/image/abc</upnp:albumArtURI>` +
		`<res protocolInfo="x-rincon-cpcontainer:*:*:*">x-rincon-cpcontainer:1004206calbum%3a123</res>` +
		`<r:resMD>` + html.EscapeString(sonosDIDL(`<item id="1004206calbum%3a123" parentID="x" restricted="true"><dc:title>Chill Album</dc:title><upnp:class>object.container.album.musicAlbum</upnp:class></item>`)) + `</r:resMD></item>` +
		`<item id="FV:2/3" parentID="FV:2" restricted="false"><dc:title>No resource</dc:title></item>`)

var sonosTestPlaylists = sonosDIDL(
	`<container id="SQ:3" parentID="SQ:" restricted="true"><dc:title>Dinner &amp; Jazz</dc:title><upnp:class>object.container.playlistContainer</upnp:class>` +
		`<res protocolInfo="file:*:audio/mpegurl:*">file:///jffs/settings/savedqueues.rsq#3</res>` +
		`<upnp:albumArtURI>/getaa?s=1&amp;u=pl3</upnp:albumArtURI></container>`)

func newFakeSonos(t *testing.T) *fakeSonos {
	t.Helper()
	f := &fakeSonos{transport: "PLAYING", volume: 23, mute: "0", trackURI: "x-sonos-http:song.mp4", trackMeta: sonosTestTrack,
		faults: map[string]string{}, artType: "image/jpeg", artStatus: http.StatusOK, artBody: "JPEGDATA",
		favorites: sonosTestFavorites, playlists: sonosTestPlaylists}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		action := r.Header.Get("SOAPACTION")
		if i := strings.LastIndexByte(action, '#'); i >= 0 {
			action = strings.Trim(action[i+1:], `"`)
		}
		if action == "" {
			action = "GET " + r.URL.Path
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, fakeSonosCall{Path: r.URL.RequestURI(), Action: action, Body: string(body)})
		if f.redirect {
			http.Redirect(w, r, "http://example.com/", http.StatusFound)
			return
		}
		if r.Method == http.MethodGet {
			switch {
			case r.URL.Path == "/xml/device_description.xml":
				_, _ = w.Write([]byte(`<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><UDN>uuid:RINCON_000E58A1B2C301400</UDN></device></root>`))
			case r.URL.Path == "/getaa":
				w.Header().Set("Content-Type", f.artType)
				w.WriteHeader(f.artStatus)
				_, _ = w.Write([]byte(f.artBody))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		if code, ok := f.faults[action]; ok {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>` + code + `</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>`))
			return
		}
		out := ""
		switch action {
		case "GetTransportInfo":
			out = "<CurrentTransportState>" + f.transport + "</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>"
		case "GetPositionInfo":
			out = "<Track>1</Track><TrackMetaData>" + html.EscapeString(f.trackMeta) + "</TrackMetaData><TrackURI>" + html.EscapeString(f.trackURI) + "</TrackURI>"
		case "GetVolume":
			out = "<CurrentVolume>" + strconv.Itoa(f.volume) + "</CurrentVolume>"
		case "GetMute":
			out = "<CurrentMute>" + f.mute + "</CurrentMute>"
		case "Browse":
			result := f.favorites
			if strings.Contains(string(body), "<ObjectID>SQ:</ObjectID>") {
				result = f.playlists
			}
			out = "<Result>" + html.EscapeString(result) + "</Result><NumberReturned>1</NumberReturned><TotalMatches>1</TotalMatches>"
		}
		_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` + action + `Response xmlns:u="urn:x">` + out + `</u:` + action + `Response></s:Body></s:Envelope>`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// setupSonosEnv points sonosPort at the fake and configures Kitchen on it plus an unreachable Office on ::1.
func setupSonosEnv(t *testing.T, f *fakeSonos, speakers string) {
	t.Helper()
	t.Setenv("GLANCE_PASSCODE", "")
	t.Setenv("VERCEL", "")
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(f.srv.URL, "http://"))
	p, _ := strconv.Atoi(port)
	old := sonosPort
	sonosPort = p
	t.Cleanup(func() { sonosPort = old })
	if speakers == "" {
		speakers = "Kitchen=127.0.0.1"
	}
	t.Setenv("SONOS_SPEAKERS", speakers)
	cfgPath := filepath.Join(t.TempDir(), "dashboard.config.json")
	if err := os.WriteFile(cfgPath, []byte(sonosTestConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLANCE_DEV_CONFIG_PATH", cfgPath)
	resetSonosState()
	t.Cleanup(resetSonosState)
}

func doSonos(t *testing.T, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rd)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	SonosHandler(rec, req)
	return rec
}

func sonosState(t *testing.T) SonosStateResponse {
	t.Helper()
	rec := doSonos(t, http.MethodGet, "/api/sonos?action=state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("state: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out SonosStateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	return out
}

func TestParseSonosSpeakers(t *testing.T) {
	got, err := parseSonosSpeakers(" Kitchen = 192.168.1.20 , Living Room=10.0.0.5,Den=172.16.4.4,Loop=127.0.0.1,V6=fd00::12,")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 5 || got[0] != (sonosSpeaker{Name: "Kitchen", IP: "192.168.1.20"}) || got[1].Name != "Living Room" || got[4].IP != "fd00::12" {
		t.Fatalf("unexpected speakers %+v", got)
	}
	many := []string{}
	for i := 0; i < sonosMaxSpeakers+1; i++ {
		many = append(many, "S"+strconv.Itoa(i)+"=192.168.1."+strconv.Itoa(i+1))
	}
	bad := []string{
		"", " , ", "Kitchen", "Kitchen=8.8.8.8", "Kitchen=sonos.local", "Kitchen=192.168.1.20:1400", "Kitchen=2001:4860::8888",
		"Kitchen=0.0.0.0", "Kitchen=169.254.1.1", "=192.168.1.20", strings.Repeat("a", 41) + "=192.168.1.20",
		"Kitchen=192.168.1.20,kitchen=192.168.1.21", "Kitchen=192.168.1.20,Den=192.168.1.20", "Kit\x01chen=192.168.1.20",
		"Kitchen=http://192.168.1.20", strings.Join(many, ","),
	}
	for _, b := range bad {
		if _, err := parseSonosSpeakers(b); err == nil {
			t.Errorf("expected %q to be rejected", b)
		}
	}
	if _, err := parseSonosSpeakers(strings.Join(many[:sonosMaxSpeakers], ",")); err != nil {
		t.Errorf("expected %d speakers to be accepted: %v", sonosMaxSpeakers, err)
	}
}

func TestSonosStateReportsTrackAndUnreachableSpeaker(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "Kitchen=127.0.0.1,Office=::1")
	logs := captureLog(t)
	st := sonosState(t)
	if !st.Configured || len(st.Speakers) != 2 {
		t.Fatalf("unexpected state %+v", st)
	}
	k := st.Speakers[0]
	want := SonosSpeakerState{Name: "Kitchen", Reachable: true, TransportState: "playing", Volume: 23, Title: "Clair de Lune", Artist: "Debussy", Album: "Suite bergamasque", HasArt: true}
	if k != want {
		t.Fatalf("got %+v, want %+v", k, want)
	}
	o := st.Speakers[1]
	if o.Name != "Office" || o.Reachable || o.HasArt || o.Title != "" {
		t.Fatalf("unreachable speaker must be marked, got %+v", o)
	}
	rec := doSonos(t, http.MethodGet, "/api/sonos", "")
	for _, text := range []string{rec.Body.String(), logs.String()} {
		if strings.Contains(text, "127.0.0.1") || strings.Contains(text, "::1") {
			t.Fatalf("IPs must not leak: %s", text)
		}
	}
	allowed := map[string]bool{"name": true, "reachable": true, "transportState": true, "volume": true, "muted": true, "title": true, "artist": true, "album": true, "hasArt": true}
	var raw struct {
		Speakers []map[string]interface{} `json:"speakers"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	for _, s := range raw.Speakers {
		for k := range s {
			if !allowed[k] {
				t.Fatalf("field %q must not reach the browser", k)
			}
		}
	}
}

func TestSonosStateIsCachedAndInvalidatedByControl(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	sonosState(t)
	n := len(f.actions())
	sonosState(t)
	if len(f.actions()) != n {
		t.Fatalf("second state call within the TTL must be cached, calls %d -> %d", n, len(f.actions()))
	}
	f.set(func(f *fakeSonos) { f.transport = "PAUSED_PLAYBACK" })
	if rec := doSonos(t, http.MethodPost, "/api/sonos?action=control", `{"speaker":"Kitchen","command":"pause"}`); rec.Code != http.StatusOK {
		t.Fatalf("pause: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if st := sonosState(t); st.Speakers[0].TransportState != "paused" {
		t.Fatalf("control must invalidate the cache, got %+v", st.Speakers[0])
	}
}

func TestSonosStateMissingMetadataAndLineIn(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	cases := []struct {
		uri, meta, transport, wantTitle, wantState string
	}{
		{"", "", "STOPPED", "", "stopped"},
		{"", "NOT_IMPLEMENTED", "NO_MEDIA_PRESENT", "", "stopped"},
		{"x-rincon-stream:RINCON_000E58A1B2C301400", "", "PLAYING", "Line-in", "playing"},
		{"x-sonos-htastream:RINCON_000E58A1B2C301400:spdif", "<not xml", "TRANSITIONING", "TV", "transitioning"},
		{"x-sonosapi-stream:s1?sid=254", sonosDIDL(`<item id="-1"><dc:title>x-sonosapi-stream:s1?sid=254</dc:title><r:streamContent>Miles Davis - So What</r:streamContent></item>`), "PLAYING", "So What", "playing"},
	}
	for _, c := range cases {
		resetSonosState()
		f.set(func(f *fakeSonos) { f.trackURI, f.trackMeta, f.transport = c.uri, c.meta, c.transport })
		s := sonosState(t).Speakers[0]
		if !s.Reachable || s.Title != c.wantTitle || s.TransportState != c.wantState || (c.meta == "" && (s.HasArt || s.Artist != "" || s.Album != "")) {
			t.Errorf("uri %q: got %+v", c.uri, s)
		}
	}
	if s := sonosState(t).Speakers[0]; s.Artist != "Miles Davis" {
		t.Errorf("stream content should split artist, got %+v", s)
	}
}

func TestSonosControlCommands(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	cases := []struct {
		body, action, wantArg string
	}{
		{`{"speaker":"Kitchen","command":"play"}`, "Play", "<Speed>1</Speed>"},
		{`{"speaker":"Kitchen","command":"pause","value":null}`, "Pause", "<InstanceID>0</InstanceID>"},
		{`{"speaker":"Kitchen","command":"next"}`, "Next", "<InstanceID>0</InstanceID>"},
		{`{"speaker":"Kitchen","command":"previous"}`, "Previous", "<InstanceID>0</InstanceID>"},
		{`{"speaker":"Kitchen","command":"volume","value":42}`, "SetVolume", "<Channel>Master</Channel><DesiredVolume>42</DesiredVolume>"},
		{`{"speaker":"Kitchen","command":"volume","value":0}`, "SetVolume", "<DesiredVolume>0</DesiredVolume>"},
		{`{"speaker":"Kitchen","command":"mute","value":true}`, "SetMute", "<DesiredMute>1</DesiredMute>"},
		{`{"speaker":"Kitchen","command":"mute","value":false}`, "SetMute", "<DesiredMute>0</DesiredMute>"},
	}
	for _, c := range cases {
		rec := doSonos(t, http.MethodPost, "/api/sonos?action=control", c.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", c.body, rec.Code, rec.Body.String())
		}
		call := f.callFor(c.action)
		if !strings.Contains(call.Body, c.wantArg) || !strings.Contains(call.Body, "<InstanceID>0</InstanceID>") {
			t.Fatalf("%s: unexpected SOAP body %q", c.body, call.Body)
		}
		wantPath := "/MediaRenderer/AVTransport/Control"
		if strings.HasPrefix(c.action, "Set") {
			wantPath = "/MediaRenderer/RenderingControl/Control"
		}
		if call.Path != wantPath {
			t.Fatalf("%s: wrong control path %q", c.body, call.Path)
		}
	}
}

func TestSonosControlValidation(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	cases := []struct {
		body string
		want int
	}{
		{`{"speaker":"Kitchen","command":"volume","value":101}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"volume","value":-1}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"volume","value":50.5}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"volume","value":"50"}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"volume"}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"mute","value":1}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"play","value":1}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"reboot"}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"play","ip":"10.0.0.1"}`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"play"} {}`, http.StatusBadRequest},
		{`not json`, http.StatusBadRequest},
		{`{"speaker":"Kitchen","command":"play-item","itemId":"../../x"}`, http.StatusBadRequest},
		{`{"speaker":"Garage","command":"play"}`, http.StatusNotFound},
		{`{"speaker":"kitchen","command":"play"}`, http.StatusNotFound},
		{`{"speaker":"Kitchen","command":"play","pad":"` + strings.Repeat("x", 5000) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		rec := doSonos(t, http.MethodPost, "/api/sonos?action=control", c.body)
		if rec.Code != c.want {
			t.Errorf("%.60s: expected %d, got %d: %s", c.body, c.want, rec.Code, rec.Body.String())
		}
	}
	if n := len(f.actions()); n != 0 {
		t.Fatalf("invalid commands must not reach the speaker, got %v", f.actions())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/sonos?action=control", strings.NewReader(`{"speaker":"Kitchen","command":"play"}`))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	SonosHandler(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/sonos?action=control", strings.NewReader(`{"speaker":"Kitchen","command":"play"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	SonosHandler(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site, got %d", rec.Code)
	}
}

func TestSonosControlErrorsAreShort(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "Kitchen=127.0.0.1,Office=::1")
	f.set(func(f *fakeSonos) { f.faults["Next"] = "711" })
	rec := doSonos(t, http.MethodPost, "/api/sonos", `{"speaker":"Kitchen","command":"next"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "refused") {
		t.Fatalf("expected 409 refusal, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doSonos(t, http.MethodPost, "/api/sonos", `{"speaker":"Office","command":"play"}`)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "::1") {
		t.Fatalf("expected short 502, got %d: %s", rec.Code, rec.Body.String())
	}
	f.set(func(f *fakeSonos) { f.redirect = true })
	rec = doSonos(t, http.MethodPost, "/api/sonos", `{"speaker":"Kitchen","command":"play"}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("redirects must not be followed, got %d", rec.Code)
	}
}

func TestSonosControlRateLimit(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	for i := 0; i < sonosControlPerMinute; i++ {
		if rec := doSonos(t, http.MethodPost, "/api/sonos", `{"speaker":"Kitchen","command":"play"}`); rec.Code != http.StatusOK {
			t.Fatalf("command %d: expected 200, got %d", i+1, rec.Code)
		}
	}
	rec := doSonos(t, http.MethodPost, "/api/sonos", `{"speaker":"Kitchen","command":"play"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d", rec.Code)
	}
}

func TestSonosRequireAuth(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	t.Setenv("GLANCE_PASSCODE", "2468")
	t.Setenv("GLANCE_SESSION_SECRET", "test-session-secret-0123456789abcdef")
	for _, c := range []struct{ method, target, body string }{
		{http.MethodGet, "/api/sonos", ""},
		{http.MethodGet, "/api/sonos?action=art&speaker=Kitchen", ""},
		{http.MethodGet, "/api/sonos?action=favorites", ""},
		{http.MethodPost, "/api/sonos?action=control", `{"speaker":"Kitchen","command":"play"}`},
		{http.MethodDelete, "/api/sonos", ""},
	} {
		if rec := doSonos(t, c.method, c.target, c.body); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: expected 401, got %d", c.method, c.target, rec.Code)
		}
	}
	if len(f.actions()) != 0 {
		t.Fatalf("unauthenticated calls must not reach a speaker")
	}
}

func TestSonosRoutingAndUnconfigured(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	for _, c := range []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/api/sonos/state", http.StatusOK},
		{http.MethodGet, "/api/sonos?action=unknown", http.StatusNotFound},
		{http.MethodGet, "/api/sonos?action=control", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/sonos?action=state", http.StatusMethodNotAllowed},
		{http.MethodPut, "/api/sonos", http.StatusMethodNotAllowed},
	} {
		if rec := doSonos(t, c.method, c.target, ""); rec.Code != c.want {
			t.Errorf("%s %s: expected %d, got %d", c.method, c.target, c.want, rec.Code)
		}
	}

	f.reset()
	t.Setenv("SONOS_SPEAKERS", "Kitchen=8.8.8.8")
	st := sonosState(t)
	if st.Configured || st.Error == "" || strings.Contains(st.Error, "8.8.8.8") || len(f.actions()) != 0 {
		t.Fatalf("public IPs must leave the slide unconfigured, got %+v", st)
	}
	t.Setenv("SONOS_SPEAKERS", "")
	if st := sonosState(t); st.Configured || st.Error != "" {
		t.Fatalf("no speakers means not configured, got %+v", st)
	}
	t.Setenv("SONOS_SPEAKERS", "Kitchen=127.0.0.1")
	cfgPath := filepath.Join(t.TempDir(), "off.json")
	_ = os.WriteFile(cfgPath, []byte(`{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}]}`), 0o600)
	t.Setenv("GLANCE_DEV_CONFIG_PATH", cfgPath)
	if st := sonosState(t); st.Configured {
		t.Fatalf("slide off must report unconfigured")
	}
	if rec := doSonos(t, http.MethodPost, "/api/sonos", `{"speaker":"Kitchen","command":"play"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unconfigured, got %d", rec.Code)
	}
	if len(f.actions()) != 0 {
		t.Fatalf("unconfigured slide must not contact speakers")
	}
}

func TestSonosArtPathValidation(t *testing.T) {
	sonosPort = 1400
	ip := "192.168.1.20"
	good := map[string]string{
		"/getaa?s=1&u=x-sonos-spotify%3aspotify%253atrack": "/getaa?s=1&u=x-sonos-spotify%3aspotify%253atrack",
		"http://192.168.1.20:1400/getaa?s=1&u=abc":         "/getaa?s=1&u=abc",
		"/img/album.png": "/img/album.png",
		"/i/abc.jpg":     "/i/abc.jpg",
	}
	for in, want := range good {
		if got := sonosArtPath(in, ip); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	bad := []string{
		"", "https://i.scdn.co/image/abc", "http://192.168.1.21:1400/getaa?s=1", "http://192.168.1.20:80/getaa", "//evil.com/getaa",
		"/getaa/../xml/device_description.xml", "/img/%2e%2e/x", "/xml/device_description.xml", "/status", "/getaa#x",
		"http://user@192.168.1.20:1400/getaa", "/getaa?s=1 2", "/img\\x", "javascript:alert(1)", "/" + strings.Repeat("a", 3000),
	}
	for _, b := range bad {
		if got := sonosArtPath(b, ip); got != "" {
			t.Errorf("%q must be rejected, got %q", b, got)
		}
	}
}

func TestSonosArtProxy(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "Kitchen=127.0.0.1,Office=::1")
	rec := doSonos(t, http.MethodGet, "/api/sonos?action=art&speaker=Kitchen", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "JPEGDATA" || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.Contains(rec.Header().Get("Cache-Control"), "max-age=60") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected art response %d %v %q", rec.Code, rec.Header(), rec.Body.String())
	}
	if got := f.callFor("GET /getaa").Path; got != "/getaa?s=1&u=x-sonos-http%3asong.mp4" {
		t.Fatalf("art must use the path the speaker reported, got %q", got)
	}
	for _, target := range []string{"/api/sonos?action=art&speaker=Garage", "/api/sonos?action=art&speaker=Office", "/api/sonos?action=art", "/api/sonos?action=art&item=zz"} {
		if rec := doSonos(t, http.MethodGet, target, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s: expected 404, got %d", target, rec.Code)
		}
	}
	for _, mod := range []func(f *fakeSonos){
		func(f *fakeSonos) { f.artType = "image/svg+xml" },
		func(f *fakeSonos) { f.artType = "text/html" },
		func(f *fakeSonos) { f.artStatus = http.StatusNotFound },
		func(f *fakeSonos) { f.artBody = strings.Repeat("x", sonosArtMaxBytes+1) },
	} {
		f.set(func(f *fakeSonos) {
			f.artType, f.artStatus, f.artBody = "image/jpeg", http.StatusOK, "JPEGDATA"
			mod(f)
		})
		if rec := doSonos(t, http.MethodGet, "/api/sonos?action=art&speaker=Kitchen", ""); rec.Code != http.StatusBadGateway {
			t.Errorf("expected 502, got %d (%s)", rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	resetSonosState()
	f.set(func(f *fakeSonos) {
		f.artType, f.artStatus, f.artBody = "image/jpeg", http.StatusOK, "JPEGDATA"
		f.trackMeta = sonosDIDL(`<item id="-1"><dc:title>T</dc:title><upnp:albumArtURI>http://evil.example/x.jpg</upnp:albumArtURI></item>`)
	})
	if st := sonosState(t); st.Speakers[0].HasArt {
		t.Fatalf("foreign art URLs must not be proxied")
	}
	if rec := doSonos(t, http.MethodGet, "/api/sonos?action=art&speaker=Kitchen", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without art, got %d", rec.Code)
	}
}

func sonosFavoritesList(t *testing.T) []SonosFavorite {
	t.Helper()
	rec := doSonos(t, http.MethodGet, "/api/sonos?action=favorites", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("favorites: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out SonosFavoritesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Configured {
		t.Fatalf("expected configured favorites")
	}
	return out.Items
}

func findFavorite(t *testing.T, items []SonosFavorite, title string) SonosFavorite {
	t.Helper()
	for _, it := range items {
		if it.Title == title {
			return it
		}
	}
	t.Fatalf("no item %q in %+v", title, items)
	return SonosFavorite{}
}

func TestSonosFavoritesParsingAndCache(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "Office=::1,Kitchen=127.0.0.1")
	items := sonosFavoritesList(t)
	if len(items) != 3 {
		t.Fatalf("expected 2 favorites and 1 playlist (item without res dropped), got %+v", items)
	}
	radio := findFavorite(t, items, "Morning Radio")
	album := findFavorite(t, items, "Chill Album")
	pl := findFavorite(t, items, "Dinner & Jazz")
	if radio.Kind != "favorite" || !radio.HasArt || album.Kind != "favorite" || album.HasArt || pl.Kind != "playlist" || !pl.HasArt {
		t.Fatalf("unexpected kinds or art: %+v", items)
	}
	if !sonosItemIDRe.MatchString(radio.ID) || radio.ID == album.ID {
		t.Fatalf("ids must be opaque server-issued hashes, got %q %q", radio.ID, album.ID)
	}
	rec := doSonos(t, http.MethodGet, "/api/sonos?action=favorites", "")
	for _, leak := range []string{"x-sonosapi", "x-rincon", "savedqueues", "getaa", "127.0.0.1", "resMD", "DIDL"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("favorites response leaks %q: %s", leak, rec.Body.String())
		}
	}
	n := len(f.actions())
	sonosFavoritesList(t)
	if len(f.actions()) != n {
		t.Fatalf("favorites must be cached")
	}
	art := doSonos(t, http.MethodGet, "/api/sonos?action=art&item="+pl.ID, "")
	if art.Code != http.StatusOK || f.callFor("GET /getaa").Path != "/getaa?s=1&u=pl3" {
		t.Fatalf("playlist art must proxy the reported path, got %d %q", art.Code, f.callFor("GET /getaa").Path)
	}
	if rec := doSonos(t, http.MethodGet, "/api/sonos?action=art&item="+album.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("external art must not be proxied, got %d", rec.Code)
	}
}

func TestSonosPlayItem(t *testing.T) {
	f := newFakeSonos(t)
	setupSonosEnv(t, f, "")
	items := sonosFavoritesList(t)
	play := func(title string) *httptest.ResponseRecorder {
		f.reset()
		id := findFavorite(t, items, title).ID
		return doSonos(t, http.MethodPost, "/api/sonos?action=control", `{"speaker":"Kitchen","command":"play-item","itemId":"`+id+`"}`)
	}

	if rec := play("Morning Radio"); rec.Code != http.StatusOK {
		t.Fatalf("radio: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := strings.Join(f.actions(), ","); got != "SetAVTransportURI,Play" {
		t.Fatalf("radio favorites play directly, got %s", got)
	}
	set := f.callFor("SetAVTransportURI").Body
	if !strings.Contains(set, "<CurrentURI>x-sonosapi-stream:s1234?sid=254&amp;flags=8224</CurrentURI>") || !strings.Contains(set, "&lt;DIDL-Lite") || !strings.Contains(set, "audioBroadcast") {
		t.Fatalf("SetAVTransportURI must carry the res URI and resMD, got %s", set)
	}

	if rec := play("Chill Album"); rec.Code != http.StatusOK {
		t.Fatalf("album: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := strings.Join(f.actions(), ","); got != "GET /xml/device_description.xml,RemoveAllTracksFromQueue,AddURIToQueue,SetAVTransportURI,Play" {
		t.Fatalf("container favorites go through the queue, got %s", got)
	}
	if !strings.Contains(f.callFor("AddURIToQueue").Body, "<EnqueuedURI>x-rincon-cpcontainer:1004206calbum%3a123</EnqueuedURI>") {
		t.Fatalf("unexpected AddURIToQueue %s", f.callFor("AddURIToQueue").Body)
	}

	if rec := play("Dinner & Jazz"); rec.Code != http.StatusOK {
		t.Fatalf("playlist: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := strings.Join(f.actions(), ","); got != "RemoveAllTracksFromQueue,AddURIToQueue,SetAVTransportURI,Play" {
		t.Fatalf("playlists go through the queue (UDN cached), got %s", got)
	}
	add := f.callFor("AddURIToQueue").Body
	if !strings.Contains(add, "<EnqueuedURI>file:///jffs/settings/savedqueues.rsq#3</EnqueuedURI>") || !strings.Contains(add, "SQ:3") || !strings.Contains(add, "playlistContainer") {
		t.Fatalf("unexpected playlist AddURIToQueue %s", add)
	}
	if !strings.Contains(f.callFor("SetAVTransportURI").Body, "<CurrentURI>x-rincon-queue:RINCON_000E58A1B2C301400#0</CurrentURI>") {
		t.Fatalf("queue URI must use the speaker UDN, got %s", f.callFor("SetAVTransportURI").Body)
	}

	f.reset()
	rec := doSonos(t, http.MethodPost, "/api/sonos?action=control", `{"speaker":"Kitchen","command":"play-item","itemId":"0123456789abcdef"}`)
	if rec.Code != http.StatusNotFound || len(f.actions()) != 0 {
		t.Fatalf("unknown item: expected 404 without SOAP calls, got %d %v", rec.Code, f.actions())
	}
	rec = doSonos(t, http.MethodPost, "/api/sonos?action=control", `{"speaker":"Kitchen","command":"play-item","itemId":"`+items[0].ID+`","uri":"x-file:evil"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("browser-supplied URIs must be rejected, got %d", rec.Code)
	}

	f.set(func(f *fakeSonos) { f.faults["SetAVTransportURI"] = "800" })
	rec = play("Morning Radio")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "can't be started from here") {
		t.Fatalf("expected friendly refusal, got %d: %s", rec.Code, rec.Body.String())
	}
}
