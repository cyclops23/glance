import { useEffect, useRef, useState } from 'preact/hooks';
import type {
  TempUnit,
  TideEvent,
  TideLocation,
  TideSunDay,
  TidesResponse,
  TimeFormat,
} from '../types';
import {
  MONTHS_LONG,
  formatClockHHMM,
  formatHourMinute,
  formatTimeAgo,
  getCityClock,
} from '../utils/time';
import {
  bestDaylightHighs,
  formatTideDelta,
  formatTideHeight,
  formatTideSource,
} from '../utils/tides';
import { readStorageJSON, writeStorageJSON } from '../utils/storage';
import { TopControls } from './TopControls';

export var TIDES_STORAGE_KEY = 'glance:lastTides:v1';
var TIDES_POLL_MS = 60 * 60 * 1000;

interface TidesDashboardProps {
  isActive: boolean;
  preload?: boolean;
  nowMs: number;
  units: TempUnit;
  timeFormat: TimeFormat;
  isRefreshing: boolean;
  onRefresh: () => void;
  onUnauthorized?: () => void;
}

function readCachedTides(): TidesResponse | null {
  var parsed = readStorageJSON<TidesResponse>(TIDES_STORAGE_KEY);
  if (parsed && parsed.locations && parsed.locations.length > 0) {
    return parsed;
  }
  return null;
}

function formatHeaderDate(dateKey: string): string {
  var parts = (dateKey || '').split('-');
  if (parts.length !== 3) return '';
  var m = parseInt(parts[1], 10);
  var d = parseInt(parts[2], 10);
  if (!(m >= 1 && m <= 12) || !(d >= 1)) return '';
  return MONTHS_LONG[m - 1] + ' ' + String(d);
}

// Splits a location's events into per-day groups, in time order
function groupByDate(events: TideEvent[]): { date: string; events: TideEvent[] }[] {
  var groups: { date: string; events: TideEvent[] }[] = [];
  for (var i = 0; i < events.length; i++) {
    var last = groups.length > 0 ? groups[groups.length - 1] : null;
    if (last && last.date === events[i].date) {
      last.events.push(events[i]);
    } else {
      groups.push({ date: events[i].date, events: [events[i]] });
    }
  }
  return groups;
}

function DayNightIcon(props: { day: boolean }) {
  return props.day ? (
    <svg
      class="tides-row-icon tides-row-icon-day"
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      stroke-linecap="round"
      role="img"
      aria-label="Daytime"
    >
      <circle cx="12" cy="12" r="4" fill="currentColor" />
      <path d="M12 2v2.5M12 19.5V22M2 12h2.5M19.5 12H22M4.9 4.9l1.8 1.8M17.3 17.3l1.8 1.8M4.9 19.1l1.8-1.8M17.3 6.7l1.8-1.8" />
    </svg>
  ) : (
    <svg
      class="tides-row-icon tides-row-icon-night"
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="currentColor"
      role="img"
      aria-label="Night"
    >
      <path d="M20.5 14.6A8.6 8.6 0 0 1 9.4 3.5a8.6 8.6 0 1 0 11.1 11.1z" />
    </svg>
  );
}

function findSunDay(sun: TideSunDay[] | undefined, date: string): TideSunDay | null {
  if (!sun) return null;
  for (var i = 0; i < sun.length; i++) {
    if (sun[i].date === date && sun[i].sunrise && sun[i].sunset) return sun[i];
  }
  return null;
}

