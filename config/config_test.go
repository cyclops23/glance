package config

import (
	"fmt"
	"testing"
)

func TestParseAndNormalizeCarouselSchedule(t *testing.T) {
	// Embedded default config should carry the configured photo/dashboard schedule
	cfg, err := ParseAndNormalizeConfig(embeddedConfigJSON)
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}

	want := []CarouselScheduleStep{
		{Slide: "weather", Seconds: 15},
		{Slide: "stocks", Seconds: 15},
		{Slide: "calendar", Seconds: 15},
		{Slide: "world", Seconds: 15},
		{Slide: "tides", Seconds: 15},
		{Slide: "news", Seconds: 30},
		{Slide: "photos", Seconds: 30},
	}
	if len(cfg.Carousel.Schedule) != len(want) {
		t.Fatalf("expected %d schedule steps, got %d: %+v", len(want), len(cfg.Carousel.Schedule), cfg.Carousel.Schedule)
	}
	for i := range want {
		if cfg.Carousel.Schedule[i] != want[i] {
			t.Fatalf("step %d: got %+v, want %+v", i, cfg.Carousel.Schedule[i], want[i])
		}
	}
	// FX pairs are built from world.homeCurrency + world.currencies
	wantSyms := []string{"EUR=X", "CNY=X", "JPY=X", "GBP=X", "SGD=X", "AUD=X"}
	if len(cfg.World.FXPairs) != len(wantSyms) {
		t.Fatalf("unexpected derived world FX pairs: %+v", cfg.World.FXPairs)
	}
	for i, sym := range wantSyms {
		if cfg.World.FXPairs[i].Symbol != sym || cfg.World.FXPairs[i].Base != "USD" {
			t.Fatalf("derived FX pair %d: got %+v, want %s", i, cfg.World.FXPairs[i], sym)
		}
	}
	if cfg.Ambient.Enabled == nil || !*cfg.Ambient.Enabled || cfg.Ambient.ResumeAfterSeconds != 60 {
		t.Fatalf("unexpected ambient config: %+v", cfg.Ambient)
	}
	if cfg.Photos.SlideIntervalSeconds != 15 {
		t.Fatalf("expected default photos slideIntervalSeconds 15, got %d", cfg.Photos.SlideIntervalSeconds)
	}
	if cfg.IdleResetSeconds != 60 {
		t.Fatalf("expected default idleResetSeconds 60, got %d", cfg.IdleResetSeconds)
	}
	if !cfg.NightMode.Enabled || cfg.NightMode.StartHour != 23 || cfg.NightMode.EndHour != 7 || cfg.NightMode.DimOpacity <= 0 {
		t.Fatalf("unexpected default nightMode config: %+v", cfg.NightMode)
	}

	// Aliases ("photo", "stock"), custom durations, and invalid slide filtering
	customJSON := []byte(`{
		"idleResetSeconds": 90,
		"cities": [{"id":"c1","name":"Test","region":"CA","lat":37,"lon":-122,"timezone":"America/Los_Angeles"}],
		"carousel": {
			"autoRotate": true,
			"intervalSeconds": 20,
			"manualPauseSeconds": 180,
			"schedule": [
				{"slide": "photo", "seconds": 45},
				{"slide": "stock", "seconds": 12},
				{"slide": "unknown", "seconds": 10},
				{"slide": "weather", "seconds": 2}
			]
		},
		"photos": {
			"slideIntervalSeconds": 25
		}
	}`)
	customCfg, err := ParseAndNormalizeConfig(customJSON)
	if err != nil {
		t.Fatalf("custom ParseAndNormalizeConfig failed: %v", err)
	}
	wantCustom := []CarouselScheduleStep{
		{Slide: "photos", Seconds: 45},
		{Slide: "stocks", Seconds: 12},
		{Slide: "weather", Seconds: 20},
	}
	if len(customCfg.Carousel.Schedule) != len(wantCustom) {
		t.Fatalf("expected %d custom steps, got %+v", len(wantCustom), customCfg.Carousel.Schedule)
	}
	for i := range wantCustom {
		if customCfg.Carousel.Schedule[i] != wantCustom[i] {
			t.Fatalf("custom step %d: got %+v, want %+v", i, customCfg.Carousel.Schedule[i], wantCustom[i])
		}
	}
	if customCfg.Photos.SlideIntervalSeconds != 25 {
		t.Fatalf("expected custom photos slideIntervalSeconds 25, got %d", customCfg.Photos.SlideIntervalSeconds)
	}
	// Omitted ambient section: enabled with the 60s default
	if customCfg.Ambient.Enabled == nil || !*customCfg.Ambient.Enabled || customCfg.Ambient.ResumeAfterSeconds != 60 {
		t.Fatalf("expected ambient defaults when omitted, got %+v", customCfg.Ambient)
	}
	offCfg, err := ParseAndNormalizeConfig([]byte(`{"cities":[{"id":"a","name":"A","timezone":"UTC"}],"ambient":{"enabled":false,"resumeAfterSeconds":120}}`))
	if err != nil || *offCfg.Ambient.Enabled || offCfg.Ambient.ResumeAfterSeconds != 120 {
		t.Fatalf("expected ambient disabled with 120s, got %+v %v", offCfg.Ambient, err)
	}
	if customCfg.IdleResetSeconds != 90 {
		t.Fatalf("expected custom idleResetSeconds 90, got %d", customCfg.IdleResetSeconds)
	}
}

