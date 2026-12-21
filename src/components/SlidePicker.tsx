import { useEffect, useRef, useState } from 'preact/hooks';

export interface SlideChoice {
  id: number;
  label: string;
  checked: boolean;
  locked: boolean;
}

interface SlidePickerProps {
  choices: SlideChoice[];
  onToggle: (id: number) => void;
}

/** Per-device slide checklist: icon button that opens a small popover of checkboxes. */
export function SlidePicker(props: SlidePickerProps) {
  var _openState = useState<boolean>(false);
  var open = _openState[0];
  var setOpen = _openState[1];

  var rootRef = useRef<HTMLDivElement>(null);

  useEffect(
    function () {
      var bar = rootRef.current ? rootRef.current.parentElement : null;
      if (!open || !bar) return;
      bar.classList.add('top-controls-open');
      return function () {
        bar!.classList.remove('top-controls-open');
      };
    },
    [open]
  );

  useEffect(
    function () {
      if (!open) return;
      function handleOutside(e: Event) {
        var el = e.target as HTMLElement | null;
        while (el && el.classList) {
          if (el.classList.contains('slide-picker')) return;
          el = el.parentElement;
        }
        setOpen(false);
      }
      document.addEventListener('touchstart', handleOutside, true);
      document.addEventListener('mousedown', handleOutside, true);
      return function () {
        document.removeEventListener('touchstart', handleOutside, true);
        document.removeEventListener('mousedown', handleOutside, true);
      };
    },
    [open]
  );

  return (
    <div class="slide-picker" ref={rootRef}>
      <button
        type="button"
        class={open ? 'ctrl-btn ctrl-btn-icon ctrl-btn-on' : 'ctrl-btn ctrl-btn-icon'}
        onClick={function () {
          setOpen(!open);
        }}
        title="Choose which slides to show on this device"
        aria-label="Choose slides"
        aria-expanded={open}
      >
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
          aria-hidden="true"
        >
          <polyline points="12 3 21 8 12 13 3 8 12 3" />
          <polyline points="3 12 12 17 21 12" />
          <polyline points="3 16 12 21 21 16" />
        </svg>
      </button>
      {open ? (
        <div class="slide-picker-menu" role="group" aria-label="Slides shown on this device">
          {props.choices.map(function (choice) {
            return (
              <label
                key={choice.id}
                class={choice.locked ? 'slide-picker-row slide-picker-row-locked' : 'slide-picker-row'}
              >
                <input
                  type="checkbox"
                  checked={choice.checked}
                  disabled={choice.locked}
                  onChange={function () {
                    props.onToggle(choice.id);
                  }}
                />
                <span>{choice.label}</span>
              </label>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
