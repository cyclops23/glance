package config

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
)

// MaxTideLocations caps tide points because each one costs a Stormglass request per day.
const MaxTideLocations = 4

//go:embed dashboard.config.json
var embeddedConfigJSON []byte

var (
	embeddedOnce    sync.Once
	embeddedCfg     DashboardConfig
	embeddedVersion string
	embeddedErr     error
)

type NightModeConfig struct {
	Enabled    bool    `json:"enabled"`
	StartHour  int     `json:"startHour"`
	EndHour    int     `json:"endHour"`
	DimOpacity float64 `json:"dimOpacity"`
}

// AmbientConfig controls the night ambient screen (large clock, weather, time
// to sunrise), shown during nightMode hours. A tap wakes the dashboards; after
// ResumeAfterSeconds without activity the ambient screen returns.
type AmbientConfig struct {
	Enabled            *bool `json:"enabled"` // default true when omitted
	ResumeAfterSeconds int   `json:"resumeAfterSeconds"`
}

type RefreshConfig struct {
	PollMinutes     int `json:"pollMinutes"`
	DailyReloadHour int `json:"dailyReloadHour"`
}

type SlidesConfig struct {
	Weather  *bool `json:"weather"`
	Stocks   *bool `json:"stocks"`
	Calendar *bool `json:"calendar"`
	World    *bool `json:"world"`
	News     *bool `json:"news"`
	Photos   *bool `json:"photos"`
	Tides    *bool `json:"tides"`    // opt-in: defaults to false when omitted
	Requests *bool `json:"requests"` // opt-in: defaults to false when omitted
}

type CarouselScheduleStep struct {
	Slide   string `json:"slide"`
	Seconds int    `json:"seconds"`
}

type CarouselConfig struct {
	AutoRotate         bool                   `json:"autoRotate"`
	IntervalSeconds    int                    `json:"intervalSeconds"`
	ManualPauseSeconds int                    `json:"manualPauseSeconds"`
	Schedule           []CarouselScheduleStep `json:"schedule,omitempty"`
}

type HolidayThemeConfig struct {
	Enabled *bool  `json:"enabled"`
	Start   string `json:"start,omitempty"`
	End     string `json:"end,omitempty"`
}

type PhotosConfig struct {
	SlideIntervalSeconds int                           `json:"slideIntervalSeconds"`
	HolidayThemes        map[string]HolidayThemeConfig `json:"holidayThemes,omitempty"`
}

type CalendarConfig struct {
	TripCountdownDays    int   `json:"tripCountdownDays"`
	HolidayCountdownDays int   `json:"holidayCountdownDays"`
	ShowLunar            *bool `json:"showLunar"` // Chinese lunar dates and solar terms on the calendar and moon popover; default true when omitted
}

type FXPairConfig struct {
	Symbol string `json:"symbol"`
	Base   string `json:"base"`
	Quote  string `json:"quote"`
	Label  string `json:"label"`
}

type WorldConfig struct {
	// HomeCurrency is the base ISO 4217 currency code (e.g. "USD"). Defaults to
	// the Home city's timezone currency or "USD" when omitted.
	HomeCurrency string `json:"homeCurrency,omitempty"`
	// Currencies is the ordered list of target ISO 4217 currency codes to display
	// against HomeCurrency (e.g. ["EUR", "CNY", "JPY", "GBP", "SGD", "AUD"]).
	Currencies []string `json:"currencies,omitempty"`
	// FXPairs is populated from Currencies/HomeCurrency (or explicitly overridden).
	FXPairs []FXPairConfig `json:"fxPairs"`
}

