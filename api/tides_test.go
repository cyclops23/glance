package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const tidesTestConfig = `{
	"cities": [{"id":"sf","name":"San Francisco","region":"CA","lat":37.77,"lon":-122.42,"timezone":"America/Los_Angeles"}],
	"tides": {"locations": [
		{"id":"sf-tide","name":"San Francisco","region":"CA","lat":37.8063,"lon":-122.4659,"timezone":"America/Los_Angeles"}
	]}
}`

func setupTidesEnv(t *testing.T, key string) {
	t.Helper()
	setupTidesEnvWithConfig(t, key, tidesTestConfig)
}

func setupTidesEnvWithConfig(t *testing.T, key, configJSON string) {
	t.Helper()
	t.Setenv("GLANCE_PASSCODE", "")
	t.Setenv("VERCEL", "")
	t.Setenv("STORMGLASS_API_KEY", key)
	cfgPath := filepath.Join(t.TempDir(), "dashboard.config.json")
	if err := os.WriteFile(cfgPath, []byte(configJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLANCE_DEV_CONFIG_PATH", cfgPath)
	resetNewsCache()
	t.Cleanup(resetNewsCache)
	resetTidesBudget(t)
	resetTidesStore(t)
}

func resetTidesStore(t *testing.T) {
	t.Helper()
	origPath := tidesStorePath
	tidesStorePath = filepath.Join(t.TempDir(), "tides-cache.json")
	tidesStoreMu.Lock()
	tidesStore = nil
	tidesStoreLoaded = false
	tidesStoreMu.Unlock()
	t.Cleanup(func() { tidesStorePath = origPath })
}

func simulateRestart() {
	resetNewsCache()
	tidesStoreMu.Lock()
	tidesStore = nil
	tidesStoreLoaded = false
	tidesStoreMu.Unlock()
	tidesBudgetMu.Lock()
	tidesBudget = tidesBudgetState{}
	tidesBudgetLoaded = false
	tidesBudgetMu.Unlock()
}

func resetTidesBudget(t *testing.T) {
	t.Helper()
	origPath := tidesBudgetPath
	tidesBudgetPath = filepath.Join(t.TempDir(), "tides-budget.json")
	tidesBudgetMu.Lock()
	tidesBudget = tidesBudgetState{}
	tidesBudgetLoaded = false
	tidesBudgetMu.Unlock()
	t.Cleanup(func() { tidesBudgetPath = origPath })
}

func TestMapTideEvents(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 12, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 2)
	data := []rawTide{
		{Time: "2026-12-12T20:00:00+00:00", Height: 1.5, Type: "high"},
		{Time: "2026-12-12T08:41:28+00:00", Height: -0.2, Type: "low"},
		{Time: "2026-12-12T07:00:00+00:00", Height: 1.0, Type: "high"},
		{Time: "2026-12-12T10:00:00+00:00", Height: 1.0, Type: "weird"},
		{Time: "not-a-time", Height: 1.0, Type: "high"},
		{Time: "2026-12-14T09:00:00+00:00", Height: 1.0, Type: "low"},
	}

	got := mapTideEvents(data, loc, start, end)
	if len(got) != 2 {
		t.Fatalf("expected 2 events (pre-midnight, unknown type, bad time and out-of-window dropped), got %+v", got)
	}
	if got[0].Type != "low" || got[0].Date != "2026-12-12" || got[0].Clock != "00:41" {
		t.Fatalf("unexpected first event (want sorted, local time): %+v", got[0])
	}
	if got[1].Type != "high" || got[1].Clock != "12:00" || got[1].HeightM != 1.5 {
		t.Fatalf("unexpected second event: %+v", got[1])
	}
}

func TestTidesHandlerFetchesOncePerDay(t *testing.T) {
	setupTidesEnv(t, "test-key")

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/tide/extremes/point" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "test-key" {
			t.Errorf("missing Authorization header, got %q", r.Header.Get("Authorization"))
		}
		q := r.URL.Query()
		if q.Get("lat") != "37.8063" || q.Get("lng") != "-122.4659" {
			t.Errorf("unexpected coordinates: %v", q)
		}
		startSec, _ := strconv.ParseInt(q.Get("start"), 10, 64)
		endSec, _ := strconv.ParseInt(q.Get("end"), 10, 64)
		if endSec-startSec < 190*3600 || endSec-startSec > 194*3600 {
			t.Errorf("expected an eight day window, got %ds", endSec-startSec)
		}
		start := time.Unix(startSec, 0).UTC()
		payload := map[string]interface{}{"data": []map[string]interface{}{
			{"time": start.Add(5 * time.Hour).Format(time.RFC3339), "height": 1.2, "type": "high"},
			{"time": start.Add(11 * time.Hour).Format(time.RFC3339), "height": -0.1, "type": "low"},
			{"time": start.Add(30 * time.Hour).Format(time.RFC3339), "height": 1.4, "type": "high"},
		}}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer srv.Close()
	origBase := stormglassBaseURL
	stormglassBaseURL = srv.URL
	defer func() { stormglassBaseURL = origBase }()

	var parsed TidesResponse
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		TidesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/tides?refresh=1", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
	}

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected 1 upstream call (cached, refresh ignored), got %d", got)
	}
	if !parsed.Configured || len(parsed.Locations) != 1 {
		t.Fatalf("unexpected response: %+v", parsed)
	}
	if parsed.HeightUnit != "auto" {
		t.Fatalf("expected the default heightUnit auto, got %q", parsed.HeightUnit)
	}
	l := parsed.Locations[0]
	if l.Name != "San Francisco" || len(l.Events) != 3 || l.Error != "" || l.Today == "" {
		t.Fatalf("unexpected location: %+v", l)
	}
	if l.Events[0].Type != "high" || l.Events[1].Type != "low" {
		t.Fatalf("unexpected event order: %+v", l.Events)
	}
	la, _ := time.LoadLocation("America/Los_Angeles")
	_, wantOffset := time.Now().In(la).Zone()
	if l.UTCOffsetSeconds != wantOffset {
		t.Fatalf("expected utcOffsetSeconds %d, got %d", wantOffset, l.UTCOffsetSeconds)
	}
}

