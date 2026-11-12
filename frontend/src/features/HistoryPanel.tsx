import { useEffect, useState } from 'react';
import { api, errorMessage } from '../api/client';
import type { Geofence, Vehicle, ViolationPage } from '../api/types';
import { Empty, EventBadge, Field, FormError, Loading } from '../components/common';
import { formatDateTime, formatPosition, localInputToIso } from '../lib/format';

interface HistoryPanelProps {
  active: boolean;
  geofences: Geofence[];
  vehicles: Vehicle[];
  /** Changes whenever new events may exist, to refresh the first page. */
  dataVersion: number;
}

const PAGE_SIZES = [25, 50, 100, 500];
const NO_FILTERS = { vehicleId: '', geofenceId: '', start: '', end: '' };

export function HistoryPanel({ active, geofences, vehicles, dataVersion }: HistoryPanelProps) {
  const [filters, setFilters] = useState(NO_FILTERS);
  const [limit, setLimit] = useState(50);
  const [offset, setOffset] = useState(0);
  const [page, setPage] = useState<ViolationPage | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Later pages stay put so that new events don't shift rows while reading.
  const liveVersion = offset === 0 ? dataVersion : 0;

  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    setLoading(true);
    api
      .listViolations(
        {
          vehicle_id: filters.vehicleId,
          geofence_id: filters.geofenceId,
          start_date: localInputToIso(filters.start),
          end_date: localInputToIso(filters.end),
          limit,
          offset,
        },
        controller.signal,
      )
      .then((next) => {
        setPage(next);
        setError(null);
        setLoading(false);
      })
      .catch((cause) => {
        if (controller.signal.aborted) return;
        setError(errorMessage(cause));
        setPage(null);
        setLoading(false);
      });
    return () => controller.abort();
  }, [active, filters, limit, offset, liveVersion]);

  function setFilter(name: keyof typeof NO_FILTERS, value: string) {
    setFilters((current) => ({ ...current, [name]: value }));
    setOffset(0);
  }

  const total = page?.total_count ?? 0;
  const rows = page?.violations ?? [];
  const hasFilters = Object.values(filters).some(Boolean);

  return (
    <section className="card">
      <div className="card__header">
        <h2>Violation history</h2>
        {loading && page && <span className="spinner" role="status" aria-label="Refreshing" />}
      </div>
      <p className="caption">Every time a vehicle entered or left a geofence.</p>

      <div className="filters">
        <Field label="Vehicle">
          <select value={filters.vehicleId} onChange={(e) => setFilter('vehicleId', e.target.value)}>
            <option value="">All vehicles</option>
            {vehicles.map((vehicle) => (
              <option key={vehicle.id} value={vehicle.id}>
                {vehicle.vehicle_number}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Geofence">
          <select value={filters.geofenceId} onChange={(e) => setFilter('geofenceId', e.target.value)}>
            <option value="">All geofences</option>
            {geofences.map((geofence) => (
              <option key={geofence.id} value={geofence.id}>
                {geofence.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="From">
          <input type="datetime-local" value={filters.start} onChange={(e) => setFilter('start', e.target.value)} />
        </Field>
        <Field label="To">
          <input type="datetime-local" value={filters.end} onChange={(e) => setFilter('end', e.target.value)} />
        </Field>
      </div>
      {hasFilters && (
        <button
          className="button button--small"
          onClick={() => {
            setFilters(NO_FILTERS);
            setOffset(0);
          }}
        >
          Clear filters
        </button>
      )}

      <FormError message={error} />

      {loading && !page ? (
        <Loading label="Loading history…" />
      ) : rows.length === 0 && !error ? (
        <Empty title="No events found">
          {hasFilters ? 'Try widening the filters.' : 'Entries and exits appear here once vehicles cross a geofence.'}
        </Empty>
      ) : rows.length > 0 ? (
        <>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Time</th>
                  <th>Vehicle</th>
                  <th>Geofence</th>
                  <th>Event</th>
                  <th>Position</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr key={row.id}>
                    <td>{formatDateTime(row.timestamp)}</td>
                    <td>{row.vehicle_number}</td>
                    <td>{row.geofence_name}</td>
                    <td>
                      <EventBadge type={row.event_type} />
                    </td>
                    <td className="mono">{formatPosition([row.latitude, row.longitude])}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div className="pager">
            <span>
              {offset + 1}–{offset + rows.length} of {total}
            </span>
            <label className="pager__size">
              Per page
              <select
                value={limit}
                onChange={(e) => {
                  setLimit(Number(e.target.value));
                  setOffset(0);
                }}
              >
                {PAGE_SIZES.map((size) => (
                  <option key={size}>{size}</option>
                ))}
              </select>
            </label>
            <span className="button-row">
              <button className="button button--small" disabled={offset === 0 || loading} onClick={() => setOffset(Math.max(0, offset - limit))}>
                Previous
              </button>
              <button className="button button--small" disabled={offset + rows.length >= total || loading} onClick={() => setOffset(offset + limit)}>
                Next
              </button>
            </span>
          </div>
        </>
      ) : null}
    </section>
  );
}
