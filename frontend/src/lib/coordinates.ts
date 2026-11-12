import type { LatLng } from '../api/types';

export interface ParsedCoordinates {
  points: LatLng[];
  error: string | null;
}

const PRECISION = 6; // about 10 cm, finer than a map click can place

export function isValidLatLng([latitude, longitude]: LatLng): boolean {
  return (
    Number.isFinite(latitude) &&
    Number.isFinite(longitude) &&
    latitude >= -90 &&
    latitude <= 90 &&
    longitude >= -180 &&
    longitude <= 180
  );
}

function rangeError(where: string): string {
  return `${where}: latitude must be between -90 and 90, and longitude between -180 and 180.`;
}

function parseJson(text: string): ParsedCoordinates {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return { points: [], error: 'That list is not valid JSON. Expected [[lat, lng], [lat, lng], ...].' };
  }
  if (!Array.isArray(value)) {
    return { points: [], error: 'Expected a list of [lat, lng] pairs.' };
  }

  const points: LatLng[] = [];
  for (const [index, item] of value.entries()) {
    if (!Array.isArray(item) || item.length !== 2 || item.some((n) => typeof n !== 'number')) {
      return { points, error: `Point ${index + 1} must be a [lat, lng] pair of numbers.` };
    }
    const point: LatLng = [item[0], item[1]];
    if (!isValidLatLng(point)) return { points, error: rangeError(`Point ${index + 1}`) };
    points.push(point);
  }
  return { points, error: null };
}

function parseLines(text: string): ParsedCoordinates {
  const points: LatLng[] = [];
  const lines = text.split('\n').map((line) => line.trim());
  for (const [index, line] of lines.entries()) {
    if (line === '') continue;
    const parts = line.split(/[\s,]+/).filter(Boolean);
    const point: LatLng = [Number(parts[0]), Number(parts[1])];
    if (parts.length !== 2 || Number.isNaN(point[0]) || Number.isNaN(point[1])) {
      return { points, error: `Line ${index + 1} should look like: 37.7749, -122.4194` };
    }
    if (!isValidLatLng(point)) return { points, error: rangeError(`Line ${index + 1}`) };
    points.push(point);
  }
  return { points, error: null };
}

/** Reads "lat, lng" lines or a JSON array of [lat, lng] pairs. */
export function parseCoordinates(text: string): ParsedCoordinates {
  const trimmed = text.trim();
  if (trimmed === '') return { points: [], error: null };
  return trimmed.startsWith('[') ? parseJson(trimmed) : parseLines(trimmed);
}

function samePoint(a: LatLng, b: LatLng): boolean {
  return a[0] === b[0] && a[1] === b[1];
}

/** Drops the repeated closing point, if there is one. */
export function openRing(points: LatLng[]): LatLng[] {
  if (points.length > 1 && samePoint(points[0], points[points.length - 1])) return points.slice(0, -1);
  return points;
}

/** Ensures the last point repeats the first, as the API requires. */
export function closeRing(points: LatLng[]): LatLng[] {
  if (points.length === 0 || samePoint(points[0], points[points.length - 1])) return points;
  return [...points, points[0]];
}

export function countCorners(points: LatLng[]): number {
  return new Set(points.map(([latitude, longitude]) => `${latitude},${longitude}`)).size;
}

function formatPoints(points: LatLng[]): string {
  return points.map(([latitude, longitude]) => `${latitude}, ${longitude}`).join('\n');
}

export function roundPoint([latitude, longitude]: LatLng): LatLng {
  return [Number(latitude.toFixed(PRECISION)), Number(longitude.toFixed(PRECISION))];
}

/** Adds a corner to the text. Text that does not parse is left for the user to fix. */
export function appendPoint(text: string, point: LatLng): string {
  const { points, error } = parseCoordinates(text);
  if (error) return text;
  return formatPoints([...openRing(points), roundPoint(point)]);
}

export function removeLastPoint(text: string): string {
  const { points, error } = parseCoordinates(text);
  if (error) return text;
  return formatPoints(openRing(points).slice(0, -1));
}
