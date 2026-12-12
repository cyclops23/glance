package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"glance/auth"
	"glance/config"
)

// /api/tides returns today's and tomorrow's high/low tides for each location in
// config tides.locations, from Stormglass. The API key comes from the
// STORMGLASS_API_KEY env var. Results are cached per location per local day, so
// a location costs one upstream request per day and ?refresh=1 is ignored. A hard
// cap of tidesMaxDailyRequests upstream calls per UTC day applies on top. The latest data
// is also stored on disk, so a restart reuses it and a spent budget still shows it.
//
// Note: every helper for /api/tides lives in this file. Vercel treats each .go
// file in api/ as a serverless entrypoint, so helper-only files there break
// the build.

type TideEvent struct {
	Type    string  `json:"type"` // "high" or "low"
	TimeMs  int64   `json:"timeMs"`
	Date    string  `json:"date"`  // YYYY-MM-DD in the location's timezone
	Clock   string  `json:"clock"` // HH:MM (24h) in the location's timezone
	HeightM float64 `json:"heightM"`
}

type TideLocation struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Region string `json:"region"`
	Today  string `json:"today"` // YYYY-MM-DD in the location's timezone
	// UTCOffsetSeconds is the location's current UTC offset, so the client can show its clock without Intl.
	UTCOffsetSeconds int         `json:"utcOffsetSeconds"`
	Events           []TideEvent `json:"events"`
	Error            string      `json:"error,omitempty"`
}

type TidesResponse struct {
	FetchedAt  string         `json:"fetchedAt"`
	Configured bool           `json:"configured"` // STORMGLASS_API_KEY set and at least one location
	HeightUnit string         `json:"heightUnit"` // "auto", "m", "ft" or "ft-in" from tides.heightUnit
	Locations  []TideLocation `json:"locations"`
}

type stormglassExtreme struct {
	Time   string  `json:"time"`
	Height float64 `json:"height"`
	Type   string  `json:"type"`
}

const (
	tidesDays     = 2
	tidesCacheTTL = 12 * time.Hour

	// tidesMaxDailyRequests caps upstream calls per UTC day (Stormglass resets its quota at 00:00 UTC).
	tidesMaxDailyRequests = 5
)

var (
	stormglassBaseURL = "https://api.stormglass.io/v2"
	tidesHTTPClient   = &http.Client{Timeout: 12 * time.Second}

	errTidesBudget = errors.New("daily request limit reached")

	tidesBudgetMu     sync.Mutex
	tidesBudget       tidesBudgetState
	tidesBudgetLoaded bool
	tidesBudgetPath   = filepath.Join(os.TempDir(), "glance-tides-budget.json")
)

var (
	tidesStoreMu     sync.Mutex
	tidesStore       map[string]storedTides
	tidesStoreLoaded bool
	tidesStorePath   = filepath.Join(os.TempDir(), "glance-tides-cache.json")
)

// storedTides is the last successful fetch for one location, kept on disk so a rebuilt
// container reuses it instead of spending a request, and can still show it once the budget is spent.
type storedTides struct {
	Date   string      `json:"date"` // local date the data was fetched for
	Events []TideEvent `json:"events"`
}

type tidesBudgetState struct {
	Day   string `json:"day"` // YYYY-MM-DD in UTC
	Count int    `json:"count"`
}

// takeTidesBudget reserves one upstream request for the current UTC day, or reports the cap is spent.
// The count lives in memory and is mirrored to a file so a restart cannot reset it.
func takeTidesBudget(now time.Time) bool {
	tidesBudgetMu.Lock()
	defer tidesBudgetMu.Unlock()

	if !tidesBudgetLoaded {
		tidesBudgetLoaded = true
		if raw, err := os.ReadFile(tidesBudgetPath); err == nil {
			_ = json.Unmarshal(raw, &tidesBudget)
		}
	}
	day := now.UTC().Format("2006-01-02")
	if tidesBudget.Day != day {
		tidesBudget = tidesBudgetState{Day: day}
	}
	if tidesBudget.Count >= tidesMaxDailyRequests {
		return false
	}
	tidesBudget.Count++
	if raw, err := json.Marshal(tidesBudget); err == nil {
		if err := os.WriteFile(tidesBudgetPath, raw, 0o600); err != nil {
			log.Printf("[tides] could not persist request budget: %v", err)
		}
	}
	return true
}

func stormglassAPIKey() string {
	return strings.TrimSpace(os.Getenv("STORMGLASS_API_KEY"))
}

