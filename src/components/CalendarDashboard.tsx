import { Component } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { CalendarEvent, CalendarResponse, CalendarTrip, TimeFormat } from '../types';
import {
  WEEKDAYS_MON_START,
  buildMonthGridMonday,
  diffDateKeys,
  formatEventTimeRange,
  formatRelativeDayLabel,
  formatTripCountdown,
  getChineseLunarDate,
  getNextUpcomingHoliday,
  getTodayParts,
  getUSHolidaysForYear,
  parseDateKey,
  toDateKey,
} from '../utils/calendar';
import type { USHolidayInfo } from '../utils/calendar';
import {
  MONTHS_LONG as MONTHS_FULL,
  MONTHS_SHORT,
  WEEKDAYS_LONG as WEEKDAYS_FULL,
} from '../utils/time';
import { readStorageJSON, writeStorageJSON } from '../utils/storage';

type MonthModel = {
  year: number;
  month: number;
  weekRows: ReturnType<typeof buildMonthGridMonday>[];
  holidaysByDate: { [dateKey: string]: USHolidayInfo };
  eventsByDate: { [dateKey: string]: CalendarEvent[] };
};

interface MonthPanelProps {
  model: MonthModel;
  className: string;
  isCenter: boolean;
  selectedDateKey: string;
  showLunar: boolean;
  onSelect: (year: number, month: number, dateKey: string) => void;
}

// One month's 6-week grid. Skips re-rendering unless its month data, selection,
// or animation class changed, so dashboard-wide re-renders (clock ticks,
// activity) don't re-diff all 126 cells of the 3-month strip on the iPad mini 2.
class MonthPanel extends Component<MonthPanelProps> {
  shouldComponentUpdate(next: MonthPanelProps) {
    var cur = this.props;
    return (
      next.model !== cur.model ||
      next.className !== cur.className ||
      next.selectedDateKey !== cur.selectedDateKey ||
      next.showLunar !== cur.showLunar ||
      next.isCenter !== cur.isCenter
    );
  }

  render() {
    var props = this.props;
    var model = props.model;
    return (
      <div class={props.className} aria-hidden={!props.isCenter}>
            {model.weekRows.map(function (week, wIdx) {
              return (
                <div class="cal-week-row" key={wIdx}>
                  {week.map(function (cell) {
                    var isSel = cell.dateKey === props.selectedDateKey;
                    var cellEvents = model.eventsByDate[cell.dateKey] || [];
                    var holidayInfo = model.holidaysByDate[cell.dateKey];
                    var isDayOff = Boolean(holidayInfo && holidayInfo.isDayOff);
                    var lunar = props.showLunar ? getChineseLunarDate(cell.year, cell.month, cell.day) : null;
                    var visibleChips = cellEvents.slice(0, 2);
                    var extraCount = cellEvents.length - visibleChips.length;

                    var cellClass = 'cal-cell';
                    if (!cell.inCurrentMonth) cellClass += ' cal-cell-muted';
                    if (cell.isWeekend) cellClass += ' cal-cell-weekend';
                    if (isDayOff) cellClass += ' cal-cell-dayoff';
                    if (cell.isToday) cellClass += ' cal-cell-today';
                    if (isSel) cellClass += ' cal-cell-selected';

                    return (
                      <div
                        key={cell.dateKey}
                        role="button"
                        tabIndex={0}
                        class={cellClass}
                        aria-pressed={isSel}
                        onClick={function () {
                          props.onSelect(cell.year, cell.month, cell.dateKey);
                        }}
                        onKeyDown={function (evKey: KeyboardEvent) {
                          if (evKey.key === 'Enter' || evKey.key === ' ') {
                            evKey.preventDefault();
                            props.onSelect(cell.year, cell.month, cell.dateKey);
                          }
                        }}
                      >
                        <div class="cal-cell-top">
                          <span
                            class={
                              cell.isToday
                                ? 'cal-day-num cal-day-num-today'
                                : 'cal-day-num'
                            }
                          >
                            {cell.day}
                          </span>
                          {lunar ? (
                            <span
                              class={
                                lunar.isFestival
                                  ? 'cal-lunar-tag cal-lunar-fest'
                                  : lunar.isSolarTerm
                                    ? 'cal-lunar-tag cal-lunar-term'
                                    : 'cal-lunar-tag'
                              }
                            >
                              {lunar.label}
                            </span>
                          ) : null}
                        </div>

                        <div class="cal-cell-events">
                          {visibleChips.map(function (item) {
                            return (
                              <div
                                key={item.id}
                                class={
                                  item.isHoliday
                                    ? 'cal-chip cal-chip-holiday'
                                    : 'cal-chip'
                                }
                                style={
                                  item.isHoliday
                                    ? undefined
                                    : { borderLeftColor: item.color || '#38bdf8' }
                                }
                              >
                                <span class="cal-chip-text">{item.title}</span>
                              </div>
                            );
                          })}
                          {extraCount > 0 ? (
                            <div class="cal-chip-more">+{extraCount} more</div>
                          ) : null}
                        </div>
                      </div>
                    );
                  })}
                </div>
              );
            })}
      </div>
    );
  }
}

var HIDDEN_CALS_STORAGE_KEY = 'glance:hiddenCalendars:v1';

// Demo mode (?demo=calendar): the API serves generated sample calendars
var CALENDAR_DEMO_MODE = (function () {
  try {
    return /[?&]demo=calendar(&|$)/i.test(window.location.search || '');
  } catch (_err) {
    return false;
  }
})();

function isCalendarDemoMode(): boolean {
  return CALENDAR_DEMO_MODE;
}

function readHiddenCalendars(): { [id: string]: boolean } {
  var parsed = readStorageJSON<{ [id: string]: boolean }>(HIDDEN_CALS_STORAGE_KEY);
  return parsed && typeof parsed === 'object' ? parsed : {};
}

