import type { TempUnit, TideEvent, TideSunDay } from '../types';
import { WEEKDAYS_SHORT } from './time';

export type TideHeightUnit = 'auto' | 'm' | 'ft' | 'ft-in';

var FEET_PER_METER = 3.28084;
var INCHES_PER_METER = 39.3701;

var DATUM_LABELS: { [datum: string]: string } = {
  LAT: 'lowest astronomical tide',
  MLLW: 'mean lower low water',
  MLW: 'mean low water',
  MSL: 'mean sea level',
  MHW: 'mean high water',
  MHHW: 'mean higher high water',
  HAT: 'highest astronomical tide',
  CD: 'chart datum',
};

// "Portavogie · 14 km away · heights from lowest astronomical tide"
export function formatTideSource(
  stationName: string | undefined,
  distanceKm: number | undefined,
  datum: string | undefined
): string {
  var parts: string[] = [];
  if (stationName) {
    var name = stationName.replace(/[-_]+/g, ' ').replace(/\b[a-z]/g, function (c) {
      return c.toUpperCase();
    });
    parts.push(name + (typeof distanceKm === 'number' ? ' · ' + String(Math.round(distanceKm)) + ' km away' : ''));
  }
  if (datum && DATUM_LABELS[datum]) {
    parts.push('heights from ' + DATUM_LABELS[datum]);
  }
  return parts.join(' · ');
}

// "in 2h 15m" / "40m ago" / "in 1d 3h" for the gap between a tide and now
export function formatTideDelta(eventMs: number, nowMs: number): string {
  var diffMin = Math.round((eventMs - nowMs) / 60000);
  var abs = Math.abs(diffMin);
  if (abs < 1) return 'now';
  var days = Math.floor(abs / 1440);
  var hours = Math.floor((abs % 1440) / 60);
  var mins = abs % 60;
  var span =
    days > 0
      ? String(days) + 'd ' + String(hours) + 'h'
      : hours > 0
        ? String(hours) + 'h' + (mins > 0 ? ' ' + String(mins) + 'm' : '')
        : String(mins) + 'm';
  return diffMin > 0 ? 'in ' + span : span + ' ago';
}

function formatFeetInches(heightM: number): string {
  var totalIn = Math.round(Math.abs(heightM) * INCHES_PER_METER);
  var sign = heightM < 0 && totalIn > 0 ? '-' : '';
  var feet = Math.floor(totalIn / 12);
  var inches = totalIn % 12;
  return sign + (feet > 0 ? String(feet) + ' ft ' : '') + String(inches) + ' in';
}

// "auto" follows the temperature unit: feet for F, metres for C
export function formatTideHeight(
  heightM: number,
  heightUnit: TideHeightUnit | undefined,
  tempUnit: TempUnit
): string {
  var unit = heightUnit || 'auto';
  if (unit === 'auto') {
    unit = tempUnit === 'F' ? 'ft' : 'm';
  }
  if (unit === 'ft-in') {
    return formatFeetInches(heightM);
  }
  var value = unit === 'ft' ? heightM * FEET_PER_METER : heightM;
  var rounded = Math.round(value * 10) / 10;
  return rounded.toFixed(1) + (unit === 'ft' ? ' ft' : ' m');
}

export interface DaylightHigh {
  date: string;
  weekday: string;
  event: TideEvent | null;
  hasData: boolean; // the provider returned at least one tide for this date
}

function weekdayShort(date: string): string {
  var parts = date.split('-');
  if (parts.length !== 3) return '';
  var dow = new Date(Date.UTC(parseInt(parts[0], 10), parseInt(parts[1], 10) - 1, parseInt(parts[2], 10))).getUTCDay();
  return WEEKDAYS_SHORT[dow] || '';
}

// The highest high tide that falls in daylight for each of the 7 days starting today
export function bestDaylightHighs(
  events: TideEvent[],
  sun: TideSunDay[] | undefined,
  today: string
): DaylightHigh[] {
  var dates: string[] = [];
  var i: number;
  if (sun && sun.length > 0) {
    for (i = 0; i < sun.length; i++) {
      if (sun[i].date >= today) dates.push(sun[i].date);
    }
  } else {
    for (i = 0; i < events.length; i++) {
      if (events[i].date >= today && dates.indexOf(events[i].date) === -1) dates.push(events[i].date);
    }
  }
  return dates.slice(0, 7).map(function (date) {
    var best: TideEvent | null = null;
    var hasData = false;
    for (var j = 0; j < events.length; j++) {
      var ev = events[j];
      if (ev.date === date) hasData = true;
      if (ev.date === date && ev.type === 'high' && ev.day === true) {
        if (!best || ev.heightM > best.heightM) best = ev;
      }
    }
    return { date: date, weekday: weekdayShort(date), event: best, hasData: hasData };
  });
}
