export type TempUnit = 'F' | 'C';
export type TimeFormat = '12h' | '24h';

export type StockRange = '1d' | '1w' | '1m' | 'ytd' | '1y' | '2y' | '5y' | '10y' | 'all';
export type StockFormat = 'currency' | 'points' | 'yield';
export type StockCardMetric = 'abs' | 'pct' | 'mcap';

export interface NightModeConfig {
  enabled: boolean;
  startHour: number;
  endHour: number;
  dimOpacity: number;
}

interface AmbientConfig {
  enabled: boolean;
  resumeAfterSeconds: number;
}

interface RefreshConfig {
  pollMinutes: number;
  dailyReloadHour: number;
}

type CarouselSlideName = 'weather' | 'stocks' | 'calendar' | 'photos' | 'world' | 'news' | 'tides' | 'requests' | 'sonos';

interface SlidesConfig {
  weather?: boolean;
  stocks?: boolean;
  calendar?: boolean;
  world?: boolean;
  news?: boolean;
  photos?: boolean;
  tides?: boolean;
  requests?: boolean;
  sonos?: boolean;
}

export interface CarouselScheduleStep {
  slide: CarouselSlideName | 'stock' | 'photo' | 'map' | 'headlines' | 'tide' | 'request' | 'jellyseerr' | 'speakers';
  seconds: number;
}

interface CarouselConfig {
  autoRotate: boolean;
  intervalSeconds: number;
  manualPauseSeconds: number;
  schedule?: CarouselScheduleStep[];
}

export interface HolidayThemeConfig {
  enabled?: boolean;
  start?: string;
  end?: string;
}

interface PhotosConfig {
  slideIntervalSeconds: number;
  holidayThemes?: { [id: string]: HolidayThemeConfig };
}

interface CalendarConfig {
  tripCountdownDays?: number;
  holidayCountdownDays?: number;
  showLunar?: boolean;
}

export interface FXPairConfig {
  symbol: string;
  base: string;
  quote: string;
  label: string;
}

interface WorldConfig {
  homeCurrency?: string;
  currencies?: string[];
  fxPairs: FXPairConfig[];
}

export interface CityConfig {
  id: string;
  name: string;
  region: string;
  lat: number;
  lon: number;
  timezone: string;
}

interface StockSymbolConfig {
  symbol: string;
  label: string;
  name: string;
  format: StockFormat;
}

interface StocksConfig {
  defaultRange: StockRange;
  symbols: StockSymbolConfig[];
}

interface DashboardConfig {
  units: TempUnit;
  timeFormat: TimeFormat;
  idleResetSeconds?: number;
  nightMode: NightModeConfig;
  ambient?: AmbientConfig;
  refresh: RefreshConfig;
  slides?: SlidesConfig;
  carousel?: CarouselConfig;
  calendar?: CalendarConfig;
  photos?: PhotosConfig;
  world?: WorldConfig;
  cities: CityConfig[];
  stocks?: StocksConfig;
}

export interface HourlyForecast {
  time: string;
  tempC: number;
  weatherCode: number;
  precipProb: number;
  isDay: boolean;
}

export interface DailyForecast {
  date: string;
  weatherCode: number;
  highC: number;
  lowC: number;
  precipProbMax: number;
  precipSumMm?: number;
  uvIndexMax: number;
}

export interface CityWeather {
  cityId: string;
  utcOffsetSeconds: number;
  tempC: number;
  feelsLikeC: number;
  dewPointC?: number;
  humidity: number;
  windKmh: number;
  visibilityM?: number;
  weatherCode: number;
  isDay: boolean;
  cloudCover: number;
  highC: number;
  lowC: number;
  sunrise: string;
  sunset: string;
  precipSumMm?: number;
  sunshineSeconds?: number;
  tempDeltaYesterdayC?: number | null;
  rainNowcast?: string;
  usAqi?: number | null;
  pm25?: number | null;
  uvIndex?: number | null;
  hourly: HourlyForecast[];
  daily?: DailyForecast[];
}

