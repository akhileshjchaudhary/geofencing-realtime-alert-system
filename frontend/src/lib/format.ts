import type { GeofenceCategory, LatLng } from '../api/types';

const RULE_NEEDED = 'Add an alert rule to be told when vehicles cross it.';

export const CATEGORIES: { value: GeofenceCategory; label: string; color: string; hint: string }[] = [
  { value: 'delivery_zone', label: 'Delivery zone', color: '#2563eb', hint: `An area vehicles deliver to. ${RULE_NEEDED}` },
  { value: 'restricted_zone', label: 'Restricted zone', color: '#dc2626', hint: 'Vehicles should stay out. You’ll be alerted automatically when one enters.' },
  { value: 'toll_zone', label: 'Toll zone', color: '#d97706', hint: `A road or area that charges tolls. ${RULE_NEEDED}` },
  { value: 'customer_area', label: 'Customer area', color: '#059669', hint: `The area around a customer site. ${RULE_NEEDED}` },
];

export function categoryLabel(category: GeofenceCategory): string {
  return CATEGORIES.find((c) => c.value === category)?.label ?? category;
}

export function categoryColor(category: GeofenceCategory): string {
  return CATEGORIES.find((c) => c.value === category)?.color ?? '#64748b';
}

export function formatDateTime(iso: string): string {
  return new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
}

export function formatPosition([latitude, longitude]: LatLng): string {
  return `${latitude.toFixed(5)}, ${longitude.toFixed(5)}`;
}

/** Converts a datetime-local input value to UTC ISO 8601, or undefined when blank or invalid. */
export function localInputToIso(value: string): string | undefined {
  if (!value) return undefined;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? undefined : date.toISOString();
}