// TidesHandler serves GET /api/tides on Vercel (and locally via cmd/devserver).
func TidesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		auth.WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !auth.RequireAuth(w, r) {
		return
	}

	cfg, _, isDevDisk, err := config.LoadNormalizedConfig()
	if err != nil {
		auth.WriteJSONError(w, http.StatusInternalServerError, fmt.Sprintf("invalid dashboard config: %v", err))
		return
	}

	apiKey := stormglassAPIKey()
	resp := TidesResponse{
		FetchedAt:  time.Now().UTC().Format(time.RFC3339),
		Configured: apiKey != "" && len(cfg.Tides.Locations) > 0,
		HeightUnit: cfg.Tides.HeightUnit,
		Locations:  []TideLocation{},
	}
	if resp.Configured {
		resp.Locations = make([]TideLocation, len(cfg.Tides.Locations))
		var wg sync.WaitGroup
		for i, loc := range cfg.Tides.Locations {
			wg.Add(1)
			go func(i int, loc config.CityConfig) {
				defer wg.Done()
				resp.Locations[i] = fetchTideLocation(apiKey, loc)
			}(i, loc)
		}
		wg.Wait()
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if isDevDisk || auth.IsRequired() || !tidesCacheableAtEdge(resp) {
		w.Header().Set("Cache-Control", "private, no-store")
	} else {
		w.Header().Set("Cache-Control", "public, s-maxage=3600, stale-while-revalidate=600")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// tidesCacheableAtEdge is false when the response holds an error or no data, so
// a transient upstream failure is not pinned at the CDN past the server's retry backoff.
func tidesCacheableAtEdge(resp TidesResponse) bool {
	if !resp.Configured {
		return false
	}
	for _, loc := range resp.Locations {
		if loc.Error != "" || len(loc.Events) == 0 {
			return false
		}
	}
	return true
}

func readStoredTides(key string) (storedTides, bool) {
	tidesStoreMu.Lock()
	defer tidesStoreMu.Unlock()
	loadTidesStoreLocked()
	st, ok := tidesStore[key]
	return st, ok
}

func writeStoredTides(key string, st storedTides) {
	tidesStoreMu.Lock()
	defer tidesStoreMu.Unlock()
	loadTidesStoreLocked()
	tidesStore[key] = st
	if raw, err := json.Marshal(tidesStore); err == nil {
		if err := os.WriteFile(tidesStorePath, raw, 0o600); err != nil {
			log.Printf("[tides] could not persist tide data: %v", err)
		}
	}
}

func loadTidesStoreLocked() {
	if tidesStoreLoaded {
		return
	}
	tidesStoreLoaded = true
	tidesStore = map[string]storedTides{}
	if raw, err := os.ReadFile(tidesStorePath); err == nil {
		_ = json.Unmarshal(raw, &tidesStore)
		if tidesStore == nil {
			tidesStore = map[string]storedTides{}
		}
	}
}

func eventsFrom(events []TideEvent, start time.Time) []TideEvent {
	out := make([]TideEvent, 0, len(events))
	for _, ev := range events {
		if ev.TimeMs >= start.UnixMilli() {
			out = append(out, ev)
		}
	}
	return out
}

func fetchTideLocation(apiKey string, loc config.CityConfig) TideLocation {
	tz := loadTimezoneSafe(loc.Timezone)
	now := time.Now().In(tz)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, tz)
	end := start.AddDate(0, 0, tidesDays)
	today := start.Format("2006-01-02")

	_, offset := now.Zone()
	out := TideLocation{ID: loc.ID, Name: loc.Name, Region: loc.Region, Today: today, UTCOffsetSeconds: offset, Events: []TideEvent{}}
	storeKey := fmt.Sprintf("%s|%.4f,%.4f", loc.ID, loc.Lat, loc.Lon)
	stored, hasStored := readStoredTides(storeKey)
	v, err := cachedNews("tides|"+storeKey+"|"+today, tidesCacheTTL, false, func() (interface{}, error) {
		if hasStored && stored.Date == today {
			return stored.Events, nil
		}
		if !takeTidesBudget(time.Now()) {
			return nil, errTidesBudget
		}
		raw, err := fetchStormglassExtremes(apiKey, loc.Lat, loc.Lon, start, end)
		if err != nil {
			return nil, err
		}
		events := mapTideEvents(raw, tz, start, end)
		writeStoredTides(storeKey, storedTides{Date: today, Events: events})
		return events, nil
	})
	if err != nil {
		log.Printf("[tides] %q failed: %v", loc.Name, err)
		if hasStored {
			if events := eventsFrom(stored.Events, start); len(events) > 0 {
				out.Events = events
				return out
			}
		}
		out.Error = err.Error()
		return out
	}
	out.Events = v.([]TideEvent)
	return out
}

func fetchStormglassExtremes(apiKey string, lat, lon float64, start, end time.Time) ([]stormglassExtreme, error) {
	params := url.Values{}
	params.Set("lat", strconv.FormatFloat(lat, 'f', 4, 64))
	params.Set("lng", strconv.FormatFloat(lon, 'f', 4, 64))
	params.Set("start", strconv.FormatInt(start.Unix(), 10))
	params.Set("end", strconv.FormatInt(end.Unix(), 10))

	req, err := http.NewRequest(http.MethodGet, stormglassBaseURL+"/tide/extremes/point?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", apiKey)

	resp, err := tidesHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusPaymentRequired:
		return nil, fmt.Errorf("daily quota exceeded")
	case http.StatusForbidden:
		return nil, fmt.Errorf("API key rejected")
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}

	var body struct {
		Data []stormglassExtreme `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Data, nil
}

// mapTideEvents keeps high/low extremes inside [start, end), sorted by time,
// with date and clock converted to the location's timezone.
func mapTideEvents(data []stormglassExtreme, tz *time.Location, start, end time.Time) []TideEvent {
	events := make([]TideEvent, 0, len(data))
	for _, d := range data {
		kind := strings.ToLower(d.Type)
		if kind != "high" && kind != "low" {
			continue
		}
		t, err := time.Parse(time.RFC3339, d.Time)
		if err != nil || t.Before(start) || !t.Before(end) {
			continue
		}
		local := t.In(tz)
		events = append(events, TideEvent{
			Type:    kind,
			TimeMs:  t.UnixMilli(),
			Date:    local.Format("2006-01-02"),
			Clock:   local.Format("15:04"),
			HeightM: d.Height,
		})
	}
	sort.Slice(events, func(i, j int) bool { return events[i].TimeMs < events[j].TimeMs })
	return events
}
