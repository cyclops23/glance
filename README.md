# Glance

An ambient personal wall dashboard PWA designed for an **iPad mini 2 (iOS 12.5.7, Landscape 1024×768)** — and modern iPads/desktops — with a stdlib-only **Go** API backend. Host it **locally on your LAN** or **serverless on Vercel**.

> [!TIP]
> Prefer a ready-built native iPad app instead of self-hosting? If you’d rather skip the Vercel setup, GitHub forks, and config files, I also built a native iPadOS version — [Solari: Always-On Display](https://apps.apple.com/us/app/solari-always-on-display/id6839708217) — that works out of the box. Zero hosting or API keys.

## Screenshots

Captured at the iPad mini 2's 1024×768 landscape resolution (Retina 2×).

| Weather | Stocks |
|---|---|
| ![Weather dashboard: live clock, current conditions, 24-hour ribbon, 5-day forecast, air quality, and multi-city cards](docs/screenshots/weather.jpg) | ![Stocks dashboard: selected symbol chart with timeframes and a 20-card watchlist](docs/screenshots/stocks.jpg) |
| **Calendar** (demo mode) | **World** |
| ![Calendar dashboard: month grid of color-coded Work, Personal, and Family events with Chinese lunar dates and US holidays, today's agenda, and a trip countdown](docs/screenshots/calendar.jpg) | ![World dashboard: day/night map with city arcs, aurora oval, ISS orbit, earthquakes, and FX currency cards](docs/screenshots/world.jpg) |
| **Headlines** | **Photos** (demo mode) |
| ![Headlines dashboard: one column per RSS feed — Hacker News, Bay Area local news, and Chinese headlines](docs/screenshots/news.jpg) | ![Photos frame: full-bleed stock photo with capture date and location overlay](docs/screenshots/photos.jpg) |
| **Night Ambient** | |
| ![Night ambient mode: minimal analog clock with ticking second hand alongside date, current weather, and sunrise countdown](docs/screenshots/ambient.jpg) | |

---

## Quick Setup & Hosting

Glance works out of the box with live Weather, Stocks, and World data (no API keys required). Calendar, Photos, Headlines, and AI TL;DR summaries are optional and enabled via environment variables.

### 1. Choose How to Host

#### Option 1 — Host Locally (Mac / Linux / Raspberry Pi / Home LAN)

**Prerequisites:** [Node.js](https://nodejs.org/) 18+ and [Go](https://go.dev/dl/) 1.23+.

1. **Clone and install dependencies:**
   ```bash
   git clone https://github.com/hzqtc/glance.git
   cd glance
   npm install
   ```

2. **(Optional) Configure personal feeds & PIN:**
   Create a `.env.local` file in the project root (gitignored). See [Environment Variables](#environment-variables) below for all options. If `GLANCE_PASSCODE` is omitted locally, Glance opens directly without a PIN screen.
   ```bash
   cat <<'EOF' > .env.local
   # Optional: leave unset for open local access
   # GLANCE_PASSCODE=1234
   # GLANCE_SESSION_SECRET=$(openssl rand -hex 32)

   # Optional personal feeds
   # CALENDAR_ICS_URLS=https://...
   # PHOTOS_ALBUM_URLS=https://photos.app.goo.gl/...
   # NEWS_FEEDS=[{"name":"Hacker News","url":"https://news.ycombinator.com/rss"}]
   # GEMINI_API_KEY=...
   EOF
   ```

3. **Start the backend API and frontend in two terminals:**
   - **For daily wall-display use (recommended for iPad mini 2 / Safari 12 over LAN):**
     ```bash
     # Terminal 1 — Go API (http://127.0.0.1:8080/api/*)
     npm run dev:api

     # Terminal 2 — Safari 12-compatible production build served on your LAN (port 4173)
     npm run build && npm run preview
     ```
     Open `http://<your-computer-lan-ip>:4173` on your iPad (or `http://localhost:4173` on the same machine). Vite automatically proxies `/api/*` to the Go server on `127.0.0.1:8080`.

   - **For active development with live reload (Mac / modern browsers):**
     ```bash
     # Terminal 1 — Go API (reads config/dashboard.config.json live on every request)
     npm run dev:api

     # Terminal 2 — Vite dev server with HMR (port 5173)
     npm run dev
     ```
     Open `http://localhost:5173`.

---

#### Option 2 — Host on Vercel (Recommended for 24/7 Cloud Hosting)

Vercel builds the frontend and deploys every Go handler in `api/` as a serverless function automatically using [`vercel.json`](./vercel.json) and [`go.mod`](./go.mod).

**A. GitHub Auto-Deploy (easiest):**
1. Fork or push this repository to your GitHub account.
2. Go to [vercel.com/new](https://vercel.com/new) and import the repository.
3. Under **Environment Variables**, add the two required auth variables:
   - `GLANCE_PASSCODE` — your 4-digit PIN (e.g. `1234`)
   - `GLANCE_SESSION_SECRET` — a random 32+ character string (generate with `openssl rand -hex 32`)
   > Vercel fails closed if either variable is missing so your private feeds are never exposed accidentally.
4. *(Optional)* Add `CALENDAR_ICS_URLS`, `PHOTOS_ALBUM_URLS`, `NEWS_FEEDS`, and `GEMINI_API_KEY` (see [Environment Variables](#environment-variables)).
5. Click **Deploy**. Any future commits (such as edits to `config/dashboard.config.json`) auto-deploy and reload on your wall-mounted iPad automatically.

**B. Vercel CLI:**
```bash
npx vercel login
npx vercel link
# Add required env vars (repeat for any optional ones)
npx vercel env add GLANCE_PASSCODE production
npx vercel env add GLANCE_SESSION_SECRET production
# Deploy
npx vercel --prod
```

> **Vercel Go layout note:** Vercel turns every `.go` file in `api/` into an independent serverless function, so every file in `api/` must export an HTTP handler. Shared Go helpers live in packages outside `api/` (like `auth/` and `config/`).

---

### 2. Environment Variables

Set these in `.env.local` (for local hosting) or **Project Settings → Environment Variables** (for Vercel):

| Variable | Required | Description |
|---|---|---|
| `GLANCE_PASSCODE` | Vercel only | 4-digit PIN to unlock the dashboard. Optional locally (unset = open access). |
| `GLANCE_SESSION_SECRET` | Vercel only | Random 32+ char secret (`openssl rand -hex 32`) for HMAC-SHA256 signing of the 1-year `HttpOnly` session cookie. Rotating either the PIN or secret logs out all devices. |
| `CALENDAR_ICS_URLS` | Optional | Private `.ics` / `webcal://` calendar URL(s). Accepts a single URL, comma/newline-separated URLs, or a color-coded JSON array: `[{"name":"Personal","color":"#38bdf8","url":"https://..."}]`. Alias: `CALENDAR_ICS_URL`. |
| `PHOTOS_ALBUM_URLS` | Optional | One or more Google Photos link-shared album URLs (comma/newline-separated or JSON array). Alias: `PHOTOS_ALBUM_URL`. |
| `NEWS_FEEDS` | Optional | JSON array of up to 4 RSS/Atom feeds (one column each), e.g. `[{"name":"Hacker News","url":"https://news.ycombinator.com/rss"}]`. |
| `STORMGLASS_API_KEY` | Optional | Key from [Stormglass](https://dashboard.stormglass.io/register) for the Tides slide (high/low tide times for today and tomorrow, plus the highest daylight high tide for each of the 7 days starting today). Env var only: never put it in `dashboard.config.json`, which is sent to the browser. To turn the slide on, set `slides.tides` to `true`, list coastal points in `tides.locations`, add `{ "slide": "tides", "seconds": 15 }` to `carousel.schedule` if you use a custom schedule, and set `tides.heightUnit` to `m`, `ft` or `ft-in` (feet and inches) to choose how heights are shown (default `auto`: feet when units is F, metres otherwise), and set `tides.datum` (`MSL` by default, or `LAT`, `MLLW`, `MLW`, `MHW`, `MHHW`, `HAT`) to choose the reference level for heights (`LAT` or `MLLW` give tide-table style heights where low water is near zero). Stormglass picks the station nearest to each location's coordinates; the slide footer names that station and its distance. Each row's sun or moon icon and each day's sunrise and sunset are calculated from the coordinates, with no extra requests; each location costs one request per day, and the server never makes more than 5 Stormglass requests per UTC day (the count is kept in `glance-tides-budget.json`, and the latest tide data in `glance-tides-cache.json`, both in the temp directory; mount `/tmp` as a volume in Docker so rebuilds reuse them, and the slide keeps showing the stored tides if the limit is reached). |
| `ADMIRALTY_API_KEY` | Optional | Subscription key for the [UK Admiralty Tidal API](https://developer.admiralty.co.uk/) (free Discovery tier), used when `tides.provider` is `"admiralty"`. Env var only, like the Stormglass key. Each tides location then needs a `stationId` (the Admiralty station number) instead of relying on coordinates, and heights are metres above chart datum (so `tides.datum` is ignored). The Discovery tier returns seven days of high and low water, so the last day of the 7-day outlook shows "no data". Stormglass stays the default provider and picks the station nearest to the coordinates, which can be a long way off for sheltered spots such as sea loughs. |
| `JELLYSEERR_URL` | Optional | Base URL of your [Jellyseerr](https://github.com/seerr-team/seerr) (or Overseerr) server for the Requests slide, e.g. `https://jelly.example.com` or `http://192.168.1.20:5055`. Must be a plain `http`/`https` URL without credentials or a query string. |
| `JELLYSEERR_API_KEY` | Optional | Jellyseerr API key (**Settings → General → API Key**). Used only by the Glance server, sent only in the `X-Api-Key` header, never logged and never returned to the browser. See [Requests slide](#requests-slide-jellyseerr). |
| `SONOS_SPEAKERS` | Optional | Speakers for the Sonos slide as comma separated `Name=IP` pairs, e.g. `Kitchen=192.168.1.20,Living Room=192.168.1.21`. Up to 16 speakers, names 1–40 characters, and only private or loopback IPv4/IPv6 addresses (no hostnames). Env var only: never put speaker addresses in `dashboard.config.json`. See [Sonos slide](#sonos-slide). |
| `GEMINI_API_KEY` | Optional | Free key from [Google AI Studio](https://aistudio.google.com/apikey) to enable 2–3 sentence AI TL;DR summaries in the Headlines popover. |
| `GEMINI_MODEL` | Optional | Override the Gemini model used by `/api/summary` (default: `gemini-flash-lite-latest`). |

<details>
<summary>Example <code>NEWS_FEEDS</code> &amp; useful RSS URLs</summary>

```env
NEWS_FEEDS=[{"name":"Hacker News","url":"https://news.ycombinator.com/rss"},{"name":"Bay Area","url":"https://www.sfgate.com/bayarea/feed/Bay-Area-News-429.php"},{"name":"中国要闻","url":"https://www.chinanews.com.cn/rss/importnews.xml"}]
```

- **Local news for any city:** `https://news.google.com/rss/headlines/section/geo/<City>%2C%20<Region>?hl=en-US&gl=US&ceid=US:en`
- **Chinese-language feeds:** 中新网 要闻 (`chinanews.com.cn/rss/importnews.xml`) or 滚动 (`…/scroll-news.xml`), 纽约时报中文网 (`cn.nytimes.com/rss/`), DW 中文 (`rss.dw.com/rdf/rss-chi-all`), RFI 中文 (`rfi.fr/cn/rss`), 人民网 时政 (`people.com.cn/rss/politics.xml`).

</details>

#### Requests slide (Jellyseerr)

The opt-in Requests slide lets anyone at the wall search for a movie or TV show, press **Request** to send it to Jellyseerr (TV shows request all seasons), and see the 12 most recent requests with who asked, their status and how long ago. To turn it on:

1. Set `JELLYSEERR_URL` and `JELLYSEERR_API_KEY` in the server environment. Never put either value in `dashboard.config.json`: that file is sent to the browser by `/api/weather`.
2. Set `"slides": { "requests": true }` (default `false`; the API also reports the slide as not configured while this is off).
3. If you use a custom `carousel.schedule`, add `{ "slide": "requests", "seconds": 20 }` (aliases `request` and `jellyseerr`).

For Docker or Compose, keep the values in an env file that is not committed:

```yaml
# docker-compose.yml
services:
  glance:
    build: .
    env_file: .env   # JELLYSEERR_URL=https://jelly.example.com and JELLYSEERR_API_KEY=...
```

While the search box has focus or text, auto-rotate is held on the slide; an untouched search clears itself after `idleResetSeconds` and rotation resumes after the usual `carousel.manualPauseSeconds`.

**Security notes:** the Jellyseerr key stays on the server, and the browser can never choose an upstream URL. All `/api/requests` routes need the PIN session; creating a request needs a JSON body (4 KB max) with only `mediaType` (`movie` or `tv`) and a positive integer `mediaId`, nothing else is forwarded, and the server allows at most 10 new requests and 60 uncached searches per minute (per server instance). Error messages are short and never contain the URL, the key or the upstream reply. Posters are proxied: the browser loads `/api/requests?action=poster&path=...`, which only accepts TMDB poster paths like `/abc123XYZ0.jpg`, so the viewer's IP is never sent to `image.tmdb.org`; the server fetches posters with a client that refuses private and loopback addresses. `/api/requests` is excluded from the service worker cache.

#### Sonos slide

The opt-in Sonos slide shows one card per speaker with album art, title and artist, play/pause, previous, next, mute and a volume slider. The **Play** button on a card opens your Sonos Favorites and Sonos Playlists; tap one to start it on that speaker. It talks to the speakers directly over the local network (UPnP on port 1400, the same services on S1 and S2 speakers), with no cloud API and no Sonos account. To turn it on:

1. Give each speaker a fixed address (a DHCP reservation in your router), then set `SONOS_SPEAKERS=Kitchen=192.168.1.20,Living Room=192.168.1.21` in the server environment.
2. Set `"slides": { "sonos": true }` (default `false`).
3. If you use a custom `carousel.schedule`, add `{ "slide": "sonos", "seconds": 20 }` (alias `speakers`).

The Glance server must be on the same LAN as the speakers, so the slide only works when you host Glance yourself (devserver or Docker); it cannot work on Vercel. Every speaker is shown on its own: grouping is not supported, and commands go to the speaker you tap. The list shows what you have saved in the Sonos app (add a favorite with **Add to Sonos Favorites**, or save a queue as a playlist); there is no search. Some services (DRM or app-only content) refuse to start from outside the Sonos app, in which case the list shows "This favorite can't be started from here". Opening the list holds auto-rotate on the slide until it is closed.

**Security notes:** all `/api/sonos` routes need the PIN session. The browser only ever sends a speaker name from the configured list and, for favorites, an opaque id the server issued; it can never send an address, URL, URI or metadata. Commands are a JSON body (4 KB max, unknown fields rejected) with `speaker`, `command` (`play`, `pause`, `next`, `previous`, `volume` with an integer 0–100, `mute` with `true`/`false`, or `play-item` with `itemId`), limited to 60 per minute per server instance. State is cached for about 2 seconds and favorites for 60 seconds so several screens do not hammer the speakers; each speaker gets 3 seconds and an unreachable one is shown as not responding without failing the others. Album art is proxied: only the art paths the speaker itself reported (`/getaa`, `/img/`, `/i/`) are fetched, redirects are refused, only JPEG, PNG, GIF and WebP up to 2 MB are returned, and error messages never contain speaker addresses. `/api/sonos` is excluded from the service worker cache.

---

### 3. Customize `config/dashboard.config.json`

Edit [`config/dashboard.config.json`](./config/dashboard.config.json) to set your Home city (first in `cities`), additional world cities, units (`"F"` or `"C"`), clock format (`"12h"` or `"24h"`), night dimming/ambient hours, carousel schedule, stock watchlist, and Photos frame holiday themes:

```json
{
  "units": "F",
  "timeFormat": "12h",
  "idleResetSeconds": 60,
  "nightMode": { "enabled": true, "startHour": 23, "endHour": 7, "dimOpacity": 0.55 },
  "ambient": { "enabled": true, "resumeAfterSeconds": 60 },
  "photos": {
    "slideIntervalSeconds": 15,
    "holidayThemes": {
      "lunar-new-year": { "enabled": true, "start": "lunar-12-23", "end": "lunar-01-07" },
      "halloween": { "enabled": true, "start": "10-17", "end": "10-31" },
      "christmas": { "enabled": true, "start": "thanksgiving+4d", "end": "12-26" }
    }
  },
  "cities": [
    { "id": "sunnyvale", "name": "Sunnyvale", "region": "CA", "lat": 37.3688, "lon": -122.0363, "timezone": "America/Los_Angeles" },
    { "id": "paris", "name": "Paris", "region": "France", "lat": 48.8566, "lon": 2.3522, "timezone": "Europe/Paris" },
    { "id": "shanghai", "name": "Shanghai", "region": "China", "lat": 31.2304, "lon": 121.4737, "timezone": "Asia/Shanghai" },
    { "id": "tokyo", "name": "Tokyo", "region": "Japan", "lat": 35.6762, "lon": 139.6503, "timezone": "Asia/Tokyo" }
  ],
  "stocks": {
    "defaultRange": "1d",
    "symbols": [
      { "symbol": "GOOG", "label": "GOOG", "name": "Alphabet", "format": "currency" },
      { "symbol": "NVDA", "label": "NVDA", "name": "NVIDIA", "format": "currency" },
      { "symbol": "^GSPC", "label": "S&P 500", "name": "S&P 500 Index", "format": "points" },
      { "symbol": "^TNX", "label": "10Y Bond", "name": "US 10Y Treasury Yield", "format": "yield" }
    ]
  }
}
```

Each of the 15 built-in US & Chinese holiday themes under `photos.holidayThemes` (`lunar-new-year`, `lantern`, `dragon-boat`, `qixi`, `mid-autumn`, `new-year`, `valentines`, `st-patricks`, `easter`, `mothers-day`, `fathers-day`, `independence`, `halloween`, `thanksgiving`, `christmas`) can be toggled with `"enabled": true/false` and given custom `start`/`end` dates using `"MM-DD"`, `"YYYY-MM-DD"`, `"lunar-MM-DD"`, or floating holiday anchors like `"easter-7d"`, `"mothers-day-3d"`, `"fathers-day-3d"`, or `"thanksgiving+4d"`.

---

### 4. Wall-Mounted iPad Setup

1. Open your Vercel `https://...` URL (or local `http://<lan-ip>:4173`) in **Safari** on the iPad.
2. Tap **Share → Add to Home Screen** and launch **Glance** from the Home Screen for full-screen PWA mode.
3. On an older **iPad mini 2**, tap the top-center **Motion** icon once to switch to **Static** sky mode (saved per device so the A7 stays cool 24/7).
4. Set **Settings → Display & Brightness → Auto-Lock → Never** (and optionally enable **Do Not Disturb** or **Guided Access**).

---

## Features

- **One-Time 4-Digit PIN Gate:** Server-side verification via `GLANCE_PASSCODE` + `GLANCE_SESSION_SECRET` issuing a 1-year HMAC-SHA256 `HttpOnly` cookie, protecting all `/api/*` endpoints.
- **Vertical Auto-Rotating Carousel (Weather ↕ Stocks ↕ Calendar ↕ World ↕ Headlines ↕ Photos):** Cycles via `carousel.schedule` (default interleaves 60s of Photos between each dashboard) or `carousel.intervalSeconds` (15s). Pauses for `carousel.manualPauseSeconds` (60s) on manual swipe, right-side rail tap, or `↑`/`↓`.
- **Weather Dashboard (Slide 1):** Solar-elevation atmospheric sky canvas + vector SVG Moon phase, adaptive Day/Twilight/Night themes, 24-hour scrollable ribbon, 5-day forecast with Low→High range bars, US AQI / UV / Sunrise-Sunset, and tappable multi-city cards.
- **Stocks Dashboard (Slide 2):** Selected symbol hero with interactive scrubbable SVG area chart across 9 timeframes (`1D`–`ALL`), `$`/`%`/Market Cap card metric switcher, 20-card 4×5 watchlist grid, and smart market-hours polling (2m open / 15m closed).
- **Calendar Dashboard (Slide 3):** Swipeable Monday–Sunday month grid with Chinese lunar dates (1900–2100), built-in US Holidays, month/year nav, next-trip countdown pill, scrollable day agenda with `"NOW"` badges, and private `.ics` sync.
- **World Dashboard (Slide 4):** Equirectangular day/night map centered on Home with tappable **Sun** (subsolar coords, declination, Home sunrise–sunset), **Moon** (phase, illumination, sublunar coords, lunar day, tide regime), **Aurora ovals** (NOAA SWPC Kp-scaled width & color depth), **ISS** live orbit & footprint, **USGS M4.5+ earthquakes**, **active tropical cyclones** (NHC + GDACS), and city-derived **FX currency cards** (or custom `world.fxPairs`).
- **Headlines Dashboard (Slide 5):** Up to 4 RSS/Atom feeds in equal columns; tap any item for a summary, QR code to open on your phone, and optional Gemini AI TL;DR.
- **Requests (opt-in):** Search Jellyseerr for movies and TV shows, request them from the wall, and see recent requests with status; posters are proxied through the Glance server.
- **Sonos (opt-in):** Control S1 and S2 speakers on your LAN (play/pause, skip, volume, mute) and start Sonos Favorites or playlists, with no cloud account.
- **Photos Frame (Slide 6):** Full-bleed aspect-ratio-aware smart collages from Google Photos shared albums with EXIF date/location overlay, seasonal US & Chinese holiday ornaments, and tap/swipe navigation.
- **Night Ambient Mode:** During `nightMode` hours (11 PM–7 AM default), shows a dimmed analog clock with ticking second hand, date, Home weather, and sunrise countdown with subtle anti-burn-in pixel drift; pauses background timers and canvas animation until tapped.
- **24/7 iPad mini 2 (iOS 12) Stability:** Preact + Vite classic ES5 Safari 12 bundle (~127 KB gzipped + ~21 KB polyfills, no `<script type="module">` traps), offline `localStorage`/Service Worker resilience, auto-reload on new deployments, and a silent daily 3:30 AM reload.

---

## Preview & Demo Modes

Append `?demo=<mode>` to the URL to preview states immediately:
- **Weather & sky:** `?demo=night`, `?demo=day`, `?demo=sunset`, `?demo=rain`, `?demo=snow`, `?demo=storm`, `?demo=fog`, `?demo=cloudy`, `?demo=wind`
- **Night ambient:** `?demo=ambient` (shows the night ambient clock at any hour)
- **Calendar:** `?demo=calendar` (serves 3 generated sample calendars — Work, Personal, Family — with recurring events and a trip countdown through the real `.ics` pipeline)
- **Photos:** `?demo=photos` (uses 15 bundled stock photos from [`public/demo/photos/`](./public/demo/photos/); see [CREDITS](./public/demo/photos/CREDITS.md))
- **Holiday ornaments:** `?holiday=<id>` (e.g. `?holiday=christmas`, `?holiday=lunar-new-year`) previews any theme immediately; `?holiday=off` hides ornaments.

---

## Architecture

- **Frontend (`src/`):** Preact + TypeScript + Safari 12-safe CSS + 2D `<canvas>` weather backdrop and vector SVG charts/maps.
- **Shared Config (`config/`):** Embeds `config/dashboard.config.json` via `//go:embed` for Vercel while supporting live-from-disk overrides in local dev.
- **Go API (`api/` & `auth/`):** Stdlib-only handlers for `/api/auth`, `/api/weather`, `/api/stocks`, `/api/calendar`, `/api/photos`, `/api/world`, `/api/news`, `/api/tides`, `/api/requests`, `/api/sonos`, and `/api/summary`. On Vercel `api/requests.go` only serves `/api/requests`, so the Requests slide uses `?action=search|poster|recent` (the devserver also accepts `/api/requests/search` etc.). `/api/sonos` uses the same style (`?action=state|art|favorites|control`).
- **Local Dev Server (`cmd/devserver/main.go`):** Mounts all `/api/*` handlers on `127.0.0.1:8080`, loads `.env.local`/`.env`, and reads `config/dashboard.config.json` live from disk.

## Tests, Build & Screenshots

```bash
npm run test:api     # Go unit tests
npm run build        # TypeScript check + Vite Safari 12 production build
npm run screenshots  # Refresh docs/screenshots/*.jpg using local servers + headless Chrome
```