func TestTidesHandlerReportsUpstreamError(t *testing.T) {
	setupTidesEnv(t, "test-key")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"errors":{"key":"quota"}}`))
	}))
	defer srv.Close()
	origBase := stormglassBaseURL
	stormglassBaseURL = srv.URL
	defer func() { stormglassBaseURL = origBase }()

	rec := httptest.NewRecorder()
	TidesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/tides", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with per-location error, got %d", rec.Code)
	}
	var parsed TidesResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
	if len(parsed.Locations) != 1 || parsed.Locations[0].Error != "daily quota exceeded" || len(parsed.Locations[0].Events) != 0 {
		t.Fatalf("unexpected response: %+v", parsed)
	}
}

func TestTidesHandlerNotConfiguredWithoutKey(t *testing.T) {
	setupTidesEnv(t, "")
	rec := httptest.NewRecorder()
	TidesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/tides", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var parsed TidesResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
	if parsed.Configured || len(parsed.Locations) != 0 {
		t.Fatalf("expected unconfigured empty response, got %+v", parsed)
	}
}

func TestTidesHandlerRequiresAuth(t *testing.T) {
	t.Setenv("GLANCE_PASSCODE", "2468")
	t.Setenv("GLANCE_SESSION_SECRET", "test-session-secret-0123456789abcdef")
	t.Setenv("VERCEL", "1")
	rec := httptest.NewRecorder()
	TidesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/tides", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestTidesCacheableAtEdge(t *testing.T) {
	ok := TideLocation{Events: []TideEvent{{Type: "high"}}}
	failed := TideLocation{Events: []TideEvent{}, Error: "daily quota exceeded"}
	cases := []struct {
		name string
		resp TidesResponse
		want bool
	}{
		{"all locations ok", TidesResponse{Configured: true, Locations: []TideLocation{ok, ok}}, true},
		{"one location failed", TidesResponse{Configured: true, Locations: []TideLocation{ok, failed}}, false},
		{"location without events", TidesResponse{Configured: true, Locations: []TideLocation{{Events: []TideEvent{}}}}, false},
		{"not configured", TidesResponse{Locations: []TideLocation{}}, false},
	}
	for _, c := range cases {
		if got := tidesCacheableAtEdge(c.resp); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTakeTidesBudgetCapsRequestsPerUTCDay(t *testing.T) {
	resetTidesBudget(t)
	day := time.Date(2026, 12, 12, 23, 0, 0, 0, time.UTC)

	for i := 0; i < tidesMaxDailyRequests; i++ {
		if !takeTidesBudget(day) {
			t.Fatalf("request %d should be within the budget", i+1)
		}
	}
	if takeTidesBudget(day) {
		t.Fatal("request over the daily cap must be refused")
	}

	tidesBudgetMu.Lock()
	tidesBudgetLoaded = false
	tidesBudget = tidesBudgetState{}
	tidesBudgetMu.Unlock()
	if takeTidesBudget(day) {
		t.Fatal("the count must survive a restart (reloaded from disk)")
	}

	if !takeTidesBudget(day.Add(2 * time.Hour)) {
		t.Fatal("the budget must reset at 00:00 UTC")
	}
}

func TestTakeTidesBudgetStillCapsWhenStateFileIsUnwritable(t *testing.T) {
	resetTidesBudget(t)
	tidesBudgetPath = filepath.Join(t.TempDir(), "missing-dir", "budget.json")
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	for i := 0; i < tidesMaxDailyRequests; i++ {
		takeTidesBudget(now)
	}
	if takeTidesBudget(now) {
		t.Fatal("the in-memory count must cap requests even when the file cannot be written")
	}
}

func TestTidesHandlerNeverExceedsDailyBudgetOnRepeatedFailures(t *testing.T) {
	setupTidesEnv(t, "test-key")
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	origBase := stormglassBaseURL
	stormglassBaseURL = srv.URL
	defer func() { stormglassBaseURL = origBase }()

	var last TidesResponse
	for i := 0; i < 12; i++ {
		resetNewsCache()
		rec := httptest.NewRecorder()
		TidesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/tides", nil))
		_ = json.Unmarshal(rec.Body.Bytes(), &last)
	}

	if got := atomic.LoadInt32(&calls); got != tidesMaxDailyRequests {
		t.Fatalf("expected exactly %d upstream calls, got %d", tidesMaxDailyRequests, got)
	}
	if len(last.Locations) != 1 || last.Locations[0].Error != "daily request limit reached" {
		t.Fatalf("expected the limit error once the budget is spent, got %+v", last.Locations)
	}
}

func tidesTestServer(t *testing.T, calls *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		startSec, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		start := time.Unix(startSec, 0).UTC()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": []map[string]interface{}{
			{"time": start.Add(5 * time.Hour).Format(time.RFC3339), "height": 1.2, "type": "high"},
			{"time": start.Add(30 * time.Hour).Format(time.RFC3339), "height": 1.4, "type": "high"},
		}})
	}))
	origBase := stormglassBaseURL
	stormglassBaseURL = srv.URL
	t.Cleanup(func() { stormglassBaseURL = origBase; srv.Close() })
	return srv
}

func getTides(t *testing.T) TidesResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	TidesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/tides", nil))
	var parsed TidesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	return parsed
}

func TestTidesDataSurvivesRestartWithoutNewRequest(t *testing.T) {
	setupTidesEnv(t, "test-key")
	var calls int32
	tidesTestServer(t, &calls)

	first := getTides(t)
	simulateRestart()
	second := getTides(t)

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected 1 upstream call across a restart, got %d", got)
	}
	if len(first.Locations[0].Events) != 2 || len(second.Locations[0].Events) != 2 || second.Locations[0].Error != "" {
		t.Fatalf("expected the stored events after a restart, got %+v", second.Locations)
	}
	if first.Locations[0].Events[0].TimeMs != second.Locations[0].Events[0].TimeMs {
		t.Fatalf("stored events differ from the fetched ones: %+v vs %+v", first.Locations[0].Events, second.Locations[0].Events)
	}
}

func TestTidesFallsBackToStoredDataWhenBudgetIsSpent(t *testing.T) {
	setupTidesEnv(t, "test-key")
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	yesterday := todayStart.AddDate(0, 0, -1)

	mk := func(at time.Time, kind string) TideEvent {
		return TideEvent{Type: kind, TimeMs: at.UnixMilli(), Date: at.Format("2006-01-02"), Clock: at.Format("15:04"), HeightM: 1}
	}
	writeStoredTides("sf-tide|37.8063,-122.4659|MSL|8d", storedTides{
		Date: yesterday.Format("2006-01-02"),
		Events: []TideEvent{
			mk(yesterday.Add(6*time.Hour), "high"),
			mk(todayStart.Add(7*time.Hour), "high"),
			mk(todayStart.Add(13*time.Hour), "low"),
		},
	})
	tidesBudgetMu.Lock()
	tidesBudget = tidesBudgetState{Day: time.Now().UTC().Format("2006-01-02"), Count: tidesMaxDailyRequests}
	tidesBudgetLoaded = true
	tidesBudgetMu.Unlock()

	var calls int32
	tidesTestServer(t, &calls)
	got := getTides(t)

	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("no upstream call is allowed once the budget is spent")
	}
	l := got.Locations[0]
	if l.Error != "" || len(l.Events) != 2 {
		t.Fatalf("expected the two stored events from today onwards, got %+v", l)
	}
}

func TestTidesStoredDataFromEarlierDayStillTriggersRefresh(t *testing.T) {
	setupTidesEnv(t, "test-key")
	yesterday := time.Now().UTC().AddDate(0, 0, -1)
	writeStoredTides("sf-tide|37.8063,-122.4659|MSL|8d", storedTides{
		Date:   yesterday.Format("2006-01-02"),
		Events: []TideEvent{{Type: "high", TimeMs: yesterday.UnixMilli()}},
	})

	var calls int32
	tidesTestServer(t, &calls)
	got := getTides(t)

	if atomic.LoadInt32(&calls) != 1 || len(got.Locations[0].Events) != 2 {
		t.Fatalf("expected a refresh for a new day, calls=%d locations=%+v", calls, got.Locations)
	}
}

func TestTidesPassesDatumAndReturnsStation(t *testing.T) {
	cfg := `{
		"cities": [{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],
		"tides": {"datum": "lat", "locations": [
			{"id":"ard","name":"Ardkeen","region":"NIR","lat":54.4273,"lon":-5.5343,"timezone":"Europe/London"}
		]}
	}`
	setupTidesEnvWithConfig(t, "test-key", cfg)

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if got := r.URL.Query().Get("datum"); got != "LAT" {
			t.Errorf("expected datum=LAT upstream, got %q", got)
		}
		startSec, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		start := time.Unix(startSec, 0).UTC()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"time": start.Add(5 * time.Hour).Format(time.RFC3339), "height": 3.6, "type": "high"},
			},
			"meta": map[string]interface{}{
				"station": map[string]interface{}{"name": "portavogie", "distance": 14.2, "source": "sg", "lat": 54.46, "lng": -5.44},
			},
		})
	}))
	defer srv.Close()
	origBase := stormglassBaseURL
	stormglassBaseURL = srv.URL
	defer func() { stormglassBaseURL = origBase }()

	check := func(label string, got TidesResponse) {
		t.Helper()
		if got.Datum != "LAT" {
			t.Errorf("%s: expected datum LAT in the response, got %q", label, got.Datum)
		}
		st := got.Locations[0].Station
		if st == nil || st.Name != "portavogie" || st.DistanceKm == nil || *st.DistanceKm != 14.2 || st.Source != "sg" {
			t.Errorf("%s: unexpected station %+v", label, st)
		}
	}
	check("fetched", getTides(t))
	simulateRestart()
	check("after restart", getTides(t))
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected 1 upstream call, got %d", calls)
	}
}

func TestTidesChangingDatumRefetches(t *testing.T) {
	setupTidesEnv(t, "test-key")
	writeStoredTides("sf-tide|37.8063,-122.4659|LAT|8d", storedTides{
		Date:   time.Now().In(time.UTC).Format("2006-01-02"),
		Events: []TideEvent{{Type: "high"}},
	})
	var calls int32
	tidesTestServer(t, &calls)
	getTides(t)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("data stored for another datum must not be reused, calls=%d", calls)
	}
}

func within(t *testing.T, label string, got, want time.Time, tol time.Duration) {
	t.Helper()
	if d := got.Sub(want); d > tol || d < -tol {
		t.Errorf("%s: got %s, want %s (+/- %s)", label, got.UTC().Format("15:04"), want.UTC().Format("15:04"), tol)
	}
}

func TestSunriseSunsetMatchesKnownTimes(t *testing.T) {
	lat, lon := 51.5072, -0.1276
	cases := []struct {
		date      time.Time
		rise, set time.Time
		label     string
	}{
		{time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 21, 3, 43, 0, 0, time.UTC), time.Date(2026, 6, 21, 20, 21, 0, 0, time.UTC), "London midsummer"},
		{time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 8, 4, 0, 0, time.UTC), time.Date(2026, 12, 21, 15, 53, 0, 0, time.UTC), "London midwinter"},
	}
	for _, c := range cases {
		rise, set, ok := sunriseSunset(c.date, lat, lon)
		if !ok {
			t.Fatalf("%s: expected a sunrise and sunset", c.label)
		}
		within(t, c.label+" sunrise", rise, c.rise, 3*time.Minute)
		within(t, c.label+" sunset", set, c.set, 3*time.Minute)
	}
}

func TestSunriseSunsetPolarNight(t *testing.T) {
	if _, _, ok := sunriseSunset(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), 78.2, 15.6); ok {
		t.Fatal("Svalbard has no sunrise at midwinter")
	}
}

func TestAnnotateDaylight(t *testing.T) {
	at := func(h, m int) int64 { return time.Date(2026, 12, 12, h, m, 0, 0, time.UTC).UnixMilli() }
	events := []TideEvent{{TimeMs: at(2, 0)}, {TimeMs: at(12, 0)}, {TimeMs: at(16, 30)}, {TimeMs: at(7, 30)}}
	got := annotateDaylight(events, 54.4273, -5.5343)
	want := []bool{false, true, false, false}
	for i, w := range want {
		if got[i].Day != w {
			t.Errorf("event %d: Day = %v, want %v", i, got[i].Day, w)
		}
	}
	if events[1].Day {
		t.Error("annotateDaylight must not mutate the cached events")
	}
}

func TestTidesResponseCarriesSunTimesAndDaylight(t *testing.T) {
	setupTidesEnv(t, "test-key")
	var calls int32
	tidesTestServer(t, &calls)
	l := getTides(t).Locations[0]
	if len(l.Sun) != tidesDays || l.Sun[0].Date != l.Today || l.Sun[0].Sunrise == "" || l.Sun[0].Sunset == "" {
		t.Fatalf("expected sun times for today and tomorrow, got %+v", l.Sun)
	}
	if l.Sun[0].Sunrise >= l.Sun[0].Sunset {
		t.Fatalf("sunrise %s should be before sunset %s", l.Sun[0].Sunrise, l.Sun[0].Sunset)
	}
}

func TestTidesStoredDataFromShorterWindowIsNotReused(t *testing.T) {
	setupTidesEnv(t, "test-key")
	writeStoredTides("sf-tide|37.8063,-122.4659|MSL", storedTides{
		Date:   time.Now().In(time.UTC).Format("2006-01-02"),
		Events: []TideEvent{{Type: "high"}},
	})
	var calls int32
	tidesTestServer(t, &calls)
	getTides(t)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("data stored for a shorter window must not be reused, calls=%d", calls)
	}
}

const admiraltyTestConfig = `{
	"cities": [{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],
	"tides": {"provider": "admiralty", "locations": [
		{"id":"strangford","name":"Strangford","region":"NIR","lat":54.37,"lon":-5.55,"timezone":"Europe/London","stationId":"0587"}
	]}
}`

func admiraltyTestServer(t *testing.T, calls *int32) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if r.URL.Path != "/Stations/0587/TidalEvents" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.Header.Get("Ocp-Apim-Subscription-Key") != "adm-key" {
			t.Errorf("missing subscription key header, got %q", r.Header.Get("Ocp-Apim-Subscription-Key"))
		}
		if r.URL.Query().Get("duration") != "7" {
			t.Errorf("expected duration=7, got %q", r.URL.Query().Get("duration"))
		}
		day := time.Now().UTC().Format("2006-01-02")
		_ = json.NewEncoder(w).Encode([]map[string]interface{}{
			{"EventType": "HighWater", "DateTime": day + "T14:42:00", "Height": 3.62, "IsApproximateTime": false},
			{"EventType": "LowWater", "DateTime": day + "T20:55:00", "Height": 0.41},
			{"EventType": "Surprise", "DateTime": day + "T21:00:00", "Height": 9.9},
		})
	}))
	t.Cleanup(srv.Close)
	orig := admiraltyBaseURL
	admiraltyBaseURL = srv.URL
	t.Cleanup(func() { admiraltyBaseURL = orig })
}

func TestAdmiraltyProviderReturnsChartDatumEvents(t *testing.T) {
	setupTidesEnvWithConfig(t, "", admiraltyTestConfig)
	t.Setenv("ADMIRALTY_API_KEY", "adm-key")
	var calls int32
	admiraltyTestServer(t, &calls)

	got := getTides(t)
	if !got.Configured || got.Provider != "admiralty" || got.Datum != "CD" {
		t.Fatalf("expected a configured admiralty response with chart datum, got %+v", got)
	}
	l := got.Locations[0]
	if l.Error != "" || len(l.Events) != 2 {
		t.Fatalf("expected the high and low (unknown event types dropped), got %+v", l)
	}
	if l.Events[0].Type != "high" || l.Events[0].Clock != "14:42" || l.Events[0].HeightM != 3.62 {
		t.Fatalf("unexpected first event %+v", l.Events[0])
	}
	if l.Events[1].Type != "low" {
		t.Fatalf("unexpected second event %+v", l.Events[1])
	}
	if l.Station == nil || l.Station.Name == "" {
		t.Fatalf("expected the station to be reported, got %+v", l.Station)
	}

	simulateRestart()
	getTides(t)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("stored data must survive a restart without another request, calls=%d", calls)
	}
}

func TestAdmiraltyProviderNeedsItsOwnKeyAndStation(t *testing.T) {
	setupTidesEnvWithConfig(t, "stormglass-key-only", admiraltyTestConfig)
	got := getTides(t)
	if got.Configured || len(got.Locations) != 0 {
		t.Fatalf("a Stormglass key must not configure the admiralty provider, got %+v", got)
	}

	noStation := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],
		"tides":{"provider":"admiralty","locations":[{"id":"x","name":"X","lat":54.3,"lon":-5.5,"timezone":"Europe/London"}]}}`
	setupTidesEnvWithConfig(t, "", noStation)
	t.Setenv("ADMIRALTY_API_KEY", "adm-key")
	var calls int32
	admiraltyTestServer(t, &calls)
	l := getTides(t).Locations[0]
	if l.Error == "" || atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("a location without stationId must report an error and make no request, got %+v calls=%d", l, calls)
	}
}

func TestAdmiraltyErrorsDoNotLeakTheKey(t *testing.T) {
	setupTidesEnvWithConfig(t, "", admiraltyTestConfig)
	t.Setenv("ADMIRALTY_API_KEY", "adm-key")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid key adm-key"))
	}))
	defer srv.Close()
	orig := admiraltyBaseURL
	admiraltyBaseURL = srv.URL
	defer func() { admiraltyBaseURL = orig }()

	rec := httptest.NewRecorder()
	TidesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/tides", nil))
	if strings.Contains(rec.Body.String(), "adm-key") {
		t.Fatalf("the key leaked into the response: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "API key rejected") {
		t.Fatalf("expected a short key error, got %s", rec.Body.String())
	}
}
