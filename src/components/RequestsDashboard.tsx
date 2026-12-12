import { useEffect, useRef, useState } from 'preact/hooks';
import type {
  RequestsAvailability,
  RequestsItem,
  RequestsMedia,
  RequestsRecentResponse,
  RequestsSearchResponse,
} from '../types';
import { formatTimeAgo } from '../utils/time';
import { TopControls } from './TopControls';

var REQUESTS_POLL_MS = 2 * 60 * 1000;
var MAX_QUERY_LENGTH = 100;

interface RequestsDashboardProps {
  isActive: boolean;
  preload?: boolean;
  nowMs: number;
  idleResetSeconds: number;
  activityTick: number;
  isRefreshing: boolean;
  onRefresh: () => void;
  onUnauthorized?: () => void;
  onHoldRotation?: (hold: boolean) => void;
}

interface SendState {
  phase: 'sending' | 'done' | 'error';
  message: string;
}

// Reads the safe error text the server returns, or falls back to the HTTP status
function readError(resp: Response): Promise<string> {
  return resp
    .json()
    .then(function (json: { error?: string } | null) {
      return json && json.error ? String(json.error) : 'HTTP ' + String(resp.status);
    })
    .catch(function () {
      return 'HTTP ' + String(resp.status);
    });
}

// Builds the same-origin poster proxy URL for a validated TMDB poster path
function posterURL(path: string): string {
  return '/api/requests?action=poster&path=' + encodeURIComponent(path);
}

// Short label for an availability badge, or '' when the title is not on the server
function availabilityText(a: RequestsAvailability): string {
  if (a === 'available') return 'Available';
  if (a === 'partial') return 'Partially available';
  if (a === 'processing') return 'Processing';
  if (a === 'pending') return 'Requested';
  return '';
}

// Status line for an entry in the recent requests list
function requestStatusText(item: RequestsItem): string {
  if (item.status === 'declined') return 'Declined';
  if (item.status === 'failed') return 'Failed';
  if (item.status === 'pending') return 'Pending approval';
  if (item.availability === 'available' || item.status === 'completed') return 'Available';
  if (item.availability === 'partial') return 'Partially available';
  if (item.availability === 'processing') return 'Processing';
  return 'Approved';
}

// Small poster with a lettered fallback tile when there is no image or it fails to load
function Poster(props: { path: string; title: string; small?: boolean }) {
  var _failedState = useState<boolean>(false);
  var failed = _failedState[0];
  var setFailed = _failedState[1];
  var cls = props.small ? 'requests-poster requests-poster-small' : 'requests-poster';
  if (!props.path || failed) {
    return (
      <div class={cls + ' requests-poster-fallback'} aria-hidden="true">
        <span class="requests-poster-letter">{(props.title || '?').charAt(0).toUpperCase()}</span>
      </div>
    );
  }
  return (
    <div class={cls}>
      <img
        src={posterURL(props.path)}
        alt=""
        loading="lazy"
        onError={function () {
          setFailed(true);
        }}
      />
    </div>
  );
}

