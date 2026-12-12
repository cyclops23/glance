package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"glance/auth"
	"glance/config"
)

// /api/tides returns the next eight days of high/low tides for each location in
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
	Day     bool    `json:"day"` // the sun is up at this time
}

// TideSunDay holds a location's sunrise and sunset ("HH:MM", local) for one date.
type TideSunDay struct {
	Date    string `json:"date"`
	Sunrise string `json:"sunrise"`
	Sunset  string `json:"sunset"`
}

// TideStation is the Stormglass tide station that supplied a location's data.
type TideStation struct {
	Name       string   `json:"name"`
	DistanceKm *float64 `json:"distanceKm,omitempty"` // unknown for stations picked by id
	Source     string   `json:"source,omitempty"`
}

type TideLocation struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Region string `json:"region"`
	Today  string `json:"today"` // YYYY-MM-DD in the location's timezone
	// UTCOffsetSeconds is the location's current UTC offset, so the client can show its clock without Intl.
	UTCOffsetSeconds int          `json:"utcOffsetSeconds"`
	Events           []TideEvent  `json:"events"`
	Sun              []TideSunDay `json:"sun"`
	// Station is the station Stormglass picked as nearest to the coordinates.
	Station *TideStation `json:"station,omitempty"`
	Error   string       `json:"error,omitempty"`
}

type TidesResponse struct {
	FetchedAt  string         `json:"fetchedAt"`
	Configured bool           `json:"configured"` // STORMGLASS_API_KEY set and at least one location
	HeightUnit string         `json:"heightUnit"` // "auto", "m", "ft" or "ft-in" from tides.heightUnit
	Datum      string         `json:"datum"`      // reference level of the heights, from tides.datum ("CD" for admiralty)
	Provider   string         `json:"provider"`   // "stormglass" or "admiralty"
	Locations  []TideLocation `json:"locations"`
}

type rawTide struct {
	Time   string  `json:"time"`
	Height float64 `json:"height"`
	Type   string  `json:"type"`
}

const (
	tidesDays     = 8
	tidesCacheTTL = 12 * time.Hour

	// tidesMaxDailyRequests caps upstream calls per UTC day (Stormglass resets its quota at 00:00 UTC).
	tidesMaxDailyRequests = 5
)

var (
	stormglassBaseURL = "https://api.stormglass.io/v2"
	tidesHTTPClient   = &http.Client{Timeout: 12 * time.Second}

	errTidesBudget  = errors.New("daily request limit reached")
	errTidesStation = errors.New("set a valid stationId for this location")

	admiraltyBaseURL   = "https://admiraltyapi.azure-api.net/uktidalapi/api/V1"
	admiraltyStationRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)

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
	Date    string       `json:"date"` // local date the data was fetched for
	Events  []TideEvent  `json:"events"`
	Station *TideStation `json:"station,omitempty"`
}

