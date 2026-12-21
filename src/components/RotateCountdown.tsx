import { useEffect, useState } from 'preact/hooks';

interface RotateCountdownProps {
  targetMs: number;
  visible: boolean;
  paused: boolean;
  light: boolean;
  photos: boolean;
  onResume?: () => void;
}

function calcSecondsLeft(targetMs: number): number {
  if (targetMs <= 0) return 0;
  var remMs = targetMs - Date.now();
  if (remMs <= 0) return 1;
  return Math.max(1, Math.ceil(remMs / 1000));
}

/**
 * Self-contained minimalist auto-rotation countdown pill ("15s", "60s").
 * Ticks its own local state once per second so DashboardShell never re-renders 60x/min.
 */
export function RotateCountdown(props: RotateCountdownProps) {
  var _tickState = useState<number>(0);
  var setTick = _tickState[1];

  useEffect(
    function () {
      if (!props.visible || props.paused || props.targetMs <= 0) {
        return;
      }

      var timerId: number | null = null;

      function scheduleTick() {
        var remMs = props.targetMs - Date.now();
        if (remMs <= 0) {
          return;
        }
        var secs = Math.max(1, Math.ceil(remMs / 1000));
        var nextBoundaryMs = remMs - (secs - 1) * 1000 + 25;
        var delayMs = nextBoundaryMs < 100 ? 100 : nextBoundaryMs;
        timerId = window.setTimeout(function () {
          setTick(function (n) {
            return n + 1;
          });
          scheduleTick();
        }, delayMs);
      }

      function handleVisibility() {
        if (!document.hidden) {
          if (timerId !== null) {
            window.clearTimeout(timerId);
          }
          setTick(function (n) {
            return n + 1;
          });
          scheduleTick();
        }
      }

      scheduleTick();
      document.addEventListener('visibilitychange', handleVisibility);

      return function () {
        if (timerId !== null) {
          window.clearTimeout(timerId);
        }
        document.removeEventListener('visibilitychange', handleVisibility);
      };
    },
    [props.visible, props.paused, props.targetMs]
  );

  if (!props.visible) {
    return null;
  }

  var secondsLeft = props.paused ? 0 : calcSecondsLeft(props.targetMs);
  if (!props.paused && secondsLeft <= 0) {
    return null;
  }

  var cls = 'rotate-countdown-pill';
  if (props.light) {
    cls += ' rotate-countdown-light';
  } else if (props.photos) {
    cls += ' rotate-countdown-photos';
  }
  if (props.paused) {
    cls += ' rotate-countdown-paused';
  }

  return (
    <div
      class={cls}
      role={props.paused ? 'button' : undefined}
      onClick={props.paused ? props.onResume : undefined}
      aria-label={props.paused ? 'Auto-rotate paused' : 'Next slide in ' + String(secondsLeft) + ' seconds'}
    >
      {props.paused ? (
        <svg
          width="13"
          height="13"
          viewBox="0 0 24 24"
          fill="currentColor"
          aria-hidden="true"
        >
          <rect x="6" y="4" width="4.2" height="16" rx="1.4" />
          <rect x="13.8" y="4" width="4.2" height="16" rx="1.4" />
        </svg>
      ) : (
        String(secondsLeft) + 's'
      )}
    </div>
  );
}
