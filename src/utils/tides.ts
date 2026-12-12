import type { TempUnit } from '../types';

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