type tidesResult struct {
	Events  []TideEvent
	Station *TideStation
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

func tidesAPIKey(provider string) string {
	if provider == "admiralty" {
		return strings.TrimSpace(os.Getenv("ADMIRALTY_API_KEY"))
	}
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

	src := tidesSource{Provider: cfg.Tides.Provider, APIKey: tidesAPIKey(cfg.Tides.Provider), Datum: cfg.Tides.Datum}
	if src.Provider == "admiralty" {
		src.Datum = "CD"
	}
	resp := TidesResponse{
		FetchedAt:  time.Now().UTC().Format(time.RFC3339),
		Configured: src.APIKey != "" && len(cfg.Tides.Locations) > 0,
		HeightUnit: cfg.Tides.HeightUnit,
		Datum:      src.Datum,
		Provider:   src.Provider,
		Locations:  []TideLocation{},
	}
	if resp.Configured {
		resp.Locations = make([]TideLocation, len(cfg.Tides.Locations))
		var wg sync.WaitGroup
		for i, loc := range cfg.Tides.Locations {
			wg.Add(1)
			go func(i int, loc config.CityConfig) {
				defer wg.Done()
				resp.Locations[i] = fetchTideLocation(src, loc)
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

// tidesSource is the provider, key and datum a handler call fetches with.
type tidesSource struct {
	Provider string
	APIKey   string
	Datum    string
}

func fetchTideLocation(src tidesSource, loc config.CityConfig) TideLocation {
	tz := loadTimezoneSafe(loc.Timezone)
	now := time.Now().In(tz)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, tz)
	end := start.AddDate(0, 0, tidesDays)
	today := start.Format("2006-01-02")

	_, offset := now.Zone()
	out := TideLocation{ID: loc.ID, Name: loc.Name, Region: loc.Region, Today: today, UTCOffsetSeconds: offset, Events: []TideEvent{}, Sun: sunDays(start, tz, loc.Lat, loc.Lon)}
	storeKey := fmt.Sprintf("%s|%.4f,%.4f|%s|%dd", loc.ID, loc.Lat, loc.Lon, src.Datum, tidesDays)
	if src.Provider == "admiralty" {
		storeKey = fmt.Sprintf("%s|admiralty:%s|%dd", loc.ID, loc.StationID, tidesDays)
	}
	stored, hasStored := readStoredTides(storeKey)
	v, err := cachedNews("tides|"+storeKey+"|"+today, tidesCacheTTL, false, func() (interface{}, error) {
		if hasStored && stored.Date == today {
			return tidesResult{Events: stored.Events, Station: stored.Station}, nil
		}
		if src.Provider == "admiralty" && !admiraltyStationRe.MatchString(loc.StationID) {
			return nil, errTidesStation
		}
		if !takeTidesBudget(time.Now()) {
			return nil, errTidesBudget
		}
		var raw []rawTide
		var station *TideStation
		var err error
		if src.Provider == "admiralty" {
			raw, station, err = fetchAdmiraltyEvents(src.APIKey, loc.StationID)
		} else {
			raw, station, err = fetchStormglassExtremes(src.APIKey, src.Datum, loc.Lat, loc.Lon, start, end)
		}
		if err != nil {
			return nil, err
		}
		events := mapTideEvents(raw, tz, start, end)
		writeStoredTides(storeKey, storedTides{Date: today, Events: events, Station: station})
		return tidesResult{Events: events, Station: station}, nil
	})
	if err != nil {
		log.Printf("[tides] %q failed: %v", loc.Name, err)
		if hasStored {
			if events := eventsFrom(stored.Events, start); len(events) > 0 {
				out.Events = annotateDaylight(events, loc.Lat, loc.Lon)
				out.Station = stored.Station
				return out
			}
		}
		out.Error = err.Error()
		return out
	}
	res := v.(tidesResult)
	out.Events = annotateDaylight(res.Events, loc.Lat, loc.Lon)
	out.Station = res.Station
	return out
}

func fetchStormglassExtremes(apiKey, datum string, lat, lon float64, start, end time.Time) ([]rawTide, *TideStation, error) {
	params := url.Values{}
	params.Set("lat", strconv.FormatFloat(lat, 'f', 4, 64))
	params.Set("lng", strconv.FormatFloat(lon, 'f', 4, 64))
	params.Set("start", strconv.FormatInt(start.Unix(), 10))
	params.Set("end", strconv.FormatInt(end.Unix(), 10))
	params.Set("datum", datum)

	req, err := http.NewRequest(http.MethodGet, stormglassBaseURL+"/tide/extremes/point?"+params.Encode(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", apiKey)

	resp, err := tidesHTTPClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusPaymentRequired:
		return nil, nil, fmt.Errorf("daily quota exceeded")
	case http.StatusForbidden:
		return nil, nil, fmt.Errorf("API key rejected")
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, nil, fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}

	var body struct {
		Data []rawTide `json:"data"`
		Meta struct {
			Station struct {
				Name     string  `json:"name"`
				Distance float64 `json:"distance"`
				Source   string  `json:"source"`
			} `json:"station"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, nil, err
	}
	var station *TideStation
	if st := body.Meta.Station; st.Name != "" {
		distance := st.Distance
		station = &TideStation{Name: st.Name, DistanceKm: &distance, Source: st.Source}
	}
	return body.Data, station, nil
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }
func deg(rad float64) float64 { return rad * 180 / math.Pi }

// solarPosition returns the sun's declination (radians) and the equation of time (minutes) at t (NOAA formulas).
func solarPosition(t time.Time) (float64, float64) {
	jd := float64(t.Unix())/86400 + 2440587.5
	c := (jd - 2451545.0) / 36525.0
	l0 := math.Mod(280.46646+c*(36000.76983+c*0.0003032), 360)
	m := rad(357.52911 + c*(35999.05029-0.0001537*c))
	e := 0.016708634 - c*(0.000042037+0.0000001267*c)
	center := math.Sin(m)*(1.914602-c*(0.004817+0.000014*c)) + math.Sin(2*m)*(0.019993-0.000101*c) + math.Sin(3*m)*0.000289
	omega := 125.04 - 1934.136*c
	lambda := l0 + center - 0.00569 - 0.00478*math.Sin(rad(omega))
	eps := 23 + (26+(21.448-c*(46.815+c*(0.00059-c*0.001813)))/60)/60 + 0.00256*math.Cos(rad(omega))
	decl := math.Asin(math.Sin(rad(eps)) * math.Sin(rad(lambda)))
	y := math.Tan(rad(eps) / 2)
	y *= y
	l0r := rad(l0)
	eq := 4 * deg(y*math.Sin(2*l0r)-2*e*math.Sin(m)+4*e*y*math.Sin(m)*math.Cos(2*l0r)-0.5*y*y*math.Sin(4*l0r)-1.25*e*e*math.Sin(2*m))
	return decl, eq
}

// solarElevation returns the sun's elevation in degrees above the horizon at t for a point on Earth.
func solarElevation(t time.Time, lat, lon float64) float64 {
	decl, eq := solarPosition(t)
	u := t.UTC()
	minutes := float64(u.Hour()*60+u.Minute()) + float64(u.Second())/60
	hourAngle := math.Mod(minutes+eq+4*lon+2880, 1440)/4 - 180
	cosZenith := math.Sin(rad(lat))*math.Sin(decl) + math.Cos(rad(lat))*math.Cos(decl)*math.Cos(rad(hourAngle))
	return 90 - deg(math.Acos(math.Max(-1, math.Min(1, cosZenith))))
}

// sunriseSunset returns the UTC sunrise and sunset around local solar noon of day's calendar date, or false in polar day or night.
func sunriseSunset(day time.Time, lat, lon float64) (time.Time, time.Time, bool) {
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	decl, eq := solarPosition(midnight.Add(time.Duration((720 - 4*lon) * float64(time.Minute))))
	cosH := math.Cos(rad(90.833))/(math.Cos(rad(lat))*math.Cos(decl)) - math.Tan(rad(lat))*math.Tan(decl)
	if cosH < -1 || cosH > 1 {
		return time.Time{}, time.Time{}, false
	}
	half := 4 * deg(math.Acos(cosH))
	noon := 720 - 4*lon - eq
	return midnight.Add(time.Duration((noon - half) * float64(time.Minute))), midnight.Add(time.Duration((noon + half) * float64(time.Minute))), true
}

func sunDays(start time.Time, tz *time.Location, lat, lon float64) []TideSunDay {
	days := make([]TideSunDay, 0, tidesDays)
	for i := 0; i < tidesDays; i++ {
		d := start.AddDate(0, 0, i)
		entry := TideSunDay{Date: d.Format("2006-01-02")}
		if rise, set, ok := sunriseSunset(time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC), lat, lon); ok {
			entry.Sunrise = rise.In(tz).Format("15:04")
			entry.Sunset = set.In(tz).Format("15:04")
		}
		days = append(days, entry)
	}
	return days
}

// annotateDaylight returns a copy of events with Day set from the sun's elevation at each tide.
func annotateDaylight(events []TideEvent, lat, lon float64) []TideEvent {
	out := make([]TideEvent, len(events))
	for i, ev := range events {
		out[i] = ev
		out[i].Day = solarElevation(time.UnixMilli(ev.TimeMs), lat, lon) > -0.833
	}
	return out
}

// fetchAdmiraltyEvents returns the next seven days of high and low water for a station from the
// UK Admiralty Tidal API. Heights are metres above chart datum; times are UTC.
func fetchAdmiraltyEvents(apiKey, stationID string) ([]rawTide, *TideStation, error) {
	req, err := http.NewRequest(http.MethodGet, admiraltyBaseURL+"/Stations/"+url.PathEscape(stationID)+"/TidalEvents?duration=7", nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", apiKey)

	resp, err := tidesHTTPClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, nil, fmt.Errorf("API key rejected")
	case http.StatusNotFound:
		return nil, nil, fmt.Errorf("station not found")
	case http.StatusTooManyRequests:
		return nil, nil, fmt.Errorf("request limit reached")
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, nil, fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}

	var body []struct {
		EventType string  `json:"EventType"`
		DateTime  string  `json:"DateTime"`
		Height    float64 `json:"Height"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, nil, err
	}
	events := make([]rawTide, 0, len(body))
	for _, e := range body {
		kind := ""
		switch strings.ToLower(e.EventType) {
		case "highwater":
			kind = "high"
		case "lowwater":
			kind = "low"
		default:
			continue
		}
		at, err := time.Parse("2006-01-02T15:04:05", strings.TrimSuffix(e.DateTime, "Z"))
		if err != nil {
			if at, err = time.Parse(time.RFC3339, e.DateTime); err != nil {
				continue
			}
		}
		events = append(events, rawTide{Time: at.UTC().Format(time.RFC3339), Height: e.Height, Type: kind})
	}
	return events, &TideStation{Name: "Admiralty station " + stationID, Source: "admiralty"}, nil
}

// mapTideEvents keeps high/low extremes inside [start, end), sorted by time,
// with date and clock converted to the location's timezone.
func mapTideEvents(data []rawTide, tz *time.Location, start, end time.Time) []TideEvent {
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