export interface WeatherResponse {
  version: string;
  fetchedAt: string;
  config: DashboardConfig;
  weather: CityWeather[];
}

export interface StockPoint {
  t: number;
  v: number;
}

export interface StockQuote {
  symbol: string;
  label: string;
  name: string;
  format: StockFormat;
  price: number;
  change: number;
  changePct: number;
  marketCap?: number;
  sparkline: number[];
  unavailable?: boolean;
}

export interface StockHero {
  symbol: string;
  label: string;
  name: string;
  format: StockFormat;
  currency: string;
  exchange: string;
  marketState: string;
  marketTime?: number;
  range: StockRange;
  price: number;
  baseline: number;
  change: number;
  changePct: number;
  marketCap?: number;
  earningsTimestamp?: number;
  extendedLabel?: string;
  extendedPrice?: number;
  extendedChange?: number;
  extendedChangePct?: number;
  sessionStart?: number;
  regularStart?: number;
  regularEnd?: number;
  sessionEnd?: number;
  rangeHigh?: number;
  rangeLow?: number;
  points: StockPoint[];
}

export interface StocksResponse {
  version: string;
  fetchedAt: string;
  marketHours: boolean;
  defaultRange: StockRange;
  hero: StockHero | null;
  quotes?: StockQuote[];
}

interface CalendarMeta {
  id: string;
  name: string;
  color: string;
}

export interface CalendarEvent {
  id: string;
  calendarId: string;
  calendarName: string;
  color: string;
  title: string;
  location?: string;
  date: string; // YYYY-MM-DD
  allDay: boolean;
  startMs: number;
  endMs: number;
  startTime?: string; // HH:MM
  endTime?: string; // HH:MM
  isHoliday?: boolean;
}

export interface CalendarTrip {
  id: string;
  calendarId: string;
  calendarName: string;
  color: string;
  title: string;
  displayName: string;
  location?: string;
  startDate: string; // YYYY-MM-DD inclusive
  endDate: string; // YYYY-MM-DD inclusive
  days: number;
}

export interface CalendarResponse {
  version: string;
  fetchedAt: string;
  timezone: string;
  year: number;
  month: number;
  configured: boolean;
  calendars: CalendarMeta[];
  events: CalendarEvent[];
  upcomingTrips?: CalendarTrip[];
  warnings?: string[];
}

export interface PhotoItem {
  id: string;
  fullUrl: string;
  tileUrl: string;
  width: number;
  height: number;
  aspect: number;
  takenAt?: number;
  takenDate?: string;
  location?: string;
}

export interface PhotosResponse {
  fetchedAt: string;
  configured: boolean;
  albumCount: number;
  photoCount: number;
  photos: PhotoItem[];
  warnings?: string[];
}

export interface PhotoLocationsResponse {
  locations: { [id: string]: string };
}

export interface FXQuote {
  symbol: string;
  base: string;
  quote: string;
  label: string;
  rate: number;
  change: number;
  changePct: number;
  sparkline: number[];
  unavailable?: boolean;
}

export interface ISSOrbit {
  name: string;
  epochMs: number;
  inclinationDeg: number;
  raanDeg: number;
  eccentricity: number;
  argPerigeeDeg: number;
  meanAnomalyDeg: number;
  meanMotionRevPerDay: number;
  meanMotionDot: number;
}

export interface EarthquakeEvent {
  id: string;
  mag: number;
  place: string;
  timeMs: number;
  lat: number;
  lon: number;
  depthKm: number;
  aftershocks?: number;
}

export interface AuroraStatus {
  kp: number;
  maxKp24h: number;
  scale: string;
}

interface StormTrackPoint {
  lat: number;
  lon: number;
}

export interface TropicalStorm {
  id: string;
  name: string;
  category: string;
  windKmh: number;
  lat: number;
  lon: number;
  alertLevel: string;
  track?: StormTrackPoint[];
  forecast?: StormTrackPoint[];
}