type CityConfig struct {
	ID string `json:"id"`
	// StationID is the Admiralty tide station to use for a tides location (provider "admiralty").
	StationID string  `json:"stationId,omitempty"`
	Name      string  `json:"name"`
	Region    string  `json:"region"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Timezone  string  `json:"timezone"`
}

// TidesConfig lists the coastal points shown on the tides slide. The Stormglass
// API key is never configured here: it comes from STORMGLASS_API_KEY, because
// /api/weather echoes this config to the browser.
type TidesConfig struct {
	Locations []CityConfig `json:"locations"`
	// Provider is the tide data source: "stormglass" (default) or "admiralty" (UK Admiralty Tidal API).
	Provider string `json:"provider"`
	// Datum is the reference level for tide heights: MSL (default), LAT, MLLW, MLW, MHW, MHHW or HAT.
	Datum string `json:"datum"`
	// HeightUnit is "auto" (feet when units is F, else metres), "m", "ft" or "ft-in" (feet and inches).
	HeightUnit string `json:"heightUnit"`
}

// RequestsConfig points the requests slide at the Jellyseerr site shown in an
// iframe. The URL is public and is echoed to the browser.
type RequestsConfig struct {
	URL string `json:"url"`
}

type StockSymbolConfig struct {
	Symbol string `json:"symbol"`
	Label  string `json:"label"`
	Name   string `json:"name"`
	Format string `json:"format"` // "currency" | "points" | "yield"
}

type StocksConfig struct {
	DefaultRange string              `json:"defaultRange"`
	Symbols      []StockSymbolConfig `json:"symbols"`
}

type DashboardConfig struct {
	Units            string          `json:"units"`
	TimeFormat       string          `json:"timeFormat"`
	IdleResetSeconds int             `json:"idleResetSeconds"`
	NightMode        NightModeConfig `json:"nightMode"`
	Ambient          AmbientConfig   `json:"ambient"`
	Refresh          RefreshConfig   `json:"refresh"`
	Slides           SlidesConfig    `json:"slides"`
	Carousel         CarouselConfig  `json:"carousel"`
	Calendar         CalendarConfig  `json:"calendar"`
	Photos           PhotosConfig    `json:"photos"`
	World            WorldConfig     `json:"world"`
	Cities           []CityConfig    `json:"cities"`
	Stocks           StocksConfig    `json:"stocks"`
	Tides            TidesConfig     `json:"tides"`
	Requests         RequestsConfig  `json:"requests"`
}

// LoadNormalizedConfig returns the normalized dashboard config and version hash,
// caching the immutable embedded production config while hot-reloading disk dev configs.
func LoadNormalizedConfig() (DashboardConfig, string, bool, error) {
	if devPath := strings.TrimSpace(os.Getenv("GLANCE_DEV_CONFIG_PATH")); devPath != "" {
		raw, err := os.ReadFile(devPath)
		if err != nil {
			return DashboardConfig{}, "", true, err
		}
		cfg, err := ParseAndNormalizeConfig(raw)
		if err != nil {
			return DashboardConfig{}, "", true, err
		}
		return cfg, ComputeVersion(raw), true, nil
	}
	embeddedOnce.Do(func() {
		embeddedCfg, embeddedErr = ParseAndNormalizeConfig(embeddedConfigJSON)
		if embeddedErr == nil {
			embeddedVersion = ComputeVersion(embeddedConfigJSON)
		}
	})
	return embeddedCfg, embeddedVersion, false, embeddedErr
}

func ParseAndNormalizeConfig(raw []byte) (DashboardConfig, error) {
	var cfg DashboardConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	if len(cfg.Cities) == 0 {
		return cfg, fmt.Errorf("config must contain at least one city")
	}

	upperUnits := strings.ToUpper(strings.TrimSpace(cfg.Units))
	if upperUnits != "C" && upperUnits != "F" {
		upperUnits = "F"
	}
	cfg.Units = upperUnits

	if cfg.TimeFormat != "24h" {
		cfg.TimeFormat = "12h"
	}
	if cfg.IdleResetSeconds < 5 {
		cfg.IdleResetSeconds = 60
	}
	if cfg.Refresh.PollMinutes < 1 {
		cfg.Refresh.PollMinutes = 10
	}
	if cfg.Carousel.IntervalSeconds < 5 {
		cfg.Carousel.IntervalSeconds = 15
	}
	if cfg.Carousel.ManualPauseSeconds < 0 {
		cfg.Carousel.ManualPauseSeconds = 300
	}
	cfg.Carousel.Schedule = normalizeCarouselSchedule(cfg.Carousel.Schedule, cfg.Carousel.IntervalSeconds)
	if cfg.Photos.SlideIntervalSeconds < 3 {
		cfg.Photos.SlideIntervalSeconds = 15
	}
	if len(cfg.Photos.HolidayThemes) > 0 {
		normalizedThemes := make(map[string]HolidayThemeConfig, len(cfg.Photos.HolidayThemes))
		for rawID, theme := range cfg.Photos.HolidayThemes {
			id := strings.ToLower(strings.TrimSpace(rawID))
			if id == "" {
				continue
			}
			enabled := true
			if theme.Enabled != nil {
				enabled = *theme.Enabled
			}
			normalizedThemes[id] = HolidayThemeConfig{
				Enabled: &enabled,
				Start:   strings.TrimSpace(theme.Start),
				End:     strings.TrimSpace(theme.End),
			}
		}
		cfg.Photos.HolidayThemes = normalizedThemes
	}
	cfg.World.HomeCurrency = strings.ToUpper(strings.TrimSpace(cfg.World.HomeCurrency))
	cfg.World.FXPairs = normalizeFXPairs(cfg.World, cfg.Cities)
	if cfg.Ambient.Enabled == nil {
		enabled := true
		cfg.Ambient.Enabled = &enabled
	}
	if cfg.Ambient.ResumeAfterSeconds < 10 {
		cfg.Ambient.ResumeAfterSeconds = 60
	}
	if cfg.NightMode.DimOpacity <= 0 || cfg.NightMode.DimOpacity > 0.9 {
		cfg.NightMode.DimOpacity = 0.55
	}
	if cfg.Calendar.TripCountdownDays <= 0 {
		cfg.Calendar.TripCountdownDays = 90
	}
	if cfg.Calendar.HolidayCountdownDays <= 0 {
		cfg.Calendar.HolidayCountdownDays = 28
	}
	defaultTrue := func(b *bool) *bool {
		if b != nil {
			return b
		}
		v := true
		return &v
	}
	cfg.Calendar.ShowLunar = defaultTrue(cfg.Calendar.ShowLunar)
	cfg.Slides.Weather = defaultTrue(cfg.Slides.Weather)
	cfg.Slides.Stocks = defaultTrue(cfg.Slides.Stocks)
	cfg.Slides.Calendar = defaultTrue(cfg.Slides.Calendar)
	cfg.Slides.World = defaultTrue(cfg.Slides.World)
	cfg.Slides.News = defaultTrue(cfg.Slides.News)
	cfg.Slides.Photos = defaultTrue(cfg.Slides.Photos)
	if !*cfg.Slides.Weather && !*cfg.Slides.Stocks && !*cfg.Slides.Calendar &&
		!*cfg.Slides.World && !*cfg.Slides.News && !*cfg.Slides.Photos {
		v := true
		cfg.Slides.Weather = &v
	}
	if cfg.Slides.Tides == nil {
		v := false
		cfg.Slides.Tides = &v
	}
	if cfg.Slides.Requests == nil {
		v := false
		cfg.Slides.Requests = &v
	}
	cfg.Requests.URL = normalizeRequestsURL(cfg.Requests.URL)
	cfg.Tides.HeightUnit = normalizeTideHeightUnit(cfg.Tides.HeightUnit)
	cfg.Tides.Datum = normalizeTideDatum(cfg.Tides.Datum)
	cfg.Tides.Provider = normalizeTideProvider(cfg.Tides.Provider)
	for i := range cfg.Tides.Locations {
		cfg.Tides.Locations[i].StationID = strings.TrimSpace(cfg.Tides.Locations[i].StationID)
	}
	if len(cfg.Tides.Locations) > MaxTideLocations {
		cfg.Tides.Locations = cfg.Tides.Locations[:MaxTideLocations]
	}
	if strings.TrimSpace(cfg.Stocks.DefaultRange) == "" {
		cfg.Stocks.DefaultRange = "1d"
	}
	for i := range cfg.Stocks.Symbols {
		if strings.TrimSpace(cfg.Stocks.Symbols[i].Label) == "" {
			cfg.Stocks.Symbols[i].Label = cfg.Stocks.Symbols[i].Symbol
		}
		if cfg.Stocks.Symbols[i].Format == "" {
			cfg.Stocks.Symbols[i].Format = "currency"
		}
	}
	return cfg, nil
}

// normalizeRequestsURL trims the URL and keeps it only when it is an absolute http or https URL.
func normalizeRequestsURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return trimmed
}

func normalizeTideProvider(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "admiralty") {
		return "admiralty"
	}
	return "stormglass"
}

func normalizeTideDatum(raw string) string {
	switch d := strings.ToUpper(strings.TrimSpace(raw)); d {
	case "LAT", "MLLW", "MLW", "MSL", "MHW", "MHHW", "HAT":
		return d
	default:
		return "MSL"
	}
}

func normalizeTideHeightUnit(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "m":
		return "m"
	case "ft":
		return "ft"
	case "ft-in", "ftin", "ft/in":
		return "ft-in"
	default:
		return "auto"
	}
}

func normalizeCarouselSchedule(raw []CarouselScheduleStep, fallbackSeconds int) []CarouselScheduleStep {
	normalized := make([]CarouselScheduleStep, 0, len(raw))
	for _, step := range raw {
		slide := normalizeCarouselSlideName(step.Slide)
		if slide == "" {
			continue
		}
		sec := step.Seconds
		if sec < 5 {
			sec = fallbackSeconds
		}
		normalized = append(normalized, CarouselScheduleStep{
			Slide:   slide,
			Seconds: sec,
		})
	}
	if len(normalized) == 0 {
		return []CarouselScheduleStep{
			{Slide: "photos", Seconds: 60},
			{Slide: "weather", Seconds: 15},
			{Slide: "photos", Seconds: 60},
			{Slide: "stocks", Seconds: 15},
			{Slide: "photos", Seconds: 60},
			{Slide: "calendar", Seconds: 15},
			{Slide: "photos", Seconds: 60},
			{Slide: "world", Seconds: 15},
			{Slide: "photos", Seconds: 60},
			{Slide: "news", Seconds: 30},
		}
	}
	return normalized
}

func normalizeCarouselSlideName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "weather":
		return "weather"
	case "stock", "stocks":
		return "stocks"
	case "calendar":
		return "calendar"
	case "photo", "photos":
		return "photos"
	case "world", "map":
		return "world"
	case "news", "headlines":
		return "news"
	case "tide", "tides":
		return "tides"
	case "request", "requests", "jellyseerr":
		return "requests"
	default:
		return ""
	}
}

// normalizeFXPairs builds FX pairs from explicit fxPairs, or from
// world.homeCurrency + world.currencies, falling back to city-derived pairs.
func normalizeFXPairs(world WorldConfig, cities []CityConfig) []FXPairConfig {
	out := make([]FXPairConfig, 0, len(world.FXPairs))
	for _, p := range world.FXPairs {
		sym := strings.TrimSpace(p.Symbol)
		if sym == "" {
			continue
		}
		base := strings.ToUpper(strings.TrimSpace(p.Base))
		quote := strings.ToUpper(strings.TrimSpace(p.Quote))
		label := strings.TrimSpace(p.Label)
		if base == "" {
			base = "USD"
		}
		if quote == "" {
			quote = strings.TrimSuffix(strings.ToUpper(sym), "=X")
		}
		if label == "" {
			label = base + " / " + quote
		}
		out = append(out, FXPairConfig{
			Symbol: sym,
			Base:   base,
			Quote:  quote,
			Label:  label,
		})
	}
	if len(out) > 0 {
		return out
	}

	if len(world.Currencies) > 0 {
		base := strings.ToUpper(strings.TrimSpace(world.HomeCurrency))
		if base == "" && len(cities) > 0 {
			base = CurrencyForTimezone(cities[0].Timezone)
		}
		if base == "" {
			base = "USD"
		}
		seen := map[string]bool{base: true}
		pairs := make([]FXPairConfig, 0, len(world.Currencies))
		for _, rawCur := range world.Currencies {
			quote := strings.ToUpper(strings.TrimSpace(rawCur))
			if quote == "" || seen[quote] {
				continue
			}
			seen[quote] = true
			symbol := quote + "=X"
			if base != "USD" {
				symbol = base + quote + "=X"
			}
			pairs = append(pairs, FXPairConfig{
				Symbol: symbol,
				Base:   base,
				Quote:  quote,
				Label:  base + " / " + quote,
			})
		}
		if len(pairs) > 0 {
			return pairs
		}
	}

	return deriveFXPairs(cities)
}

func ComputeVersion(rawConfig []byte) string {
	h := sha256.New()
	h.Write(rawConfig)
	if sha := os.Getenv("VERCEL_GIT_COMMIT_SHA"); sha != "" {
		h.Write([]byte("|"))
		h.Write([]byte(sha))
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}