func city(id, tz string) CityConfig {
	return CityConfig{ID: id, Name: id, Timezone: tz}
}

func TestDeriveFXPairsFromCities(t *testing.T) {
	// Dedupes currencies, skips the home currency and unknown zones, keeps city order
	pairs := deriveFXPairs([]CityConfig{
		city("sunnyvale", "America/Los_Angeles"),
		city("nyc", "America/New_York"),
		city("tokyo", "Asia/Tokyo"),
		city("paris", "Europe/Paris"),
		city("berlin", "Europe/Berlin"),
		city("nowhere", "Antarctica/Troll"),
		city("zurich", "Europe/Zurich"),
	})
	want := []FXPairConfig{
		{Symbol: "JPY=X", Base: "USD", Quote: "JPY", Label: "USD / JPY"},
		{Symbol: "EUR=X", Base: "USD", Quote: "EUR", Label: "USD / EUR"},
		{Symbol: "CHF=X", Base: "USD", Quote: "CHF", Label: "USD / CHF"},
	}
	if len(pairs) != len(want) {
		t.Fatalf("got %+v, want %+v", pairs, want)
	}
	for i := range want {
		if pairs[i] != want[i] {
			t.Fatalf("pair %d: got %+v, want %+v", i, pairs[i], want[i])
		}
	}

	// Non-USD home uses Yahoo cross symbols
	cross := deriveFXPairs([]CityConfig{city("london", "Europe/London"), city("tokyo", "Asia/Tokyo"), city("sf", "America/Los_Angeles")})
	if len(cross) != 2 || cross[0].Symbol != "GBPJPY=X" || cross[1].Symbol != "GBPUSD=X" || cross[1].Label != "GBP / USD" {
		t.Fatalf("unexpected cross pairs: %+v", cross)
	}

	// Unknown home timezone or a single city yields no pairs
	if got := deriveFXPairs([]CityConfig{city("x", "Antarctica/Troll"), city("tokyo", "Asia/Tokyo")}); len(got) != 0 {
		t.Fatalf("expected no pairs for unknown home zone, got %+v", got)
	}
	if got := deriveFXPairs([]CityConfig{city("tokyo", "Asia/Tokyo")}); len(got) != 0 {
		t.Fatalf("expected no pairs for a single city, got %+v", got)
	}
}

func TestExplicitFXPairsOverrideDerivation(t *testing.T) {
	cfg, err := ParseAndNormalizeConfig([]byte(`{
		"cities": [
			{"id":"a","name":"A","timezone":"America/Los_Angeles"},
			{"id":"b","name":"B","timezone":"Asia/Tokyo"}
		],
		"world": {"fxPairs": [{"symbol": "KRW=X"}]}
	}`))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if len(cfg.World.FXPairs) != 1 || cfg.World.FXPairs[0].Quote != "KRW" || cfg.World.FXPairs[0].Label != "USD / KRW" {
		t.Fatalf("expected explicit fxPairs to win, got %+v", cfg.World.FXPairs)
	}
}

