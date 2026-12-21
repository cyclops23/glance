import { useEffect, useRef, useState } from 'preact/hooks';
import type {
  SonosFavorite,
  SonosFavoritesResponse,
  SonosSpeakerState,
  SonosStateResponse,
  SonosTransportState,
} from '../types';

var SONOS_POLL_MS = 5000;
var VOLUME_THROTTLE_MS = 300;
var FAVORITES_TTL_MS = 60 * 1000;

interface SonosDashboardProps {
  isActive: boolean;
  preload?: boolean;
  onUnauthorized?: () => void;
  onHoldRotation?: (hold: boolean) => void;
}

interface SpeakerOverride {
  transportState?: SonosTransportState;
  volume?: number;
  muted?: boolean;
}

type OverrideMap = { [name: string]: SpeakerOverride };
type StringMap = { [name: string]: string };
type NumberMap = { [name: string]: number };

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

// Copies a map and sets (or with undefined, removes) one key
function withKey<T>(prev: { [k: string]: T }, key: string, value: T | undefined): { [k: string]: T } {
  var next: { [k: string]: T } = {};
  for (var k in prev) {
    if (Object.prototype.hasOwnProperty.call(prev, k) && k !== key) next[k] = prev[k];
  }
  if (value !== undefined) next[key] = value;
  return next;
}

// Short stable hash so the art URL changes when the track changes
function hashText(s: string): string {
  var h = 5381;
  for (var i = 0; i < s.length; i++) {
    h = ((h << 5) + h + s.charCodeAt(i)) | 0;
  }
  return (h >>> 0).toString(36);
}

// Album art, or a speaker placeholder when there is no image or it fails to load
function Art(props: { src: string; cls: string }) {
  var _failedState = useState<boolean>(false);
  var failed = _failedState[0];
  var setFailed = _failedState[1];
  if (!props.src || failed) {
    return (
      <div class={props.cls + ' sonos-art-empty'} aria-hidden="true">
        <svg viewBox="0 0 24 24" width="40%" height="40%" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
          <path d="M9 18V5l12-2v13" />
          <circle cx="6" cy="18" r="3" />
          <circle cx="18" cy="16" r="3" />
        </svg>
      </div>
    );
  }
  return (
    <div class={props.cls}>
      <img
        src={props.src}
        alt=""
        onError={function () {
          setFailed(true);
        }}
      />
    </div>
  );
}

// Inline SVG for the transport and volume buttons
function Icon(props: { name: string }) {
  var n = props.name;
  return (
    <svg viewBox="0 0 24 24" width="22" height="22" fill="currentColor" aria-hidden="true">
      {n === 'play' ? <path d="M8 5.5v13l10.5-6.5z" /> : null}
      {n === 'pause' ? <path d="M7 5h3.5v14H7zM13.5 5H17v14h-3.5z" /> : null}
      {n === 'next' ? <path d="M6 6v12l8.5-6zM15.5 6H18v12h-2.5z" /> : null}
      {n === 'previous' ? <path d="M18 6v12l-8.5-6zM6 6h2.5v12H6z" /> : null}
      {n === 'volume' ? <path d="M4 9.5h3.5L12 5.5v13l-4.5-4H4zM15 8.5c1.2 1 1.8 2.2 1.8 3.5s-.6 2.5-1.8 3.5l-1-1.1c.8-.7 1.3-1.5 1.3-2.4s-.5-1.7-1.3-2.4zM17.3 6c1.9 1.6 2.9 3.6 2.9 6s-1 4.4-2.9 6l-1-1.1c1.5-1.4 2.4-3 2.4-4.9s-.9-3.5-2.4-4.9z" /> : null}
      {n === 'muted' ? <path d="M4 9.5h3.5L12 5.5v13l-4.5-4H4zM14.6 9.1l1.1-1.1 2.3 2.3 2.3-2.3 1.1 1.1-2.3 2.3 2.3 2.3-1.1 1.1-2.3-2.3-2.3 2.3-1.1-1.1 2.3-2.3z" /> : null}
      {n === 'list' ? <path d="M4 6h11v2H4zM4 11h11v2H4zM4 16h7v2H4zM17 13.5v-7.5h4v2h-2v7.3a2.5 2.5 0 1 1-2-2.45z" /> : null}
    </svg>
  );
}

