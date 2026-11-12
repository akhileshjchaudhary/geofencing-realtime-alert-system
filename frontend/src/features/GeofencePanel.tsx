import { useEffect, useState, type FormEvent } from 'react';
import { api, errorMessage } from '../api/client';
import type { Geofence, GeofenceCategory, LatLng } from '../api/types';
import { CategoryBadge, Empty, Field, FormError, Loading } from '../components/common';
import type { MapMode } from '../components/MapView';
import type { Notify } from '../hooks/useToasts';
import { closeRing, countCorners, openRing, parseCoordinates } from '../lib/coordinates';
import { CATEGORIES } from '../lib/format';

interface GeofencePanelProps {
  geofences: Geofence[];
  loading: boolean;
  categoryFilter: GeofenceCategory | '';
  onCategoryFilterChange: (category: GeofenceCategory | '') => void;
  formOpen: boolean;
  onOpenForm: () => void;
  onCloseForm: () => void;
  coordinatesText: string;
  onCoordinatesTextChange: (text: string) => void;
  mode: MapMode;
  onModeChange: (mode: MapMode) => void;
  onCreated: () => Promise<void>;
  onFocus: (points: LatLng[]) => void;
  notify: Notify;
}

export function GeofencePanel({
  geofences,
  loading,
  categoryFilter,
  onCategoryFilterChange,
  formOpen,
  onOpenForm,
  onCloseForm,
  coordinatesText,
  onCoordinatesTextChange,
  mode,
  onModeChange,
  onCreated,
  onFocus,
  notify,
}: GeofencePanelProps) {
  const visible = categoryFilter ? geofences.filter((g) => g.category === categoryFilter) : geofences;

  return (
    <>
      {formOpen && (
        <GeofenceForm
          coordinatesText={coordinatesText}
          onCoordinatesTextChange={onCoordinatesTextChange}
          mode={mode}
          onModeChange={onModeChange}
          onClose={onCloseForm}
          onCreated={onCreated}
          onFocus={onFocus}
          notify={notify}
        />
      )}

      <section className="card">
        <div className="card__header">
          <h2>Geofences ({visible.length})</h2>
          {!formOpen && (
            <button className="button button--primary button--small" onClick={onOpenForm}>
              + New geofence
            </button>
          )}
        </div>

        {geofences.length > 0 && (
          <select aria-label="Filter by category" value={categoryFilter} onChange={(e) => onCategoryFilterChange(e.target.value as GeofenceCategory | '')}>
            <option value="">All categories</option>
            {CATEGORIES.map((c) => (
              <option key={c.value} value={c.value}>
                {c.label}
              </option>
            ))}
          </select>
        )}

        {loading ? (
          <Loading label="Loading geofences…" />
        ) : visible.length === 0 ? (
          <Empty title={categoryFilter ? 'No geofences in this category' : 'No geofences yet'}>
            {!categoryFilter && 'A geofence is an area on the map you want to watch.'}
          </Empty>
        ) : (
          <ul className="list">
            {visible.map((geofence) => (
              <li key={geofence.id}>
                <button className="list__item" onClick={() => onFocus(geofence.coordinates)}>
                  <span className="list__title">
                    {geofence.name}
                    <CategoryBadge category={geofence.category} />
                  </span>
                  {geofence.description && <span className="list__body">{geofence.description}</span>}
                  <span className="list__meta">Select to show on map</span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>
    </>
  );
}

interface GeofenceFormProps {
  coordinatesText: string;
  onCoordinatesTextChange: (text: string) => void;
  mode: MapMode;
  onModeChange: (mode: MapMode) => void;
  onClose: () => void;
  onCreated: () => Promise<void>;
  onFocus: (points: LatLng[]) => void;
  notify: Notify;
}

function GeofenceForm({ coordinatesText, onCoordinatesTextChange, mode, onModeChange, onClose, onCreated, onFocus, notify }: GeofenceFormProps) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [category, setCategory] = useState<GeofenceCategory>('delivery_zone');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // An error describes what was submitted, so it goes once the form changes.
  useEffect(() => setError(null), [name, category, coordinatesText]);

  const drawing = mode === 'draw';
  const parsed = parseCoordinates(coordinatesText);
  const corners = openRing(parsed.points).length;
  const selected = CATEGORIES.find((c) => c.value === category);

  async function submit(event: FormEvent) {
    event.preventDefault();
    setError(null);

    if (!name.trim()) return setError('Give the geofence a name.');
    if (parsed.error) return setError(parsed.error);
    const ring = closeRing(parsed.points);
    if (countCorners(ring) < 3) return setError('Place at least 3 corners on the map.');

    setSaving(true);
    try {
      const created = await api.createGeofence({ name: name.trim(), description: description.trim(), category, coordinates: ring });
      await onCreated();
      notify({
        tone: 'success',
        title: 'Geofence created',
        body: category === 'restricted_zone' ? `${created.name}. Entry alerts are on for all vehicles.` : created.name,
      });
      onClose();
      onFocus(ring);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  }

  return (
    <section className="card card--active">
      <h2>New geofence</h2>
      <form onSubmit={submit} className="form">
        <Field label="Name">
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Downtown Delivery Zone" />
        </Field>

        <fieldset className="choices">
          <legend className="field__label">Type of area</legend>
          <div className="choices__grid">
            {CATEGORIES.map((c) => (
              <label key={c.value} className={category === c.value ? 'choice choice--selected' : 'choice'}>
                <input type="radio" name="category" value={c.value} checked={category === c.value} onChange={() => setCategory(c.value)} />
                <i style={{ background: c.color }} aria-hidden="true" />
                {c.label}
              </label>
            ))}
          </div>
          <p className="field__hint">{selected?.hint}</p>
        </fieldset>

        <div className="shape">
          <div className="shape__status">
            <span className="field__label">Shape</span>
            <span>{corners === 0 ? 'No corners placed yet' : `${corners} ${corners === 1 ? 'corner' : 'corners'} placed`}</span>
          </div>
          <div className="button-row">
            <button type="button" className={drawing ? 'button button--small button--accent' : 'button button--small'} onClick={() => onModeChange(drawing ? 'idle' : 'draw')}>
              {drawing ? 'Stop drawing' : corners > 0 ? 'Keep drawing' : 'Draw on map'}
            </button>
            {corners > 0 && (
              <button type="button" className="button button--small" onClick={() => onCoordinatesTextChange('')}>
                Start over
              </button>
            )}
          </div>
        </div>

        <details className="details">
          <summary>Enter coordinates instead</summary>
          <Field label="Corners" hint="One “lat, lng” per line, or a JSON list. The shape closes automatically.">
            <textarea
              rows={5}
              spellCheck={false}
              value={coordinatesText}
              onChange={(e) => onCoordinatesTextChange(e.target.value)}
              placeholder={'37.7749, -122.4194\n37.7849, -122.4194\n37.7849, -122.4094'}
            />
          </Field>
          {parsed.error && <p className="field-warning">{parsed.error}</p>}
        </details>

        <Field label="Description (optional)">
          <input value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>

        <FormError message={error} />
        <div className="button-row">
          <button className="button button--primary" disabled={saving}>
            {saving ? 'Creating…' : 'Create geofence'}
          </button>
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </section>
  );
}