export function RequestsDashboard(props: RequestsDashboardProps) {
  var _recentState = useState<RequestsRecentResponse | null>(null);
  var recent = _recentState[0];
  var setRecent = _recentState[1];

  var _recentErrorState = useState<string | null>(null);
  var recentError = _recentErrorState[0];
  var setRecentError = _recentErrorState[1];

  var _queryState = useState<string>('');
  var query = _queryState[0];
  var setQuery = _queryState[1];

  var _focusState = useState<boolean>(false);
  var focused = _focusState[0];
  var setFocused = _focusState[1];

  var _searchingState = useState<boolean>(false);
  var searching = _searchingState[0];
  var setSearching = _searchingState[1];

  var _searchErrorState = useState<string | null>(null);
  var searchError = _searchErrorState[0];
  var setSearchError = _searchErrorState[1];

  var _resultsState = useState<RequestsSearchResponse | null>(null);
  var results = _resultsState[0];
  var setResults = _resultsState[1];

  var _sendState = useState<{ [key: string]: SendState }>({});
  var sends = _sendState[0];
  var setSends = _sendState[1];

  var inputRef = useRef<HTMLInputElement | null>(null);
  var hasPreloadedRef = useRef<boolean>(false);
  var lastFetchMsRef = useRef<number>(0);
  var pollTimerRef = useRef<number | null>(null);
  var searchSeqRef = useRef<number>(0);

  // Loads the recent requests list
  function fetchRecent() {
    return fetch('/api/requests', { cache: 'no-cache', credentials: 'same-origin' })
      .then(function (resp) {
        if (resp.status === 401) {
          if (props.onUnauthorized) props.onUnauthorized();
          return null;
        }
        if (!resp.ok) {
          return readError(resp).then(function (msg) {
            throw new Error(msg);
          });
        }
        return resp.json();
      })
      .then(function (json: RequestsRecentResponse | null) {
        if (!json) return json;
        lastFetchMsRef.current = Date.now();
        setRecent(json);
        setRecentError(null);
        return json;
      })
      .catch(function (err) {
        setRecentError(err && err.message ? String(err.message) : 'Network error');
        return null;
      });
  }

  // Runs a search for the current box text
  function runSearch() {
    var q = query.replace(/^\s+|\s+$/g, '');
    if (!q) return;
    var seq = searchSeqRef.current + 1;
    searchSeqRef.current = seq;
    setSearching(true);
    setSearchError(null);
    fetch('/api/requests?action=search&q=' + encodeURIComponent(q), {
      cache: 'no-cache',
      credentials: 'same-origin',
    })
      .then(function (resp) {
        if (resp.status === 401) {
          if (props.onUnauthorized) props.onUnauthorized();
          return null;
        }
        if (!resp.ok) {
          return readError(resp).then(function (msg) {
            throw new Error(msg);
          });
        }
        return resp.json();
      })
      .then(function (json: RequestsSearchResponse | null) {
        if (seq !== searchSeqRef.current) return;
        setSearching(false);
        if (json) setResults(json);
      })
      .catch(function (err) {
        if (seq !== searchSeqRef.current) return;
        setSearching(false);
        setSearchError(err && err.message ? String(err.message) : 'Network error');
      });
  }

  // Asks the server to create a Jellyseerr request for one search result
  function sendRequest(media: RequestsMedia) {
    var key = media.mediaType + ':' + String(media.id);
    function update(state: SendState) {
      setSends(function (prev) {
        var next: { [key: string]: SendState } = {};
        for (var k in prev) {
          if (Object.prototype.hasOwnProperty.call(prev, k)) next[k] = prev[k];
        }
        next[key] = state;
        return next;
      });
    }
    update({ phase: 'sending', message: '' });
    fetch('/api/requests', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mediaType: media.mediaType, mediaId: media.id }),
    })
      .then(function (resp) {
        if (resp.status === 401) {
          if (props.onUnauthorized) props.onUnauthorized();
          update({ phase: 'error', message: 'Passcode required' });
          return;
        }
        if (resp.ok) {
          update({ phase: 'done', message: '' });
          fetchRecent();
          return;
        }
        return readError(resp).then(function (msg) {
          update({ phase: resp.status === 409 ? 'done' : 'error', message: msg });
        });
      })
      .catch(function () {
        update({ phase: 'error', message: 'Network error' });
      });
  }

  // Empties the search box and results, which also releases the rotation hold
  function clearSearch() {
    searchSeqRef.current += 1;
    setQuery('');
    setResults(null);
    setSearchError(null);
    setSearching(false);
    setSends({});
    if (inputRef.current) inputRef.current.blur();
  }

  useEffect(
    function () {
      if (!props.preload || props.isActive || hasPreloadedRef.current) return;
      hasPreloadedRef.current = true;
      fetchRecent();
    },
    [props.preload, props.isActive]
  );

  useEffect(
    function () {
      if (!props.isActive) {
        if (inputRef.current) inputRef.current.blur();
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
          fetchRecent().then(schedulePoll);
        }, REQUESTS_POLL_MS);
      }
      if (lastFetchMsRef.current > 0 && Date.now() - lastFetchMsRef.current < 30 * 1000) {
        schedulePoll();
      } else {
        fetchRecent().then(schedulePoll);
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

  var hold = props.isActive && (focused || query !== '');
  useEffect(
    function () {
      if (props.onHoldRotation) props.onHoldRotation(hold);
    },
    [hold]
  );

  useEffect(
    function () {
      if (!query && !results) return;
      var id = window.setTimeout(clearSearch, props.idleResetSeconds * 1000);
      return function () {
        window.clearTimeout(id);
      };
    },
    [query, results, props.idleResetSeconds, props.activityTick]
  );

  var configured = recent ? recent.configured : results ? results.configured : true;
  var notConfigured = (recent && !recent.configured) || (results && !results.configured);
  var nowMs = props.nowMs;
  var recentItems = recent ? recent.requests : [];

  return (
    <div class="requests-slide">
      <div class="dashboard-content requests-content">
        <header class="requests-header">
          <div class="requests-header-left">
            <h1 class="requests-title">Requests</h1>
            <span class="requests-tag">Movies &amp; TV</span>
          </div>
          <div class="requests-header-center">
            <TopControls
              isRefreshing={props.isRefreshing}
              showAnim={false}
              showUnits={false}
              onRefresh={props.onRefresh}
            />
          </div>
          <div class="requests-header-right">
            {recent && recent.fetchedAt && configured ? (
              <span class="requests-updated">
                Updated {formatTimeAgo(new Date(recent.fetchedAt).getTime(), nowMs)}
              </span>
            ) : null}
          </div>
        </header>

        {notConfigured ? (
          <div class="requests-setup">
            <div class="requests-setup-title">Requests not configured</div>
            <div class="requests-setup-hint">
              Set <code>JELLYSEERR_URL</code> and <code>JELLYSEERR_API_KEY</code> in the server
              environment and turn on <code>slides.requests</code> in the dashboard config.
            </div>
          </div>
        ) : (
          <div class="requests-body">
            <section class="requests-search-col" aria-label="Search">
              <form
                class="requests-search"
                role="search"
                onSubmit={function (e) {
                  e.preventDefault();
                  if (inputRef.current) inputRef.current.blur();
                  runSearch();
                }}
              >
                <input
                  ref={inputRef}
                  class="requests-input"
                  type="search"
                  value={query}
                  maxLength={MAX_QUERY_LENGTH}
                  placeholder="Search movies and TV shows"
                  aria-label="Search movies and TV shows"
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="off"
                  spellcheck={false}
                  enterKeyHint="search"
                  onInput={function (e) {
                    setQuery((e.currentTarget as HTMLInputElement).value.slice(0, MAX_QUERY_LENGTH));
                  }}
                  onFocus={function () {
                    setFocused(true);
                  }}
                  onBlur={function () {
                    setFocused(false);
                  }}
                />
                {query ? (
                  <button type="button" class="requests-clear" aria-label="Clear search" onClick={clearSearch}>
                    ×
                  </button>
                ) : null}
                <button type="submit" class="requests-search-btn" disabled={searching || !query.replace(/\s+/g, '')}>
                  {searching ? 'Searching…' : 'Search'}
                </button>
              </form>

              <div class="requests-scroll requests-results">
                {searchError ? <div class="requests-note requests-note-error">{searchError}</div> : null}
                {!results && !searchError ? (
                  <div class="requests-note">
                    Search for a movie or show, then press Request to add it to the library.
                  </div>
                ) : null}
                {results && results.results.length === 0 && !searchError ? (
                  <div class="requests-note">No matches for “{results.query}”.</div>
                ) : null}
                {results && results.results.length > 0 ? (
                  <div class="requests-grid">
                    {results.results.map(function (m) {
                      var key = m.mediaType + ':' + String(m.id);
                      var send = sends[key];
                      var badge = availabilityText(m.availability);
                      if (send && send.phase === 'done') badge = 'Requested';
                      var label = 'Request';
                      var disabled = false;
                      if (m.availability === 'available') {
                        label = 'Available';
                        disabled = true;
                      } else if (m.availability === 'processing') {
                        label = 'Processing';
                        disabled = true;
                      } else if (m.availability === 'pending') {
                        label = 'Requested';
                        disabled = true;
                      }
                      if (send && send.phase === 'sending') {
                        label = 'Requesting…';
                        disabled = true;
                      } else if (send && send.phase === 'done') {
                        label = 'Requested';
                        disabled = true;
                      }
                      return (
                        <article key={key} class="requests-tile">
                          <div class="requests-tile-poster">
                            <Poster path={m.posterPath} title={m.title} />
                            {badge ? (
                              <span class={'requests-badge requests-badge-' + (send && send.phase === 'done' ? 'pending' : m.availability)}>
                                {badge}
                              </span>
                            ) : null}
                          </div>
                          <div class="requests-tile-title">{m.title}</div>
                          <div class="requests-tile-meta">
                            {(m.mediaType === 'tv' ? 'TV' : 'Movie') + (m.year ? ' · ' + m.year : '')}
                          </div>
                          <button
                            type="button"
                            class={disabled ? 'requests-btn requests-btn-done' : 'requests-btn'}
                            disabled={disabled}
                            onClick={function () {
                              sendRequest(m);
                            }}
                          >
                            {label}
                          </button>
                          {send && send.message ? (
                            <div class={send.phase === 'error' ? 'requests-tile-msg requests-note-error' : 'requests-tile-msg'}>
                              {send.message}
                            </div>
                          ) : null}
                        </article>
                      );
                    })}
                  </div>
                ) : null}
              </div>
            </section>

            <section class="requests-recent-col" aria-label="Recent requests">
              <div class="requests-recent-head">Recent requests</div>
              <div class="requests-scroll requests-recent">
                {recentItems.length === 0 ? (
                  <div class="requests-note">
                    {recentError ? 'Unavailable · ' + recentError : recent ? 'No requests yet' : 'Loading…'}
                  </div>
                ) : (
                  <ul class="requests-list">
                    {recentItems.map(function (item) {
                      var createdMs = item.createdAt ? new Date(item.createdAt).getTime() : 0;
                      var statusText = requestStatusText(item);
                      return (
                        <li key={'req-' + String(item.id)} class="requests-row">
                          <Poster path={item.posterPath} title={item.title} small={true} />
                          <div class="requests-row-main">
                            <div class="requests-row-title">
                              {item.title}
                              {item.year ? <span class="requests-row-year">{' ' + item.year}</span> : null}
                            </div>
                            <div class="requests-row-meta">
                              {item.requestedBy}
                              {createdMs > 0 ? ' · ' + formatTimeAgo(createdMs, nowMs, true) : ''}
                            </div>
                          </div>
                          <span class={'requests-status requests-status-' + statusText.toLowerCase().replace(/\s+/g, '-')}>
                            {statusText}
                          </span>
                        </li>
                      );
                    })}
                  </ul>
                )}
                {recentItems.length > 0 && recentError ? (
                  <div class="requests-note requests-note-error">{recentError}</div>
                ) : null}
              </div>
            </section>
          </div>
        )}
      </div>
    </div>
  );
}