export function SonosDashboard(props: SonosDashboardProps) {
  var _dataState = useState<SonosStateResponse | null>(null);
  var data = _dataState[0];
  var setData = _dataState[1];

  var _errorState = useState<string | null>(null);
  var loadError = _errorState[0];
  var setLoadError = _errorState[1];

  var _overrideState = useState<OverrideMap>({});
  var overrides = _overrideState[0];
  var setOverrides = _overrideState[1];

  var _dragState = useState<NumberMap>({});
  var dragVolume = _dragState[0];
  var setDragVolume = _dragState[1];

  var _cardErrorState = useState<StringMap>({});
  var cardErrors = _cardErrorState[0];
  var setCardErrors = _cardErrorState[1];

  var _pickerState = useState<string | null>(null);
  var picker = _pickerState[0];
  var setPicker = _pickerState[1];

  var _favState = useState<SonosFavoritesResponse | null>(null);
  var favorites = _favState[0];
  var setFavorites = _favState[1];

  var _favLoadingState = useState<boolean>(false);
  var favLoading = _favLoadingState[0];
  var setFavLoading = _favLoadingState[1];

  var _pickerErrorState = useState<string | null>(null);
  var pickerError = _pickerErrorState[0];
  var setPickerError = _pickerErrorState[1];

  var _startingState = useState<string | null>(null);
  var starting = _startingState[0];
  var setStarting = _startingState[1];

  var hasPreloadedRef = useRef<boolean>(false);
  var pollTimerRef = useRef<number | null>(null);
  var lastFetchMsRef = useRef<number>(0);
  var fetchSeqRef = useRef<number>(0);
  var pendingRef = useRef<NumberMap>({});
  var favFetchedMsRef = useRef<number>(0);
  var volTimerRef = useRef<{ [name: string]: number }>({});
  var volLastSentMsRef = useRef<NumberMap>({});
  var volQueuedRef = useRef<NumberMap>({});

  // Loads the state of every speaker
  function fetchState(): Promise<void> {
    var seq = fetchSeqRef.current + 1;
    fetchSeqRef.current = seq;
    return fetch('/api/sonos?action=state', { cache: 'no-cache', credentials: 'same-origin' })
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
      .then(function (json: SonosStateResponse | null) {
        if (!json || seq !== fetchSeqRef.current) return;
        lastFetchMsRef.current = Date.now();
        setData(json);
        setLoadError(null);
        setOverrides(function (prev) {
          var next: OverrideMap = {};
          for (var k in prev) {
            if (Object.prototype.hasOwnProperty.call(prev, k) && pendingRef.current[k] > 0) next[k] = prev[k];
          }
          return next;
        });
      })
      .catch(function (err) {
        if (seq !== fetchSeqRef.current) return;
        setLoadError(err && err.message ? String(err.message) : 'Network error');
      });
  }

  // Sends one control command and resolves to an error message, or '' on success
  function sendCommand(name: string, command: string, value?: number | boolean, itemId?: string): Promise<string> {
    var body: { speaker: string; command: string; value?: number | boolean; itemId?: string } = {
      speaker: name,
      command: command,
    };
    if (value !== undefined) body.value = value;
    if (itemId !== undefined) body.itemId = itemId;
    pendingRef.current[name] = (pendingRef.current[name] || 0) + 1;
    function done(msg: string) {
      pendingRef.current[name] = Math.max(0, (pendingRef.current[name] || 1) - 1);
      return msg;
    }
    return fetch('/api/sonos?action=control', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
      .then(function (resp) {
        if (resp.status === 401) {
          if (props.onUnauthorized) props.onUnauthorized();
          return done('Passcode required');
        }
        if (resp.ok) return done('');
        return readError(resp).then(done);
      })
      .catch(function () {
        return done('Network error');
      });
  }

  // Applies an optimistic change, sends it, then refreshes or reverts with an error
  function runCommand(name: string, command: string, value?: number | boolean, optimistic?: SpeakerOverride) {
    setCardErrors(function (prev) {
      return withKey(prev, name, undefined);
    });
    if (optimistic) {
      setOverrides(function (prev) {
        var merged: SpeakerOverride = {};
        var old = prev[name];
        if (old) {
          merged.transportState = old.transportState;
          merged.volume = old.volume;
          merged.muted = old.muted;
        }
        if (optimistic.transportState !== undefined) merged.transportState = optimistic.transportState;
        if (optimistic.volume !== undefined) merged.volume = optimistic.volume;
        if (optimistic.muted !== undefined) merged.muted = optimistic.muted;
        return withKey(prev, name, merged);
      });
    }
    return sendCommand(name, command, value).then(function (msg) {
      if (msg) {
        setOverrides(function (prev) {
          return withKey(prev, name, undefined);
        });
        setCardErrors(function (prev) {
          return withKey(prev, name, msg);
        });
      }
      fetchState();
      return msg;
    });
  }

  // Sends the queued volume for a speaker, at most every VOLUME_THROTTLE_MS while dragging
  function flushVolume(name: string, isRelease: boolean) {
    var timers = volTimerRef.current;
    if (timers[name] !== undefined) {
      window.clearTimeout(timers[name]);
      delete timers[name];
    }
    var v = volQueuedRef.current[name];
    if (v === undefined) return;
    delete volQueuedRef.current[name];
    volLastSentMsRef.current[name] = Date.now();
    if (isRelease) {
      runCommand(name, 'volume', v, { volume: v });
      return;
    }
    sendCommand(name, 'volume', v).then(function (msg) {
      if (msg) {
        setCardErrors(function (prev) {
          return withKey(prev, name, msg);
        });
      }
    });
  }

  // Tracks the slider while dragging and throttles the commands it sends
  function handleVolumeInput(name: string, v: number) {
    setDragVolume(function (prev) {
      return withKey(prev, name, v);
    });
    volQueuedRef.current[name] = v;
    if (volTimerRef.current[name] !== undefined) return;
    var wait = VOLUME_THROTTLE_MS - (Date.now() - (volLastSentMsRef.current[name] || 0));
    if (wait <= 0) {
      flushVolume(name, false);
      return;
    }
    volTimerRef.current[name] = window.setTimeout(function () {
      delete volTimerRef.current[name];
      flushVolume(name, false);
    }, wait);
  }

  // Sends the final volume when the slider is released
  function handleVolumeRelease(name: string, v: number) {
    volQueuedRef.current[name] = v;
    setOverrides(function (prev) {
      var merged: SpeakerOverride = { volume: v };
      var old = prev[name];
      if (old) {
        merged.transportState = old.transportState;
        merged.muted = old.muted;
      }
      return withKey(prev, name, merged);
    });
    setDragVolume(function (prev) {
      return withKey(prev, name, undefined);
    });
    flushVolume(name, true);
  }

  // Loads favorites and playlists unless a recent copy is already here
  function loadFavorites() {
    if (favorites && Date.now() - favFetchedMsRef.current < FAVORITES_TTL_MS) return;
    setFavLoading(true);
    fetch('/api/sonos?action=favorites', { cache: 'no-cache', credentials: 'same-origin' })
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
      .then(function (json: SonosFavoritesResponse | null) {
        setFavLoading(false);
        if (!json) return;
        favFetchedMsRef.current = Date.now();
        setFavorites(json);
      })
      .catch(function (err) {
        setFavLoading(false);
        setPickerError(err && err.message ? String(err.message) : 'Network error');
      });
  }

  // Opens the favorites list for one speaker
  function openPicker(name: string) {
    setPicker(name);
    setPickerError(null);
    setStarting(null);
    loadFavorites();
  }

  // Closes the favorites list
  function closePicker() {
    setPicker(null);
    setPickerError(null);
    setStarting(null);
  }

  // Starts a favorite or playlist on the open speaker
  function playItem(item: SonosFavorite) {
    var name = picker;
    if (!name || starting) return;
    setStarting(item.id);
    setPickerError(null);
    sendCommand(name, 'play-item', undefined, item.id).then(function (msg) {
      setStarting(null);
      if (msg) {
        setPickerError(msg);
        return;
      }
      closePicker();
      fetchState();
    });
  }

  useEffect(
    function () {
      if (!props.preload || props.isActive || hasPreloadedRef.current) return;
      hasPreloadedRef.current = true;
      fetchState();
    },
    [props.preload, props.isActive]
  );

  useEffect(
    function () {
      if (!props.isActive) {
        setPicker(null);
        return;
      }
      var cancelled = false;
      function schedulePoll() {
        if (cancelled) return;
        if (pollTimerRef.current !== null) window.clearTimeout(pollTimerRef.current);
        pollTimerRef.current = window.setTimeout(function () {
          fetchState().then(schedulePoll);
        }, SONOS_POLL_MS);
      }
      if (lastFetchMsRef.current > 0 && Date.now() - lastFetchMsRef.current < 2000) {
        schedulePoll();
      } else {
        fetchState().then(schedulePoll);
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

  var hold = props.isActive && picker !== null;
  useEffect(
    function () {
      if (props.onHoldRotation) props.onHoldRotation(hold);
    },
    [hold]
  );

  useEffect(function () {
    return function () {
      var timers = volTimerRef.current;
      for (var k in timers) {
        if (Object.prototype.hasOwnProperty.call(timers, k)) window.clearTimeout(timers[k]);
      }
    };
  }, []);

  var speakers: SonosSpeakerState[] = data ? data.speakers : [];
  var notConfigured = data !== null && !data.configured;
  var favItems = favorites ? favorites.items : [];
  var favList: SonosFavorite[] = [];
  var playlistList: SonosFavorite[] = [];
  for (var fi = 0; fi < favItems.length; fi++) {
    if (favItems[fi].kind === 'playlist') playlistList.push(favItems[fi]);
    else favList.push(favItems[fi]);
  }

  // Renders one row of the favorites list
  function renderItem(item: SonosFavorite) {
    var src = item.hasArt ? '/api/sonos?action=art&item=' + encodeURIComponent(item.id) : '';
    return (
      <li key={item.id}>
        <button
          type="button"
          class={starting === item.id ? 'sonos-item sonos-item-busy' : 'sonos-item'}
          disabled={starting !== null}
          onClick={function () {
            playItem(item);
          }}
        >
          <Art key={src} src={src} cls="sonos-item-art" />
          <span class="sonos-item-title">{item.title}</span>
          <span class="sonos-item-go">{starting === item.id ? 'Starting…' : ''}</span>
        </button>
      </li>
    );
  }

  return (
    <div class="sonos-slide">
      <div class="dashboard-content sonos-content">
        <header class="sonos-header">
          <h1 class="sonos-title">Sonos</h1>
          <span class="sonos-tag">Speakers</span>
          {loadError && speakers.length > 0 ? <span class="sonos-header-error">{loadError}</span> : null}
        </header>

        {notConfigured ? (
          <div class="sonos-setup">
            <div class="sonos-setup-title">{data && data.error ? 'Sonos speakers misconfigured' : 'Sonos not configured'}</div>
            {data && data.error ? (
              <div class="sonos-setup-hint">
                Use comma separated <code>Name=IP</code> pairs with private LAN addresses, for example{' '}
                <code>Kitchen=192.168.1.20,Den=192.168.1.21</code> (up to 16 speakers, no hostnames).
              </div>
            ) : (
              <div class="sonos-setup-hint">
                Set <code>SONOS_SPEAKERS</code> (for example <code>Kitchen=192.168.1.20</code>) in the server
                environment and turn on <code>slides.sonos</code> in the dashboard config.
              </div>
            )}
          </div>
        ) : speakers.length === 0 ? (
          <div class="sonos-setup">
            <div class="sonos-setup-title">{loadError ? 'Sonos unavailable' : 'Loading speakers…'}</div>
            {loadError ? <div class="sonos-setup-hint">{loadError}</div> : null}
          </div>
        ) : (
          <div class={speakers.length === 1 ? 'sonos-scroll sonos-grid sonos-grid-single' : 'sonos-scroll sonos-grid'}>
            {speakers.map(function (sp) {
              var o = overrides[sp.name] || {};
              var state = o.transportState !== undefined ? o.transportState : sp.transportState;
              var volume = dragVolume[sp.name] !== undefined ? dragVolume[sp.name] : o.volume !== undefined ? o.volume : sp.volume;
              var muted = o.muted !== undefined ? o.muted : sp.muted;
              var playing = state === 'playing' || state === 'transitioning';
              var artSrc = sp.reachable && sp.hasArt
                ? '/api/sonos?action=art&speaker=' + encodeURIComponent(sp.name) + '&v=' + hashText(sp.title + '|' + sp.artist + '|' + sp.album)
                : '';
              var sub = sp.artist && sp.album ? sp.artist + ' · ' + sp.album : sp.artist || sp.album;
              var title = !sp.reachable ? 'Not responding' : sp.title || (state === 'stopped' ? 'Nothing playing' : 'Unknown track');
              var off = !sp.reachable;
              var err = cardErrors[sp.name];
              return (
                <article key={sp.name} class={off ? 'sonos-card sonos-card-off' : 'sonos-card'}>
                  <div class="sonos-card-top">
                    <Art key={artSrc} src={artSrc} cls="sonos-art" />
                    <div class="sonos-meta">
                      <div class="sonos-speaker">
                        <span class={playing && !off ? 'sonos-dot sonos-dot-on' : 'sonos-dot'} />
                        {sp.name}
                      </div>
                      <div class="sonos-track">{title}</div>
                      {sub && !off ? <div class="sonos-sub">{sub}</div> : null}
                      {err ? <div class="sonos-error">{err}</div> : null}
                    </div>
                  </div>
                  <div class="sonos-controls">
                    <button
                      type="button"
                      class="sonos-btn"
                      disabled={off}
                      aria-label={'Previous track on ' + sp.name}
                      onClick={function () {
                        runCommand(sp.name, 'previous');
                      }}
                    >
                      <Icon name="previous" />
                    </button>
                    <button
                      type="button"
                      class="sonos-btn sonos-btn-main"
                      disabled={off}
                      aria-label={(playing ? 'Pause ' : 'Play ') + sp.name}
                      onClick={function () {
                        if (playing) runCommand(sp.name, 'pause', undefined, { transportState: 'paused' });
                        else runCommand(sp.name, 'play', undefined, { transportState: 'playing' });
                      }}
                    >
                      <Icon name={playing ? 'pause' : 'play'} />
                    </button>
                    <button
                      type="button"
                      class="sonos-btn"
                      disabled={off}
                      aria-label={'Next track on ' + sp.name}
                      onClick={function () {
                        runCommand(sp.name, 'next');
                      }}
                    >
                      <Icon name="next" />
                    </button>
                    <button
                      type="button"
                      class="sonos-pick"
                      disabled={off}
                      aria-label={'Choose something to play on ' + sp.name}
                      onClick={function () {
                        openPicker(sp.name);
                      }}
                    >
                      <Icon name="list" />
                      <span class="sonos-pick-label">Play</span>
                    </button>
                  </div>
                  <div class="sonos-volume-row">
                    <button
                      type="button"
                      class={muted ? 'sonos-mute sonos-mute-on' : 'sonos-mute'}
                      disabled={off}
                      aria-label={(muted ? 'Unmute ' : 'Mute ') + sp.name}
                      aria-pressed={muted}
                      onClick={function () {
                        runCommand(sp.name, 'mute', !muted, { muted: !muted });
                      }}
                    >
                      <Icon name={muted ? 'muted' : 'volume'} />
                    </button>
                    <input
                      class="sonos-volume"
                      type="range"
                      min={0}
                      max={100}
                      step={1}
                      value={String(volume)}
                      disabled={off}
                      aria-label={'Volume for ' + sp.name}
                      onInput={function (e) {
                        handleVolumeInput(sp.name, parseInt((e.currentTarget as HTMLInputElement).value, 10) || 0);
                      }}
                      onChange={function (e) {
                        handleVolumeRelease(sp.name, parseInt((e.currentTarget as HTMLInputElement).value, 10) || 0);
                      }}
                    />
                    <span class="sonos-volume-value">{off ? '–' : String(volume)}</span>
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </div>

      {picker !== null ? (
        <div
          class="sonos-picker-backdrop"
          onClick={function (e) {
            if (e.target === e.currentTarget) closePicker();
          }}
        >
          <div class="sonos-picker" role="dialog" aria-label={'Play on ' + picker}>
            <div class="sonos-picker-head">
              <div class="sonos-picker-title">Play on {picker}</div>
              <button type="button" class="sonos-picker-close" aria-label="Close" onClick={closePicker}>
                ×
              </button>
            </div>
            {pickerError ? <div class="sonos-picker-error">{pickerError}</div> : null}
            <div class="sonos-scroll sonos-picker-list">
              {favLoading && favItems.length === 0 ? <div class="sonos-note">Loading favorites…</div> : null}
              {!favLoading && favorites && favItems.length === 0 ? (
                <div class="sonos-note">No Sonos Favorites or playlists yet. Add some in the Sonos app.</div>
              ) : null}
              {favList.length > 0 ? <div class="sonos-picker-section">Favorites</div> : null}
              {favList.length > 0 ? <ul class="sonos-items">{favList.map(renderItem)}</ul> : null}
              {playlistList.length > 0 ? <div class="sonos-picker-section">Playlists</div> : null}
              {playlistList.length > 0 ? <ul class="sonos-items">{playlistList.map(renderItem)}</ul> : null}
            </div>
          </div>
        </div>
      ) : null}
    </div>
  );
}
