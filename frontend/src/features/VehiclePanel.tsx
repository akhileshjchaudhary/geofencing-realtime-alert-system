import { useEffect, useRef, useState, type FormEvent } from 'react';
import { api, errorMessage } from '../api/client';
import type { LatLng, LocationResult, Vehicle, VehicleStatus } from '../api/types';
import { CategoryBadge, Empty, Field, FormError, Loading } from '../components/common';
import type { Notify } from '../hooks/useToasts';
import { isValidLatLng } from '../lib/coordinates';
import { formatDateTime, formatPosition, localInputToIso } from '../lib/format';

interface VehiclePanelProps {
  vehicles: Vehicle[];
  statuses: Record<string, VehicleStatus>;
  loading: boolean;
  formOpen: boolean;
  onOpenForm: () => void;
  onCloseForm: () => void;
  movingVehicleId: string | null;
  onToggleMove: (vehicle: Vehicle) => void;
  highlight: { id: string; nonce: number } | null;
  onVehicleCreated: () => Promise<void>;
  onLocationSaved: (vehicleId: string) => Promise<void>;
  onFocus: (points: LatLng[]) => void;
  notify: Notify;
}

export function VehiclePanel({
  vehicles,
  statuses,
  loading,
  formOpen,
  onOpenForm,
  onCloseForm,
  movingVehicleId,
  onToggleMove,
  highlight,
  onVehicleCreated,
  onLocationSaved,
  onFocus,
  notify,
}: VehiclePanelProps) {
  return (
    <>
      {formOpen && <RegisterVehicle onClose={onCloseForm} onCreated={onVehicleCreated} notify={notify} />}

      <section className="card">
        <div className="card__header">
          <h2>Vehicles ({vehicles.length})</h2>
          {!formOpen && (
            <button className="button button--primary button--small" onClick={onOpenForm}>
              + Register vehicle
            </button>
          )}
        </div>

        {loading ? (
          <Loading label="Loading vehicles…" />
        ) : vehicles.length === 0 ? (
          <Empty title="No vehicles yet">Register a vehicle to start tracking it.</Empty>
        ) : (
          <ul className="list">
            {vehicles.map((vehicle) => (
              <VehicleRow
                key={vehicle.id}
                vehicle={vehicle}
                status={statuses[vehicle.id]}
                moving={movingVehicleId === vehicle.id}
                highlightNonce={highlight?.id === vehicle.id ? highlight.nonce : null}
                onToggleMove={() => onToggleMove(vehicle)}
                onSaved={() => onLocationSaved(vehicle.id)}
                onFocus={onFocus}
              />
            ))}
          </ul>
        )}
      </section>
    </>
  );
}

interface VehicleRowProps {
  vehicle: Vehicle;
  status: VehicleStatus | undefined;
  moving: boolean;
  highlightNonce: number | null;
  onToggleMove: () => void;
  onSaved: () => Promise<void>;
  onFocus: (points: LatLng[]) => void;
}

function VehicleRow({ vehicle, status, moving, highlightNonce, onToggleMove, onSaved, onFocus }: VehicleRowProps) {
  const [editing, setEditing] = useState(false);
  const row = useRef<HTMLLIElement>(null);
  const location = status?.current_location;
  const selected = moving || highlightNonce !== null;

  useEffect(() => {
    if (highlightNonce !== null) row.current?.scrollIntoView({ block: 'center', behavior: 'smooth' });
  }, [highlightNonce]);

  return (
    <li ref={row}>
      <div className={`list__item list__item--static ${selected ? 'list__item--selected' : ''}`}>
        <span className="list__title">{vehicle.vehicle_number}</span>
        <span className="list__body">
          {vehicle.driver_name} · {vehicle.vehicle_type} · {vehicle.phone}
        </span>

        {location ? (
          <>
            <span className="tag-row">
              {status.current_geofences.length === 0 ? (
                <span className="muted">Outside all geofences</span>
              ) : (
                status.current_geofences.map((zone) => (
                  <span key={zone.geofence_id} className="zone">
                    Inside {zone.geofence_name} <CategoryBadge category={zone.category} />
                  </span>
                ))
              )}
            </span>
            <span className="list__meta">
              {formatPosition([location.latitude, location.longitude])} · {formatDateTime(location.timestamp)}
            </span>
          </>
        ) : (
          <span className="list__meta">Not on the map yet. Move it to start tracking.</span>
        )}

        <span className="button-row">
          <button className={moving ? 'button button--small button--accent' : 'button button--small'} onClick={onToggleMove}>
            {moving ? 'Cancel move' : 'Move on map'}
          </button>
          <button className="button button--small" onClick={() => setEditing(!editing)} aria-expanded={editing}>
            {editing ? 'Close' : 'Enter position'}
          </button>
          {location && (
            <button className="button button--small" onClick={() => onFocus([[location.latitude, location.longitude]])}>
              Show on map
            </button>
          )}
        </span>

        {editing && <PositionForm vehicleId={vehicle.id} current={location ?? null} onSaved={onSaved} />}
      </div>
    </li>
  );
}

