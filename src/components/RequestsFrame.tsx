import { useEffect, useState } from 'preact/hooks';

interface RequestsFrameProps {
  isActive: boolean;
  preload?: boolean;
  url: string;
}

var REQUESTS_FRAME_TITLE = 'Jellyseerr media requests';
var REQUESTS_FRAME_SANDBOX =
  'allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox';

export function RequestsFrame(props: RequestsFrameProps) {
  var _loadedState = useState<boolean>(false);
  var loaded = _loadedState[0];
  var setLoaded = _loadedState[1];

  // Load the frame on first activation, then keep it mounted so the login and scroll position survive rotations
  useEffect(
    function () {
      if ((props.isActive || props.preload) && !loaded) {
        setLoaded(true);
      }
    },
    [props.isActive, props.preload, loaded]
  );

  if (!props.url) {
    return (
      <div class="requests-slide requests-slide-empty">
        <div class="requests-hint">
          <div class="requests-hint-title">Media requests</div>
          <div class="requests-hint-text">
            Set <code>requests.url</code> in the dashboard config to your Jellyseerr address, for
            example https://jelly.example.com/
          </div>
        </div>
      </div>
    );
  }

  return (
    <div class="requests-slide">
      {loaded ? (
        <div class="requests-frame-wrap">
          <iframe
            class="requests-frame"
            src={props.url}
            title={REQUESTS_FRAME_TITLE}
            referrerpolicy="no-referrer"
            sandbox={REQUESTS_FRAME_SANDBOX}
          />
        </div>
      ) : null}
      <a
        class="requests-open-link"
        href={props.url}
        target="_blank"
        rel="noopener noreferrer"
      >
        Open in new tab
      </a>
    </div>
  );
}