func TestHolidayThemesConfig(t *testing.T) {
	// Embedded default config includes all 15 holiday themes enabled with default dates
	defCfg, _, _, err := LoadNormalizedConfig()
	if err != nil {
		t.Fatalf("LoadNormalizedConfig failed: %v", err)
	}
	if len(defCfg.Photos.HolidayThemes) != 15 {
		t.Fatalf("expected 15 default holiday themes, got %d", len(defCfg.Photos.HolidayThemes))
	}
	for id, theme := range defCfg.Photos.HolidayThemes {
		if theme.Enabled == nil || !*theme.Enabled {
			t.Fatalf("expected default theme %q to be enabled", id)
		}
		if theme.Start == "" || theme.End == "" {
			t.Fatalf("expected default theme %q to have start/end dates, got %+v", id, theme)
		}
	}

	// Custom overrides: disable one, customize dates on another, omit enabled -> defaults true
	cfg, err := ParseAndNormalizeConfig([]byte(`{
		"cities": [{"id":"c1","name":"Test","timezone":"America/Los_Angeles"}],
		"photos": {
			"holidayThemes": {
				"Halloween": {"enabled": false},
				"christmas": {"start": " 12-01 ", "end": " 12-31 "}
			}
		}
	}`))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	h, ok := cfg.Photos.HolidayThemes["halloween"]
	if !ok || h.Enabled == nil || *h.Enabled {
		t.Fatalf("expected halloween disabled, got %+v", h)
	}
	x, ok := cfg.Photos.HolidayThemes["christmas"]
	if !ok || x.Enabled == nil || !*x.Enabled || x.Start != "12-01" || x.End != "12-31" {
		t.Fatalf("unexpected christmas override: %+v", x)
	}
}

func TestTidesConfigDefaults(t *testing.T) {
	cfg, err := ParseAndNormalizeConfig([]byte(`{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}]}`))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if cfg.Slides.Tides == nil || *cfg.Slides.Tides {
		t.Fatalf("tides slide should default to off, got %+v", cfg.Slides.Tides)
	}

	raw := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],
		"slides":{"tides":true},
		"carousel":{"schedule":[{"slide":"Tide","seconds":20}]},
		"tides":{"locations":[{"id":"1"},{"id":"2"},{"id":"3"},{"id":"4"},{"id":"5"}]}}`
	cfg, err = ParseAndNormalizeConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if !*cfg.Slides.Tides {
		t.Fatalf("expected tides slide enabled")
	}
	if len(cfg.Tides.Locations) != MaxTideLocations {
		t.Fatalf("expected %d locations after cap, got %d", MaxTideLocations, len(cfg.Tides.Locations))
	}
	if len(cfg.Carousel.Schedule) != 1 || cfg.Carousel.Schedule[0] != (CarouselScheduleStep{Slide: "tides", Seconds: 20}) {
		t.Fatalf("expected tide alias to normalize to tides, got %+v", cfg.Carousel.Schedule)
	}
}

func TestCalendarShowLunarDefaultsToTrue(t *testing.T) {
	base := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}]%s}`

	cfg, err := ParseAndNormalizeConfig([]byte(fmt.Sprintf(base, "")))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if cfg.Calendar.ShowLunar == nil || !*cfg.Calendar.ShowLunar {
		t.Fatalf("showLunar should default to true, got %+v", cfg.Calendar.ShowLunar)
	}

	cfg, err = ParseAndNormalizeConfig([]byte(fmt.Sprintf(base, `,"calendar":{"showLunar":false}`)))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if cfg.Calendar.ShowLunar == nil || *cfg.Calendar.ShowLunar {
		t.Fatalf("explicit showLunar=false must be kept, got %+v", cfg.Calendar.ShowLunar)
	}
}

func TestTidesDatumNormalization(t *testing.T) {
	cases := map[string]string{
		"":      "MSL",
		"msl":   "MSL",
		" lat ": "LAT",
		"MLLW":  "MLLW",
		"mlw":   "MLW",
		"MHW":   "MHW",
		"mhhw":  "MHHW",
		"hat":   "HAT",
		"chart": "MSL",
	}
	for in, want := range cases {
		raw := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],"tides":{"datum":"` + in + `"}}`
		cfg, err := ParseAndNormalizeConfig([]byte(raw))
		if err != nil {
			t.Fatalf("ParseAndNormalizeConfig(%q) failed: %v", in, err)
		}
		if cfg.Tides.Datum != want {
			t.Errorf("datum %q normalised to %q, want %q", in, cfg.Tides.Datum, want)
		}
	}
}

func TestTidesHeightUnitNormalization(t *testing.T) {
	cases := map[string]string{
		"":         "auto",
		"auto":     "auto",
		"m":        "m",
		" M ":      "m",
		"ft":       "ft",
		"ft-in":    "ft-in",
		"FT-IN":    "ft-in",
		"ftin":     "ft-in",
		"ft/in":    "ft-in",
		"furlongs": "auto",
	}
	for in, want := range cases {
		raw := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],"tides":{"heightUnit":"` + in + `"}}`
		cfg, err := ParseAndNormalizeConfig([]byte(raw))
		if err != nil {
			t.Fatalf("ParseAndNormalizeConfig(%q) failed: %v", in, err)
		}
		if cfg.Tides.HeightUnit != want {
			t.Errorf("heightUnit %q normalised to %q, want %q", in, cfg.Tides.HeightUnit, want)
		}
	}
}