export function TidesDashboard(props: TidesDashboardProps) {
  var _dataState = useState<TidesResponse | null>(function () {
    return readCachedTides();
  });
  var data = _dataState[0];
  var setData = _dataState[1];

  var _errorState = useState<string | null>(null);
  var loadError = _errorState[0];
  var setLoadError = _errorState[1];

  var hasPreloadedRef = useRef<boolean>(false);
  var lastFetchMsRef = useRef<number>(0);
  var pollTimerRef = useRef<number | null>(null);

  function fetchTides() {
    return fetch('/api/tides', { cache: 'no-cache', credentials: 'same-origin' })
      .then(function (resp) {
        if (resp.status === 401) {
          if (props.onUnauthorized) props.onUnauthorized();
          return null;
        }
        if (!resp.ok) {
          throw new Error('HTTP ' + String(resp.status));
        }
        return resp.json();
      })
      .then(function (json: TidesResponse | null) {
        if (!json) return json;
        lastFetchMsRef.current = Date.now();
        setData(json);
        setLoadError(null);
        writeStorageJSON(TIDES_STORAGE_KEY, json);
        return json;
      })
      .catch(function (err) {
        setLoadError(err && err.message ? String(err.message) : 'Network error');
        return null;
      });
  }

  // Quiet preload while inactive after boot
  useEffect(
    function () {
      if (!props.preload || props.isActive || hasPreloadedRef.current) return;
      hasPreloadedRef.current = true;
      fetchTides();
    },
    [props.preload, props.isActive]
  );

  // Fetch on visit + poll hourly while active (the server caches per day)
  useEffect(
    function () {
      if (!props.isActive) {
        if (pollTimerRef.current !== null) {
          window.clearTimeout(pollTimerRef.current);
          pollTimerRef.current = null;
        }
        return;
      }
      var cancelled = false;
      function schedulePoll() {
        if (cancelled) return;
        if (pollTimerRef.current !== null) {
          window.clearTimeout(pollTimerRef.current);
        }
        pollTimerRef.current = window.setTimeout(function () {
          fetchTides().then(schedulePoll);
        }, TIDES_POLL_MS);
      }
      if (lastFetchMsRef.current > 0 && Date.now() - lastFetchMsRef.current < 5 * 60 * 1000) {
        schedulePoll();
      } else {
        fetchTides().then(schedulePoll);
      }
      return function () {
        cancelled = true;
        if (pollTimerRef.current !== null) {
          window.clearTimeout(pollTimerRef.current);
          pollTimerRef.current = null;
        }
      };
    },
    [props.isActive]
  );

  var locations: TideLocation[] = data ? data.locations : [];
  var nowMs = props.nowMs;
  var notConfigured = Boolean(data && !data.configured);
  var dateLabel = locations.length > 0 ? formatHeaderDate(locations[0].today) : '';
  var clockLabel = '';
  if (locations.length > 0) {
    var clock = getCityClock(nowMs, locations[0].utcOffsetSeconds, props.timeFormat);
    clockLabel = formatHourMinute(clock.hour24, clock.minute, props.timeFormat);
  }
  var heightUnit = data ? data.heightUnit : undefined;
  var datum = data ? data.datum : undefined;
  var columnWidth = 'calc(' + String(100 / Math.max(1, locations.length)) + '% - 12px)';

  return (
    <div class="tides-slide">
      <div class="tides-backdrop" aria-hidden="true" />

      <div class="dashboard-content tides-content">
        <header class="tides-header">
          <div class="tides-header-left">
            <h1 class="tides-title">Tides</h1>
            {dateLabel ? <span class="tides-date-tag">{dateLabel}</span> : null}
            {dateLabel && clockLabel ? <span class="tides-clock">{clockLabel}</span> : null}
          </div>
          <div class="tides-header-center">
            <TopControls
              isRefreshing={props.isRefreshing}
              showAnim={false}
              showUnits={false}
              onRefresh={props.onRefresh}
            />
          </div>
          <div class="tides-header-right">
            {data && data.fetchedAt ? (
              <span class="tides-updated">
                Updated {formatTimeAgo(new Date(data.fetchedAt).getTime(), nowMs)}
              </span>
            ) : null}
          </div>
        </header>

        {notConfigured ? (
          <div class="tides-setup">
            <div class="tides-setup-title">Tides not configured</div>
            <div class="tides-setup-hint">
              Set <code>{data && data.provider === 'admiralty' ? 'ADMIRALTY_API_KEY' : 'STORMGLASS_API_KEY'}</code>{' '}
              in the environment and add points to <code>tides.locations</code> in the dashboard config.
            </div>
          </div>
        ) : locations.length === 0 ? (
          <div class="tides-setup">
            <div class="tides-setup-hint">{loadError ? 'Unavailable · ' + loadError : 'Loading…'}</div>
          </div>
        ) : (
          <div class="tides-grid">
            {locations.map(function (loc) {
              var nextMs = 0;
              for (var i = 0; i < loc.events.length; i++) {
                if (loc.events[i].timeMs > nowMs) {
                  nextMs = loc.events[i].timeMs;
                  break;
                }
              }
              var groups = groupByDate(loc.events).slice(0, 2);
              var outlook = bestDaylightHighs(loc.events, loc.sun, loc.today);
              var sourceLabel = formatTideSource(
                loc.station ? loc.station.name : undefined,
                loc.station ? loc.station.distanceKm : undefined,
                datum
              );
              return (
                <section
                  key={'tide-' + loc.id}
                  class="tides-card"
                  style={{ width: columnWidth }}
                  aria-label={loc.name}
                >
                  <div class="tides-card-head">
                    <span class="tides-card-name">{loc.name}</span>
                    {loc.region ? <span class="tides-card-region">{loc.region}</span> : null}
                  </div>
                  {loc.events.length === 0 ? (
                    <div class="tides-empty">
                      {loc.error ? 'Unavailable · ' + loc.error : 'No tide data'}
                    </div>
                  ) : null}
                  {groups.map(function (group) {
                    var sunDay = findSunDay(loc.sun, group.date);
                    return (
                      <div key={group.date} class="tides-day">
                        <div class="tides-day-label">
                          <span>{group.date === loc.today ? 'Today' : 'Tomorrow'}</span>
                          {sunDay ? (
                            <span class="tides-day-sun">
                              Sunrise {formatClockHHMM(sunDay.sunrise, props.timeFormat)} · Sunset{' '}
                              {formatClockHHMM(sunDay.sunset, props.timeFormat)}
                            </span>
                          ) : null}
                        </div>
                        <ul class="tides-list">
                          {group.events.map(function (ev) {
                            var cls = 'tides-row tides-row-' + ev.type;
                            if (ev.timeMs === nextMs) cls += ' tides-row-next';
                            else if (ev.timeMs <= nowMs) cls += ' tides-row-past';
                            return (
                              <li key={String(ev.timeMs)} class={cls}>
                                <span class="tides-row-kind">
                                  <span class="tides-row-arrow" aria-hidden="true">
                                    {ev.type === 'high' ? '▲' : '▼'}
                                  </span>
                                  {ev.type === 'high' ? 'High' : 'Low'}
                                </span>
                                <span class="tides-row-time">
                                  <DayNightIcon day={ev.day === true} />
                                  {formatClockHHMM(ev.clock, props.timeFormat)}
                                  <span class="tides-row-delta">
                                    ({formatTideDelta(ev.timeMs, nowMs)})
                                  </span>
                                </span>
                                <span class="tides-row-height">
                                  {formatTideHeight(ev.heightM, heightUnit, props.units)}
                                </span>
                              </li>
                            );
                          })}
                        </ul>
                      </div>
                    );
                  })}
                  {outlook.length > 0 ? (
                    <div class="tides-outlook">
                      <div class="tides-day-label">
                        <span>7 days from today</span>
                        <span class="tides-day-sun">Highest daylight high tide</span>
                      </div>
                      <ul class="tides-outlook-list">
                        {outlook.map(function (row) {
                          return (
                            <li
                              key={row.date}
                              class={
                                row.event && row.event.timeMs <= nowMs
                                  ? 'tides-outlook-row tides-outlook-past'
                                  : 'tides-outlook-row'
                              }
                            >
                              <span class="tides-outlook-day">{row.weekday}</span>
                              {row.event ? (
                                <span class="tides-outlook-time">
                                  <DayNightIcon day={true} />
                                  {formatClockHHMM(row.event.clock, props.timeFormat)}
                                </span>
                              ) : (
                                <span class="tides-outlook-none">
                                  {row.hasData ? 'no daylight high' : 'no data'}
                                </span>
                              )}
                              {row.event ? (
                                <span class="tides-outlook-height">
                                  {formatTideHeight(row.event.heightM, heightUnit, props.units)}
                                </span>
                              ) : null}
                            </li>
                          );
                        })}
                      </ul>
                    </div>
                  ) : null}
                  {sourceLabel ? <div class="tides-card-foot">{sourceLabel}</div> : null}
                </section>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