export interface WorldResponse {
  version: string;
  fetchedAt: string;
  fx: FXQuote[];
  iss?: ISSOrbit;
  quakes?: EarthquakeEvent[];
  aurora?: AuroraStatus;
  storms?: TropicalStorm[];
}

export type WeatherKind =
  | 'clear'
  | 'partly-cloudy'
  | 'cloudy'
  | 'fog'
  | 'drizzle'
  | 'rain'
  | 'snow'
  | 'storm';

export interface NewsItem {
  title: string;
  url: string;
  source?: string; // publisher, or the link's domain
  summary?: string;
  publishedMs?: number;
}

export interface NewsFeed {
  name: string;
  url: string;
  items: NewsItem[];
  error?: string;
}

export interface NewsResponse {
  fetchedAt: string;
  date: string; // YYYY-MM-DD in the Home city's timezone
  configured: boolean;
  tldr: boolean; // GEMINI_API_KEY is set, so /api/summary can write TL;DRs
  feeds: NewsFeed[];
}

export interface TideEvent {
  type: 'high' | 'low';
  timeMs: number;
  date: string; // YYYY-MM-DD in the location's timezone
  clock: string; // HH:MM (24h) in the location's timezone
  heightM: number;
  day?: boolean; // the sun is up at this time
}

export interface TideSunDay {
  date: string; // YYYY-MM-DD in the location's timezone
  sunrise: string; // HH:MM local, empty in polar day or night
  sunset: string;
}

export interface TideStation {
  name: string;
  distanceKm?: number; // unknown for stations chosen by id
  source?: string;
}

export interface TideLocation {
  id: string;
  name: string;
  region: string;
  today: string; // YYYY-MM-DD in the location's timezone
  utcOffsetSeconds?: number; // current UTC offset of the location, for its clock
  sun?: TideSunDay[]; // sunrise and sunset for today and tomorrow
  events: TideEvent[];
  station?: TideStation; // the Stormglass station the data came from
  error?: string;
}

export interface TidesResponse {
  fetchedAt: string;
  configured: boolean; // STORMGLASS_API_KEY set and at least one location configured
  heightUnit?: 'auto' | 'm' | 'ft' | 'ft-in'; // from tides.heightUnit
  datum?: string; // reference level of the heights, from tides.datum ("CD" for admiralty)
  provider?: 'stormglass' | 'admiralty';
  locations: TideLocation[];
}

export type RequestsAvailability = '' | 'pending' | 'processing' | 'partial' | 'available';

export interface RequestsMedia {
  id: number;
  mediaType: 'movie' | 'tv';
  title: string;
  year: string;
  posterPath: string;
  overview: string;
  availability: RequestsAvailability;
}

export interface RequestsSearchResponse {
  configured: boolean;
  query: string;
  results: RequestsMedia[];
}

export interface RequestsItem {
  id: number;
  mediaType: 'movie' | 'tv';
  tmdbId: number;
  title: string;
  year: string;
  posterPath: string;
  status: 'pending' | 'approved' | 'declined' | 'failed' | 'completed' | 'unknown';
  availability: RequestsAvailability;
  requestedBy: string;
  createdAt: string;
}

export interface RequestsRecentResponse {
  configured: boolean;
  fetchedAt: string;
  requests: RequestsItem[];
}

export type SonosTransportState = 'playing' | 'paused' | 'stopped' | 'transitioning';

export interface SonosSpeakerState {
  name: string;
  reachable: boolean;
  transportState: SonosTransportState;
  volume: number;
  muted: boolean;
  title: string;
  artist: string;
  album: string;
  hasArt: boolean;
}

export interface SonosStateResponse {
  configured: boolean;
  error?: string;
  fetchedAt: string;
  speakers: SonosSpeakerState[];
}

export interface SonosFavorite {
  id: string;
  title: string;
  kind: 'favorite' | 'playlist';
  hasArt: boolean;
}

export interface SonosFavoritesResponse {
  configured: boolean;
  items: SonosFavorite[];
}