const EMPTY_VEHICLE = { vehicle_number: '', driver_name: '', vehicle_type: 'truck', phone: '' };

function RegisterVehicle({ onClose, onCreated, notify }: { onClose: () => void; onCreated: () => Promise<void>; notify: Notify }) {
  const [form, setForm] = useState(EMPTY_VEHICLE);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => setError(null), [form]);

  const set = (field: keyof typeof EMPTY_VEHICLE) => (event: { target: { value: string } }) =>
    setForm((current) => ({ ...current, [field]: event.target.value }));

  async function submit(event: FormEvent) {
    event.preventDefault();
    setError(null);
    if (Object.values(form).some((value) => !value.trim())) return setError('Fill in all the vehicle details.');

    setSaving(true);
    try {
      const created = await api.createVehicle(form);
      await onCreated();
      notify({ tone: 'success', title: 'Vehicle registered', body: `${created.vehicle_number}. Use Move on map to place it.` });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  }

  return (
    <section className="card card--active">
      <h2>Register vehicle</h2>
      <form onSubmit={submit} className="form form--two">
        <Field label="Vehicle number">
          <input autoFocus value={form.vehicle_number} onChange={set('vehicle_number')} placeholder="KA-01-AB-1234" />
        </Field>
        <Field label="Driver name">
          <input value={form.driver_name} onChange={set('driver_name')} placeholder="John Doe" />
        </Field>
        <Field label="Vehicle type">
          <select value={form.vehicle_type} onChange={set('vehicle_type')}>
            <option value="truck">Truck</option>
            <option value="van">Van</option>
            <option value="car">Car</option>
            <option value="motorcycle">Motorcycle</option>
          </select>
        </Field>
        <Field label="Driver phone">
          <input value={form.phone} onChange={set('phone')} placeholder="+1234567890" inputMode="tel" />
        </Field>
        <div className="form__full">
          <FormError message={error} />
          <div className="button-row">
            <button className="button button--primary" disabled={saving}>
              {saving ? 'Registering…' : 'Register vehicle'}
            </button>
            <button type="button" className="button" onClick={onClose}>
              Cancel
            </button>
          </div>
        </div>
      </form>
    </section>
  );
}

interface PositionFormProps {
  vehicleId: string;
  current: VehicleStatus['current_location'];
  onSaved: () => Promise<void>;
}

function PositionForm({ vehicleId, current, onSaved }: PositionFormProps) {
  const [latitude, setLatitude] = useState(current ? String(current.latitude) : '');
  const [longitude, setLongitude] = useState(current ? String(current.longitude) : '');
  const [useCurrentTime, setUseCurrentTime] = useState(true);
  const [customTime, setCustomTime] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<LocationResult | null>(null);

  async function submit(event: FormEvent) {
    event.preventDefault();
    setError(null);
    setResult(null);

    if (latitude.trim() === '' || longitude.trim() === '') return setError('Enter both latitude and longitude.');
    const point: LatLng = [Number(latitude), Number(longitude)];
    if (!isValidLatLng(point)) return setError('Latitude must be between -90 and 90, and longitude between -180 and 180.');
    const timestamp = useCurrentTime ? new Date().toISOString() : localInputToIso(customTime);
    if (!timestamp) return setError('Choose a date and time, or use the current time.');

    setSaving(true);
    try {
      const saved = await api.updateLocation({ vehicle_id: vehicleId, latitude: point[0], longitude: point[1], timestamp });
      await onSaved();
      setResult(saved);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form onSubmit={submit} className="form form--two inline-form">
      <Field label="Latitude">
        <input value={latitude} inputMode="decimal" onChange={(e) => setLatitude(e.target.value)} placeholder="37.7849" />
      </Field>
      <Field label="Longitude">
        <input value={longitude} inputMode="decimal" onChange={(e) => setLongitude(e.target.value)} placeholder="-122.4194" />
      </Field>
      <label className="check form__full-row">
        <input type="checkbox" checked={useCurrentTime} onChange={(e) => setUseCurrentTime(e.target.checked)} />
        Use current time
      </label>
      {!useCurrentTime && (
        <div className="form__full">
          <Field label="Recorded at">
            <input type="datetime-local" step="1" value={customTime} onChange={(e) => setCustomTime(e.target.value)} />
          </Field>
        </div>
      )}
      <div className="form__full">
        <FormError message={error} />
        <button className="button button--primary button--small" disabled={saving}>
          {saving ? 'Updating…' : 'Update location'}
        </button>
        {result && <LocationOutcome result={result} />}
      </div>
    </form>
  );
}

function LocationOutcome({ result }: { result: LocationResult }) {
  const names = result.current_geofences.map((zone) => zone.geofence_name).join(', ');
  return (
    <p className={result.location_updated ? 'outcome' : 'outcome outcome--warn'} role="status">
      {!result.location_updated && 'That time is older than the vehicle’s latest position, so it was saved to history only. '}
      {names ? `Currently inside: ${names}.` : 'Currently outside all geofences.'}
    </p>
  );
}