function writeHiddenCalendars(map: { [id: string]: boolean }): void {
  writeStorageJSON(HIDDEN_CALS_STORAGE_KEY, map);
}

interface CalendarDashboardProps {
  isActive: boolean;
  preload?: boolean;
  nowMs: number;
  timeFormat: TimeFormat;
  tripCountdownDays?: number;
  holidayCountdownDays?: number;
  showLunar?: boolean;
  idleResetSeconds?: number;
  activityTick?: number;
  isRefreshing: boolean;
  onRefresh: () => void;
  onUnauthorized?: () => void;
}

export function CalendarDashboard(props: CalendarDashboardProps) {
  var today = getTodayParts(props.nowMs);

  var _viewYearState = useState<number>(today.year);
  var viewYear = _viewYearState[0];
  var setViewYear = _viewYearState[1];

  var _viewMonthState = useState<number>(today.month);
  var viewMonth = _viewMonthState[0];
  var setViewMonth = _viewMonthState[1];

  var _selectedKeyState = useState<string>(today.dateKey);
  var selectedDateKey = _selectedKeyState[0];
  var setSelectedDateKey = _selectedKeyState[1];

  var _dataState = useState<CalendarResponse | null>(null);
  var data = _dataState[0];
  var setData = _dataState[1];

  var _loadingState = useState<boolean>(false);
  var isLoading = _loadingState[0];
  var setIsLoading = _loadingState[1];

  var _errorState = useState<string | null>(null);
  var loadError = _errorState[0];
  var setLoadError = _errorState[1];

  var _hiddenState = useState<{ [id: string]: boolean }>(function () {
    return readHiddenCalendars();
  });
  var hiddenCals = _hiddenState[0];
  var setHiddenCals = _hiddenState[1];

  var _slideDirState = useState<'' | 'next' | 'prev'>('');
  var slideDir = _slideDirState[0];
  var setSlideDir = _slideDirState[1];

  var monthCacheRef = useRef<{ [ym: string]: CalendarResponse }>({});
  var reqSeqRef = useRef<number>(0);
  var pollTimerRef = useRef<number | null>(null);
  var hasPreloadedRef = useRef<boolean>(false);
  var lastFetchMsRef = useRef<{ [ym: string]: number }>({});
  // Horizontal month swipe: on release, the 3-panel strip (prev | current | next)
  // slides one month over with a CSS transition, like the dashboard carousel
  var weeksViewportRef = useRef<HTMLDivElement | null>(null);
  var weeksTrackRef = useRef<HTMLDivElement | null>(null);
  var dragRef = useRef<{
    x: number;
    y: number;
    t: number;
    axis: '' | 'x' | 'y';
    dx: number;
  } | null>(null);
  var isAnimatingRef = useRef<boolean>(false);
  var snapTimerRef = useRef<number | null>(null);
  var _cacheTickState = useState<number>(0);
  var setCacheTick = _cacheTickState[1];
  var pendingCacheTickRef = useRef<boolean>(false);
  // Month models are rebuilt only when their inputs change (see buildMonthModel)
  var modelCacheRef = useRef<{
    [ym: string]: { data: CalendarResponse | null; todayKey: string; hiddenKey: string; model: MonthModel };
  }>({});
  // Stable identity for MonthPanel; always calls the latest handleSelectDay
  var selectDayRef = useRef<(year: number, month: number, dateKey: string) => void>(function () {});
  var selectDayStableRef = useRef(function (year: number, month: number, dateKey: string) {
    selectDayRef.current(year, month, dateKey);
  });
  var selectDayStable = selectDayStableRef.current;
  var suppressClickUntilRef = useRef<number>(0);
  var wheelCooldownRef = useRef<number>(0);
  var viewYearRef = useRef<number>(viewYear);
  var viewMonthRef = useRef<number>(viewMonth);
  var selectedDateKeyRef = useRef<string>(selectedDateKey);
  var prevTodayRef = useRef<{ year: number; month: number; dateKey: string }>({
    year: today.year,
    month: today.month,
    dateKey: today.dateKey,
  });
  viewYearRef.current = viewYear;
  viewMonthRef.current = viewMonth;
  selectedDateKeyRef.current = selectedDateKey;

  // Automatically advance selected day (and month/year on rollover) at midnight
  useEffect(
    function () {
      var prev = prevTodayRef.current;
      if (today.dateKey === prev.dateKey) {
        return;
      }
      if (selectedDateKeyRef.current === prev.dateKey) {
        setSelectedDateKey(today.dateKey);
        if (viewYearRef.current === prev.year && viewMonthRef.current === prev.month) {
          setViewYear(today.year);
          setViewMonth(today.month);
        }
      }
      prevTodayRef.current = {
        year: today.year,
        month: today.month,
        dateKey: today.dateKey,
      };
    },
    [today.dateKey, today.year, today.month]
  );

  function fetchMonth(year: number, month: number, showLoading: boolean) {
    var seq = ++reqSeqRef.current;
    var ymKey = String(year) + '-' + String(month);
    if (showLoading) {
      setIsLoading(true);
    }

    var qs =
      '?year=' +
      String(year) +
      '&month=' +
      String(month) +
      (isCalendarDemoMode() ? '&demo=1' : '');
    return fetch('/api/calendar' + qs, { cache: 'no-cache', credentials: 'same-origin' })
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
      .then(function (json: CalendarResponse | null) {
        if (seq !== reqSeqRef.current || !json) return json;
        monthCacheRef.current[ymKey] = json;
        lastFetchMsRef.current[ymKey] = Date.now();
        setData(json);
        setLoadError(null);
        setIsLoading(false);
        return json;
      })
      .catch(function (err) {
        if (seq !== reqSeqRef.current) return null;
        setLoadError(err && err.message ? String(err.message) : 'Network error');
        setIsLoading(false);
        return null;
      });
  }

  // Quietly preload current month once after boot while inactive so first rotation is instant
  useEffect(
    function () {
      if (!props.preload || props.isActive || hasPreloadedRef.current) {
        return;
      }
      hasPreloadedRef.current = true;
      fetchMonth(viewYearRef.current, viewMonthRef.current, false);
    },
    [props.preload, props.isActive]
  );

  // Fetch when Calendar slide becomes active or viewed month/year changes, plus 5m polling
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
      var ymKey = String(viewYear) + '-' + String(viewMonth);
      var cached = monthCacheRef.current[ymKey];
      var lastFetched = lastFetchMsRef.current[ymKey] || 0;
      if (cached) {
        setData(cached);
      }

      function schedulePoll() {
        if (cancelled) return;
        if (pollTimerRef.current !== null) {
          window.clearTimeout(pollTimerRef.current);
        }
        pollTimerRef.current = window.setTimeout(function () {
          fetchMonth(viewYearRef.current, viewMonthRef.current, false).then(schedulePoll);
        }, 5 * 60 * 1000);
      }

      if (cached && Date.now() - lastFetched < 60 * 1000) {
        schedulePoll();
      } else {
        fetchMonth(viewYear, viewMonth, !cached).then(schedulePoll);
      }

      return function () {
        cancelled = true;
        if (pollTimerRef.current !== null) {
          window.clearTimeout(pollTimerRef.current);
          pollTimerRef.current = null;
        }
      };
    },
    [props.isActive, viewYear, viewMonth]
  );

  // Quietly prefetch the neighbouring months so a dragged-in month already shows its events
  function prefetchMonth(year: number, month: number) {
    if (year < 1900 || year > 2100) return;
    var ymKey = String(year) + '-' + String(month);
    var last = lastFetchMsRef.current[ymKey] || 0;
    if (monthCacheRef.current[ymKey] && Date.now() - last < 5 * 60 * 1000) return;
    lastFetchMsRef.current[ymKey] = Date.now(); // de-dupe concurrent prefetches
    var qs =
      '?year=' + String(year) + '&month=' + String(month) + (isCalendarDemoMode() ? '&demo=1' : '');
    fetch('/api/calendar' + qs, { cache: 'no-cache', credentials: 'same-origin' })
      .then(function (resp) {
        return resp.ok ? resp.json() : null;
      })
      .then(function (json: CalendarResponse | null) {
        if (!json) return;
        monthCacheRef.current[ymKey] = json;
        // Never re-render mid-gesture: that would stall the drag on the A7
        if (dragRef.current || isAnimatingRef.current) {
          pendingCacheTickRef.current = true;
          return;
        }
        setCacheTick(function (n) {
          return n + 1;
        });
      })
      .catch(function () {
        lastFetchMsRef.current[ymKey] = 0;
      });
  }

  useEffect(
    function () {
      if (!props.isActive) return;
      var prev = new Date(viewYear, viewMonth - 2, 1);
      var next = new Date(viewYear, viewMonth, 1);
      var id = window.setTimeout(function () {
        prefetchMonth(prev.getFullYear(), prev.getMonth() + 1);
        prefetchMonth(next.getFullYear(), next.getMonth() + 1);
      }, 400);
      return function () {
        window.clearTimeout(id);
      };
    },
    [props.isActive, viewYear, viewMonth]
  );

  // After the viewed month changes, re-center the strip on the (new) middle
  // panel before the browser paints, so a committed drag never flickers.
  useLayoutEffect(
    function () {
      var track = weeksTrackRef.current;
      if (track) {
        track.style.transition = 'none';
        track.style.webkitTransition = 'none';
        track.style.transform = '';
        track.style.webkitTransform = '';
      }
      trackAnimatingRef.current = false;
      isAnimatingRef.current = false;
      flushPendingCacheTick();
    },
    [viewYear, viewMonth]
  );

  useEffect(function () {
    return function () {
      if (snapTimerRef.current !== null) window.clearTimeout(snapTimerRef.current);
    };
  }, []);

  function flushPendingCacheTick() {
    if (!pendingCacheTickRef.current) return;
    pendingCacheTickRef.current = false;
    setCacheTick(function (n) {
      return n + 1;
    });
  }

  var trackAnimatingRef = useRef<boolean | null>(null);
  function setTrackOffset(px: number, animate: boolean) {
    var track = weeksTrackRef.current;
    if (!track) return;
    // Only touch the transition when switching between drag and snap
    if (trackAnimatingRef.current !== animate) {
      trackAnimatingRef.current = animate;
      // Same timing as the dashboard carousel (.carousel-track)
      track.style.transition = animate ? 'transform 0.38s cubic-bezier(0.22, 1, 0.36, 1)' : 'none';
      track.style.webkitTransition = animate ? '-webkit-transform 0.38s cubic-bezier(0.22, 1, 0.36, 1)' : 'none';
    }
    var t = 'translate3d(' + String(px) + 'px, 0, 0)';
    track.style.transform = t;
    track.style.webkitTransform = t;
  }

  // Slide the strip one month over (delta = +1 next, -1 previous), then commit
  function animateMonthShift(delta: number) {
    var viewport = weeksViewportRef.current;
    var target = new Date(viewYearRef.current, viewMonthRef.current - 1 + delta, 1);
    if (target.getFullYear() < 1900 || target.getFullYear() > 2100) return;
    if (!viewport || !weeksTrackRef.current || isAnimatingRef.current) {
      shiftMonth(delta, true);
      return;
    }
    isAnimatingRef.current = true;
    var width = viewport.offsetWidth;
    setTrackOffset(-width - delta * width, true);
    if (snapTimerRef.current !== null) window.clearTimeout(snapTimerRef.current);
    snapTimerRef.current = window.setTimeout(function () {
      snapTimerRef.current = null;
      shiftMonth(delta, true);
    }, 380);
  }

  function dragStart(x: number, y: number) {
    if (!weeksViewportRef.current || isAnimatingRef.current) {
      dragRef.current = null;
      return;
    }
    dragRef.current = { x: x, y: y, t: Date.now(), axis: '', dx: 0 };
  }

  // Returns true once the gesture is a horizontal month drag (caller then
  // prevents default so the page doesn't scroll or bounce).
  function dragMove(x: number, y: number): boolean {
    var d = dragRef.current;
    if (!d) return false;
    var dx = x - d.x;
    var dy = y - d.y;
    if (d.axis === '') {
      if (Math.abs(dx) < 8 && Math.abs(dy) < 8) return false;
      d.axis = Math.abs(dx) > Math.abs(dy) ? 'x' : 'y';
    }
    if (d.axis !== 'x') return false;
    // Like the dashboard swipe, nothing moves during the drag (no per-frame JS on
    // the A7); the strip animates once on release.
    d.dx = dx;
    return true;
  }

  function dragEnd() {
    var d = dragRef.current;
    dragRef.current = null;
    if (!d || d.axis !== 'x') return;
    suppressClickUntilRef.current = Date.now() + 350;
    var velocity = d.dx / Math.max(1, Date.now() - d.t); // px per ms
    var isSwipe = Math.abs(d.dx) >= 48 || (Math.abs(d.dx) > 24 && Math.abs(velocity) > 0.35);
    if (isSwipe) {
      animateMonthShift(d.dx < 0 ? 1 : -1);
    } else {
      flushPendingCacheTick();
    }
  }

  function shiftMonth(delta: number, fromStrip?: boolean) {
    var d = new Date(viewYearRef.current, viewMonthRef.current - 1 + delta, 1);
    var ny = d.getFullYear();
    var nm = d.getMonth() + 1;
    if (ny < 1900 || ny > 2100) return;
    // The strip already slid the new month in; otherwise play the small nudge
    setSlideDir(fromStrip ? '' : delta > 0 ? 'next' : 'prev');
    setViewYear(ny);
    setViewMonth(nm);
    var curToday = prevTodayRef.current;
    if (ny === curToday.year && nm === curToday.month) {
      setSelectedDateKey(curToday.dateKey);
    } else {
      setSelectedDateKey(toDateKey(ny, nm, 1));
    }
  }

  function shiftYear(delta: number) {
    var ny = viewYear + delta;
    if (ny < 1900 || ny > 2100) return;
    setSlideDir(delta > 0 ? 'next' : 'prev');
    setViewYear(ny);
    if (ny === today.year && viewMonth === today.month) {
      setSelectedDateKey(today.dateKey);
    } else {
      setSelectedDateKey(toDateKey(ny, viewMonth, 1));
    }
  }

  function jumpToToday() {
    setSlideDir('');
    setViewYear(today.year);
    setViewMonth(today.month);
    setSelectedDateKey(today.dateKey);
    var ymKey = String(today.year) + '-' + String(today.month);
    var cached = monthCacheRef.current[ymKey];
    if (cached) {
      setData(cached);
    }
  }

  // Auto-return Calendar view to Today after configured idle period
  var idleResetSec =
    typeof props.idleResetSeconds === 'number' && props.idleResetSeconds >= 5
      ? props.idleResetSeconds
      : 60;
  var isAtToday =
    viewYear === today.year &&
    viewMonth === today.month &&
    selectedDateKey === today.dateKey;
  useEffect(
    function () {
      if (isAtToday) {
        return;
      }
      var id = window.setTimeout(function () {
        var cur = prevTodayRef.current;
        setSlideDir('');
        setViewYear(cur.year);
        setViewMonth(cur.month);
        setSelectedDateKey(cur.dateKey);
        var ymKey = String(cur.year) + '-' + String(cur.month);
        var cached = monthCacheRef.current[ymKey];
        if (cached) {
          setData(cached);
        }
      }, idleResetSec * 1000);
      return function () {
        window.clearTimeout(id);
      };
    },
    [isAtToday, viewYear, viewMonth, selectedDateKey, idleResetSec, props.activityTick]
  );

  function jumpToDateKey(targetKey: string) {
    var parts = parseDateKey(targetKey);
    setSlideDir('');
    setViewYear(parts.year);
    setViewMonth(parts.month);
    setSelectedDateKey(targetKey);
  }

  function jumpToTrip(trip: CalendarTrip) {
    var targetKey = trip.startDate < today.dateKey ? today.dateKey : trip.startDate;
    jumpToDateKey(targetKey);
  }

  function handleSelectDay(year: number, month: number, dateKey: string) {
    if (Date.now() < suppressClickUntilRef.current) {
      return;
    }
    setSelectedDateKey(dateKey);
    if (year !== viewYear || month !== viewMonth) {
      setSlideDir(year > viewYear || (year === viewYear && month > viewMonth) ? 'next' : 'prev');
      setViewYear(year);
      setViewMonth(month);
    }
  }

  selectDayRef.current = handleSelectDay;

  function handleMonthTouchStart(e: TouchEvent) {
    if (!e.touches || e.touches.length !== 1) {
      dragRef.current = null;
      return;
    }
    dragStart(e.touches[0].clientX, e.touches[0].clientY);
  }

  function handleMonthTouchMove(e: TouchEvent) {
    if (!e.touches || e.touches.length !== 1) return;
    if (dragMove(e.touches[0].clientX, e.touches[0].clientY)) {
      e.preventDefault();
    }
  }

  function handleMonthTouchEnd() {
    dragEnd();
  }

  function handleMonthTouchCancel() {
    dragRef.current = null;
    flushPendingCacheTick();
  }

  function handleMonthMouseDown(e: MouseEvent) {
    if (e.button !== 0) return;
    dragStart(e.clientX, e.clientY);
  }

  function handleMonthMouseMove(e: MouseEvent) {
    if (dragRef.current && dragMove(e.clientX, e.clientY)) {
      e.preventDefault();
    }
  }

  function handleMonthMouseUp() {
    dragEnd();
  }

  function handleMonthWheel(e: WheelEvent) {
    if (Math.abs(e.deltaX) < 24 || Math.abs(e.deltaX) <= Math.abs(e.deltaY) * 1.4) {
      return;
    }
    var now = Date.now();
    if (now < wheelCooldownRef.current) {
      return;
    }
    wheelCooldownRef.current = now + 420;
    animateMonthShift(e.deltaX > 0 ? 1 : -1);
  }

  function handleToggleCalendar(calId: string) {
    var next: { [id: string]: boolean } = {};
    var keys = Object.keys(hiddenCals);
    for (var i = 0; i < keys.length; i++) {
      if (hiddenCals[keys[i]]) {
        next[keys[i]] = true;
      }
    }
    if (next[calId]) {
      delete next[calId];
    } else {
      next[calId] = true;
    }
    setHiddenCals(next);
    writeHiddenCalendars(next);
  }

  // Grid cells, holidays, and visible events for one month's 42-day grid
  var hiddenKey = Object.keys(hiddenCals)
    .filter(function (k) {
      return hiddenCals[k];
    })
    .sort()
    .join(',');

  function buildMonthModel(year: number, month: number, monthData: CalendarResponse | null): MonthModel {
    var ym = String(year) + '-' + String(month);
    var cachedModel = modelCacheRef.current[ym];
    if (
      cachedModel &&
      cachedModel.data === monthData &&
      cachedModel.todayKey === today.dateKey &&
      cachedModel.hiddenKey === hiddenKey
    ) {
      return cachedModel.model;
    }
    var model = computeMonthModel(year, month, monthData);
    modelCacheRef.current[ym] = { data: monthData, todayKey: today.dateKey, hiddenKey: hiddenKey, model: model };
    return model;
  }

  function computeMonthModel(year: number, month: number, monthData: CalendarResponse | null): MonthModel {
    var gridCells = buildMonthGridMonday(year, month, today.dateKey);
    var weekRows = [
      gridCells.slice(0, 7),
      gridCells.slice(7, 14),
      gridCells.slice(14, 21),
      gridCells.slice(21, 28),
      gridCells.slice(28, 35),
      gridCells.slice(35, 42),
    ];

    // Built-in US holidays across years spanned by the grid (handles Dec/Jan overlap)
    var holidaysByDate: { [dateKey: string]: USHolidayInfo } = {};
    var yearsInGrid: { [y: number]: boolean } = {};
    for (var c = 0; c < gridCells.length; c++) {
      yearsInGrid[gridCells[c].year] = true;
    }
    var yearKeys = Object.keys(yearsInGrid);
    for (var yk = 0; yk < yearKeys.length; yk++) {
      var hMap = getUSHolidaysForYear(parseInt(yearKeys[yk], 10));
      var hDates = Object.keys(hMap);
      for (var hd = 0; hd < hDates.length; hd++) {
        holidaysByDate[hDates[hd]] = hMap[hDates[hd]];
      }
    }

    // Index fetched events + US holidays by dateKey
    var eventsByDate: { [dateKey: string]: CalendarEvent[] } = {};
    var allHolidayKeys = Object.keys(holidaysByDate);
    for (var hk = 0; hk < allHolidayKeys.length; hk++) {
      var hDate = allHolidayKeys[hk];
      var hInfo = holidaysByDate[hDate];
      eventsByDate[hDate] = [
        {
          id: 'us-holiday-' + hDate,
          calendarId: 'us-holidays',
          calendarName: hInfo.isDayOff ? 'US Holiday' : 'Observance',
          color: '#fbbf24',
          title: hInfo.title,
          date: hDate,
          allDay: true,
          startMs: 0,
          endMs: 0,
          isHoliday: true,
        },
      ];
    }
    var fetchedEvents = monthData && monthData.events ? monthData.events : [];
    for (var fe = 0; fe < fetchedEvents.length; fe++) {
      var fev = fetchedEvents[fe];
      if (hiddenCals[fev.calendarId]) {
        continue;
      }
      if (!eventsByDate[fev.date]) {
        eventsByDate[fev.date] = [];
      }
      eventsByDate[fev.date].push(fev);
    }
    return { year: year, month: month, weekRows: weekRows, holidaysByDate: holidaysByDate, eventsByDate: eventsByDate };
  }

  var centerModel = buildMonthModel(viewYear, viewMonth, data);
  var eventsByDate = centerModel.eventsByDate;
  var prevDate = new Date(viewYear, viewMonth - 2, 1);
  var nextDate = new Date(viewYear, viewMonth, 1);
  var prevYM = { y: prevDate.getFullYear(), m: prevDate.getMonth() + 1 };
  var nextYM = { y: nextDate.getFullYear(), m: nextDate.getMonth() + 1 };
  var monthModels = [
    buildMonthModel(prevYM.y, prevYM.m, monthCacheRef.current[String(prevYM.y) + '-' + String(prevYM.m)] || null),
    centerModel,
    buildMonthModel(nextYM.y, nextYM.m, monthCacheRef.current[String(nextYM.y) + '-' + String(nextYM.m)] || null),
  ];

  // Selected day details
  var selParts = parseDateKey(selectedDateKey);
  var selDateObj = new Date(selParts.year, selParts.month - 1, selParts.day);
  var selWeekday = WEEKDAYS_FULL[selDateObj.getDay()];
  var selRelative = formatRelativeDayLabel(selectedDateKey, today.dateKey);
  var showLunar = props.showLunar !== false;
  var selLunar = showLunar ? getChineseLunarDate(selParts.year, selParts.month, selParts.day) : null;
  var selEvents = eventsByDate[selectedDateKey] || [];

  var selAllDay: CalendarEvent[] = [];
  var selTimed: CalendarEvent[] = [];
  for (var s = 0; s < selEvents.length; s++) {
    if (selEvents[s].allDay) {
      selAllDay.push(selEvents[s]);
    } else {
      selTimed.push(selEvents[s]);
    }
  }

  // Live countdown for the current or next upcoming timed event today
  var upNextInfo: {
    event: CalendarEvent;
    isNow: boolean;
    isSoon: boolean;
    badge: string;
  } | null = null;
  if (selectedDateKey === today.dateKey && selTimed.length > 0) {
    for (var un = 0; un < selTimed.length; un++) {
      var evCand = selTimed[un];
      if (props.nowMs < evCand.endMs) {
        var inProgress = props.nowMs >= evCand.startMs;
        var diffMin = Math.max(
          1,
          Math.ceil(((inProgress ? evCand.endMs : evCand.startMs) - props.nowMs) / 60000)
        );
        var dH = Math.floor(diffMin / 60);
        var dM = diffMin % 60;
        var durLabel =
          dH > 0
            ? dM > 0
              ? String(dH) + 'h ' + String(dM) + 'm'
              : String(dH) + 'h'
            : String(diffMin) + 'm';
        upNextInfo = {
          event: evCand,
          isNow: inProgress,
          isSoon: !inProgress && diffMin <= 30,
          badge: inProgress ? durLabel + ' left' : 'In ' + durLabel,
        };
        break;
      }
    }
  }

  var calendars = data && data.calendars ? data.calendars : [];
  var isConfigured = data ? data.configured : true;
  var multiCal = calendars.length > 1;

  var tripMaxDays =
    typeof props.tripCountdownDays === 'number' && props.tripCountdownDays > 0
      ? props.tripCountdownDays
      : 90;
  var holidayMaxDays =
    typeof props.holidayCountdownDays === 'number' && props.holidayCountdownDays > 0
      ? props.holidayCountdownDays
      : 28;

  // Pick the earliest visible upcoming (or ongoing) trip within tripMaxDays
  var nextTrip: CalendarTrip | null = null;
  var upcomingTrips = data && data.upcomingTrips ? data.upcomingTrips : [];
  for (var tIdx = 0; tIdx < upcomingTrips.length; tIdx++) {
    var cand = upcomingTrips[tIdx];
    if (hiddenCals[cand.calendarId]) {
      continue;
    }
    if (cand.endDate < today.dateKey) {
      continue;
    }
    if (diffDateKeys(today.dateKey, cand.startDate) > tripMaxDays) {
      continue;
    }
    nextTrip = cand;
    break;
  }
  var nextTripInfo = nextTrip ? formatTripCountdown(nextTrip, today.dateKey) : null;

  // Fallback to next upcoming US federal holiday within holidayMaxDays when no trip is scheduled (trip takes priority)
  var nextHoliday = !nextTrip ? getNextUpcomingHoliday(today.dateKey, holidayMaxDays) : null;
  var nextHolidayInfo = nextHoliday
    ? formatTripCountdown(
        {
          id: 'holiday-' + nextHoliday.dateKey,
          calendarId: 'us-holidays',
          calendarName: 'US Holiday',
          color: '#f59e0b',
          title: nextHoliday.title,
          displayName: nextHoliday.title,
          startDate: nextHoliday.dateKey,
          endDate: nextHoliday.dateKey,
          days: 1,
        },
        today.dateKey
      )
    : null;

  return (
    <div class="cal-slide">
      <div class="cal-backdrop" aria-hidden="true" />

      <div class="dashboard-content cal-content">
        {/* Top Bar: Month/Year Left + Unified Centered Nav & Refresh Pill */}
        <header class="cal-header">
          <div class="cal-header-left">
            <h1 class="cal-month-title">
              {MONTHS_FULL[viewMonth - 1]}{' '}
              <span class="cal-year-num">{viewYear}</span>
            </h1>
          </div>

          <div class="cal-header-center">
            <div class="cal-nav-group" role="toolbar" aria-label="Calendar navigation and refresh">
              <button
                type="button"
                class="cal-nav-btn"
                onClick={function () {
                  shiftYear(-1);
                }}
                title="Previous year"
                aria-label="Previous year"
              >
                <span class="cal-nav-icon" aria-hidden="true">
                  <svg
                    width="14"
                    height="14"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2.1"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    class="ctrl-svg"
                  >
                    <polyline points="11 17.5 5.5 12 11 6.5" />
                    <polyline points="18.5 17.5 13 12 18.5 6.5" />
                  </svg>
                </span>
              </button>
              <button
                type="button"
                class="cal-nav-btn"
                onClick={function () {
                  animateMonthShift(-1);
                }}
                title="Previous month"
                aria-label="Previous month"
              >
                <span class="cal-nav-icon" aria-hidden="true">
                  <svg
                    width="14"
                    height="14"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2.1"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    class="ctrl-svg"
                  >
                    <polyline points="14.75 17.5 9.25 12 14.75 6.5" />
                  </svg>
                </span>
              </button>
              <button
                type="button"
                class={
                  isAtToday
                    ? 'cal-nav-btn cal-nav-today cal-nav-today-dim'
                    : 'cal-nav-btn cal-nav-today'
                }
                onClick={jumpToToday}
                title="Jump to today"
              >
                Today
              </button>
              <button
                type="button"
                class="cal-nav-btn"
                onClick={function () {
                  animateMonthShift(1);
                }}
                title="Next month"
                aria-label="Next month"
              >
                <span class="cal-nav-icon" aria-hidden="true">
                  <svg
                    width="14"
                    height="14"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2.1"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    class="ctrl-svg"
                  >
                    <polyline points="9.25 17.5 14.75 12 9.25 6.5" />
                  </svg>
                </span>
              </button>
              <button
                type="button"
                class="cal-nav-btn"
                onClick={function () {
                  shiftYear(1);
                }}
                title="Next year"
                aria-label="Next year"
              >
                <span class="cal-nav-icon" aria-hidden="true">
                  <svg
                    width="14"
                    height="14"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2.1"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    class="ctrl-svg"
                  >
                    <polyline points="5.5 17.5 11 12 5.5 6.5" />
                    <polyline points="13 17.5 18.5 12 13 6.5" />
                  </svg>
                </span>
              </button>

              <span class="cal-nav-sep" aria-hidden="true" />

              <button
                type="button"
                class="cal-nav-btn cal-nav-refresh"
                onClick={props.onRefresh}
                disabled={props.isRefreshing}
                title="Hard reload & clear cache"
                aria-label="Hard reload and clear cache"
              >
                <span class="cal-nav-icon" aria-hidden="true">
                  <svg
                    width="13"
                    height="13"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2.1"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    class={props.isRefreshing ? 'ctrl-svg ctrl-spinning' : 'ctrl-svg'}
                  >
                    <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                    <polyline points="21 3 21 9 15 9" />
                  </svg>
                </span>
              </button>
            </div>
          </div>

          <div class="cal-header-right">
            {loadError ? (
              <span class="cal-status-pill cal-status-warn">Offline ({loadError})</span>
            ) : nextTrip && nextTripInfo ? (
              <button
                type="button"
                class={
                  nextTripInfo.isOngoing
                    ? 'cal-trip-pill cal-trip-pill-ongoing'
                    : nextTripInfo.isSoon
                      ? 'cal-trip-pill cal-trip-pill-soon'
                      : 'cal-trip-pill'
                }
                onClick={function () {
                  if (nextTrip) jumpToTrip(nextTrip);
                }}
                title={
                  nextTrip.title +
                  ' (' +
                  nextTrip.startDate +
                  (nextTrip.endDate !== nextTrip.startDate ? ' – ' + nextTrip.endDate : '') +
                  ')'
                }
              >
                <svg
                  width="13"
                  height="13"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  class="cal-trip-icon"
                  aria-hidden="true"
                >
                  <path d="M17.8 19.2L16 11l3.5-3.5C21 6 21.5 4 21 3c-1-.5-3 0-4.5 1.5L13 8 4.8 6.2c-.5-.1-.9.1-1.1.5l-.3.5c-.2.5-.1 1 .3 1.3L9 12l-2 3H4l-1 1 3 2 2 3 1-1v-3l3-2 3.5 5.3c.3.4.8.5 1.3.3l.5-.2c.4-.3.6-.7.5-1.2z" />
                </svg>
                <span class="cal-trip-countdown">{nextTripInfo.badge}</span>
                <span class="cal-trip-sep" aria-hidden="true">·</span>
                <span class="cal-trip-name">{nextTrip.displayName || nextTrip.title}</span>
                {nextTripInfo.dateLabel ? (
                  <span class="cal-trip-date">{nextTripInfo.dateLabel}</span>
                ) : null}
              </button>
            ) : nextHoliday && nextHolidayInfo ? (
              <button
                type="button"
                class={
                  nextHolidayInfo.isOngoing
                    ? 'cal-trip-pill cal-trip-pill-ongoing'
                    : nextHolidayInfo.isSoon
                      ? 'cal-trip-pill cal-trip-pill-soon'
                      : 'cal-trip-pill cal-trip-pill-holiday'
                }
                onClick={function () {
                  if (nextHoliday) jumpToDateKey(nextHoliday.dateKey);
                }}
                title={nextHoliday.title + ' (' + nextHoliday.dateKey + ')'}
              >
                <svg
                  width="13"
                  height="13"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  class="cal-trip-icon"
                  aria-hidden="true"
                >
                  <polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" />
                </svg>
                <span class="cal-trip-countdown">{nextHolidayInfo.badge}</span>
                <span class="cal-trip-sep" aria-hidden="true">·</span>
                <span class="cal-trip-name">{nextHoliday.title}</span>
                {nextHolidayInfo.dateLabel ? (
                  <span class="cal-trip-date">{nextHolidayInfo.dateLabel}</span>
                ) : null}
              </button>
            ) : !isConfigured ? (
              <span class="cal-status-pill">Holidays · Local</span>
            ) : null}
          </div>
        </header>

        {/* Main Split Body: Left Month Grid (~60%) + Right Selected Day Agenda & Calendar Toggles (~40%) */}
        <div class="cal-body">
          <section
            class={isLoading ? 'cal-month-card cal-loading' : 'cal-month-card'}
            aria-label="Month view"
            onTouchStart={handleMonthTouchStart}
            onTouchMove={handleMonthTouchMove}
            onTouchEnd={handleMonthTouchEnd}
            onTouchCancel={handleMonthTouchCancel}
            onMouseDown={handleMonthMouseDown}
            onMouseMove={handleMonthMouseMove}
            onMouseUp={handleMonthMouseUp}
            onMouseLeave={handleMonthMouseUp}
            onWheel={handleMonthWheel}
          >
            <div class="cal-weekdays-row">
              {WEEKDAYS_MON_START.map(function (wd, idx) {
                return (
                  <div
                    key={wd}
                    class={
                      idx >= 5
                        ? 'cal-weekday-label cal-weekday-weekend'
                        : 'cal-weekday-label'
                    }
                  >
                    {wd}
                  </div>
                );
              })}
            </div>

            <div class="cal-weeks-viewport" ref={weeksViewportRef}>
              <div class="cal-weeks-track" ref={weeksTrackRef}>
                {monthModels.map(function (model, panelIdx) {
                  var isCenter = panelIdx === 1;
                  var panelClass = 'cal-weeks-wrap cal-weeks-panel';
                  if (isCenter && slideDir === 'next') panelClass += ' cal-weeks-slide-next';
                  if (isCenter && slideDir === 'prev') panelClass += ' cal-weeks-slide-prev';
                  if (!isCenter) panelClass += ' cal-weeks-side';
                  return (
                    <MonthPanel
                      key={String(model.year) + '-' + String(model.month)}
                      model={model}
                      className={panelClass}
                      isCenter={isCenter}
                      selectedDateKey={isCenter ? selectedDateKey : ''}
                      showLunar={showLunar}
                      onSelect={selectDayStable}
                    />
                  );
                })}
              </div>
            </div>
          </section>

          {/* Right Column: Selected Day Card (top) + Separate Calendars Card (bottom) */}
          <div class="cal-right-col">
            <section class="cal-day-card" aria-label="Selected day agenda">
              <div class="cal-day-header">
                <div class="cal-day-eyebrow-row">
                  <span class="cal-day-weekday">{selWeekday}</span>
                  {selRelative ? (
                    <span
                      class={
                        selectedDateKey === today.dateKey
                          ? 'cal-rel-pill cal-rel-today'
                          : 'cal-rel-pill'
                      }
                    >
                      {selRelative}
                    </span>
                  ) : null}
                </div>

                <div class="cal-day-date-title">
                  {MONTHS_SHORT[selParts.month - 1]} {selParts.day}, {selParts.year}
                </div>

                <div class="cal-day-sub-row">
                  {selLunar ? (
                    <span
                      class={
                        selLunar.isFestival
                          ? 'cal-day-lunar cal-lunar-fest'
                          : selLunar.isSolarTerm
                            ? 'cal-day-lunar cal-lunar-term'
                            : 'cal-day-lunar'
                      }
                    >
                      {selLunar.fullLabel}
                    </span>
                  ) : null}
                  <span class="cal-day-count">
                    {selEvents.length === 0
                      ? 'No events'
                      : selEvents.length === 1
                        ? '1 event'
                        : String(selEvents.length) + ' events'}
                  </span>
                </div>
              </div>

              {upNextInfo ? (
                <div
                  class={
                    upNextInfo.isNow
                      ? 'cal-upnext-bar cal-upnext-now'
                      : upNextInfo.isSoon
                        ? 'cal-upnext-bar cal-upnext-soon'
                        : 'cal-upnext-bar'
                  }
                >
                  <span class="cal-upnext-dot" aria-hidden="true" />
                  <span class="cal-upnext-badge">{upNextInfo.badge}</span>
                  <span class="cal-upnext-title">{upNextInfo.event.title}</span>
                </div>
              ) : null}

              <div class="cal-day-list">
                {selAllDay.length > 0 ? (
                  <div class="cal-allday-group">
                    {selAllDay.map(function (ev) {
                      return (
                        <div
                          key={ev.id}
                          class={
                            ev.isHoliday
                              ? 'cal-allday-item cal-allday-holiday'
                              : 'cal-allday-item'
                          }
                          style={
                            ev.isHoliday
                              ? undefined
                              : { borderLeftColor: ev.color || '#38bdf8' }
                          }
                        >
                          <span class="cal-allday-badge">
                            {ev.isHoliday ? 'Holiday' : 'All Day'}
                          </span>
                          <span class="cal-allday-title">{ev.title}</span>
                        </div>
                      );
                    })}
                  </div>
                ) : null}

                {selTimed.length > 0 ? (
                  <div class="cal-timed-group">
                    {selTimed.map(function (ev) {
                      var isNow =
                        selectedDateKey === today.dateKey &&
                        props.nowMs >= ev.startMs &&
                        props.nowMs < ev.endMs;
                      var isPast =
                        selectedDateKey === today.dateKey && props.nowMs >= ev.endMs;

                      var itemClass = 'cal-event-item';
                      if (isNow) itemClass += ' cal-event-now';
                      if (isPast) itemClass += ' cal-event-past';

                      return (
                        <div
                          key={ev.id}
                          class={itemClass}
                          style={{ borderLeftColor: ev.color || '#38bdf8' }}
                        >
                          <div class="cal-event-time-row">
                            <span class="cal-event-time">
                              {formatEventTimeRange(ev, props.timeFormat)}
                            </span>
                            {isNow ? <span class="cal-now-pill">NOW</span> : null}
                            {multiCal && ev.calendarName ? (
                              <span class="cal-event-cal">{ev.calendarName}</span>
                            ) : null}
                          </div>
                          <div class="cal-event-title">{ev.title}</div>
                          {ev.location ? (
                            <div class="cal-event-loc">{ev.location}</div>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                ) : null}

                {selAllDay.length === 0 && selTimed.length === 0 ? (
                  <div class="cal-empty-day">
                    <div class="cal-empty-title">Clear day</div>
                    <div class="cal-empty-sub">
                      {!isConfigured
                        ? 'Set CALENDAR_ICS_URLS in Vercel Env Vars (or .env.local) to sync your private calendar.'
                        : 'No events scheduled'}
                    </div>
                  </div>
                ) : null}
              </div>
            </section>

            {/* Separate Calendars Card (one calendar per row) */}
            {calendars.length > 0 ? (
              <section
                class="cal-sources-card"
                role="group"
                aria-label="Toggle calendars"
              >
                {calendars.map(function (cal) {
                  var isHidden = Boolean(hiddenCals[cal.id]);
                  return (
                    <div
                      key={cal.id}
                      role="button"
                      tabIndex={0}
                      class={
                        isHidden
                          ? 'cal-toggle-row cal-toggle-row-off'
                          : 'cal-toggle-row'
                      }
                      aria-pressed={!isHidden}
                      onClick={function () {
                        handleToggleCalendar(cal.id);
                      }}
                      onKeyDown={function (evKey: KeyboardEvent) {
                        if (evKey.key === 'Enter' || evKey.key === ' ') {
                          evKey.preventDefault();
                          handleToggleCalendar(cal.id);
                        }
                      }}
                    >
                      <span
                        class="cal-toggle-dot"
                        style={
                          isHidden
                            ? {
                                borderColor: cal.color || '#38bdf8',
                                backgroundColor: 'transparent',
                              }
                            : {
                                borderColor: cal.color || '#38bdf8',
                                backgroundColor: cal.color || '#38bdf8',
                              }
                        }
                      />
                      <span class="cal-toggle-name">{cal.name}</span>
                    </div>
                  );
                })}
              </section>
            ) : null}
          </div>
        </div>
      </div>
    </div>
  );
}