func TestRequestsConfigDefaults(t *testing.T) {
	cfg, err := ParseAndNormalizeConfig([]byte(`{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}]}`))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if cfg.Slides.Requests == nil || *cfg.Slides.Requests {
		t.Fatalf("requests slide should default to off, got %+v", cfg.Slides.Requests)
	}

	raw := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],
		"slides":{"requests":true},
		"carousel":{"schedule":[{"slide":"Requests","seconds":20},{"slide":"request","seconds":25},{"slide":"jellyseerr","seconds":30}]}}`
	cfg, err = ParseAndNormalizeConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if !*cfg.Slides.Requests {
		t.Fatalf("expected requests slide enabled")
	}
	want := []CarouselScheduleStep{{Slide: "requests", Seconds: 20}, {Slide: "requests", Seconds: 25}, {Slide: "requests", Seconds: 30}}
	if len(cfg.Carousel.Schedule) != len(want) {
		t.Fatalf("expected %d steps, got %+v", len(want), cfg.Carousel.Schedule)
	}
	for i := range want {
		if cfg.Carousel.Schedule[i] != want[i] {
			t.Fatalf("step %d: got %+v, want %+v", i, cfg.Carousel.Schedule[i], want[i])
		}
	}
}

func TestSonosConfigDefaults(t *testing.T) {
	cfg, err := ParseAndNormalizeConfig([]byte(`{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}]}`))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if cfg.Slides.Sonos == nil || *cfg.Slides.Sonos {
		t.Fatalf("sonos slide should default to off, got %+v", cfg.Slides.Sonos)
	}

	raw := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],
		"slides":{"sonos":true},
		"carousel":{"schedule":[{"slide":"Sonos","seconds":20},{"slide":"speakers","seconds":25},{"slide":"speaker","seconds":30}]}}`
	cfg, err = ParseAndNormalizeConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if !*cfg.Slides.Sonos {
		t.Fatalf("expected sonos slide enabled")
	}
	want := []CarouselScheduleStep{{Slide: "sonos", Seconds: 20}, {Slide: "sonos", Seconds: 25}}
	if len(cfg.Carousel.Schedule) != len(want) {
		t.Fatalf("expected %d steps (unknown alias dropped), got %+v", len(want), cfg.Carousel.Schedule)
	}
	for i := range want {
		if cfg.Carousel.Schedule[i] != want[i] {
			t.Fatalf("step %d: got %+v, want %+v", i, cfg.Carousel.Schedule[i], want[i])
		}
	}

	cfg, err = ParseAndNormalizeConfig([]byte(`{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],
		"slides":{"weather":false,"stocks":false,"calendar":false,"world":false,"news":false,"photos":false,"sonos":true}}`))
	if err != nil {
		t.Fatalf("ParseAndNormalizeConfig failed: %v", err)
	}
	if !*cfg.Slides.Sonos || !*cfg.Slides.Weather {
		t.Fatalf("all default slides off keeps the weather fallback and sonos on, got weather=%v sonos=%v", *cfg.Slides.Weather, *cfg.Slides.Sonos)
	}
}

func TestTidesProviderNormalization(t *testing.T) {
	cases := map[string]string{"": "stormglass", "stormglass": "stormglass", " Admiralty ": "admiralty", "ADMIRALTY": "admiralty", "worldtides": "stormglass"}
	for in, want := range cases {
		raw := `{"cities":[{"id":"a","name":"A","lat":1,"lon":2,"timezone":"UTC"}],"tides":{"provider":"` + in + `","locations":[{"id":"x","stationId":" 0587 "}]}}`
		cfg, err := ParseAndNormalizeConfig([]byte(raw))
		if err != nil {
			t.Fatalf("ParseAndNormalizeConfig(%q) failed: %v", in, err)
		}
		if cfg.Tides.Provider != want {
			t.Errorf("provider %q normalised to %q, want %q", in, cfg.Tides.Provider, want)
		}
		if cfg.Tides.Locations[0].StationID != "0587" {
			t.Errorf("stationId should be trimmed, got %q", cfg.Tides.Locations[0].StationID)
		}
	}
}
