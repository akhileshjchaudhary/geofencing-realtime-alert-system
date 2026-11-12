import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, errorMessage } from '../api/client';
import type { AlertEventType, AlertRule, Geofence, Vehicle } from '../api/types';
import { Empty, Field, FormError, Loading } from '../components/common';
import type { Notify } from '../hooks/useToasts';
import { categoryLabel } from '../lib/format';

interface AlertRulesPanelProps {
  active: boolean;
  geofences: Geofence[];
  vehicles: Vehicle[];
  notify: Notify;
}

const EVENT_PHRASE: Record<AlertEventType, string> = {
  entry: 'enters',
  exit: 'leaves',
  both: 'enters or leaves',
};

function ruleSentence(rule: AlertRule): string {
  return `Alert when ${rule.vehicle_number ?? 'any vehicle'} ${EVENT_PHRASE[rule.event_type]} ${rule.geofence_name}`;
}

export function AlertRulesPanel({ active, geofences, vehicles, notify }: AlertRulesPanelProps) {
  const [rules, setRules] = useState<AlertRule[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [busyRule, setBusyRule] = useState<string | null>(null);
  const [confirmingDelete, setConfirmingDelete] = useState<string | null>(null);

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const next = await api.listAlertRules(signal);
      setRules(next);
      setLoadError(null);
    } catch (cause) {
      if (!signal?.aborted) setLoadError(errorMessage(cause));
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [active, load]);

  async function changeRule(rule: AlertRule, action: () => Promise<unknown>) {
    setBusyRule(rule.alert_id);
    try {
      await action();
      await load();
    } catch (cause) {
      notify({ tone: 'error', title: 'Could not update the rule', body: errorMessage(cause) });
    } finally {
      setBusyRule(null);
      setConfirmingDelete(null);
    }
  }

  return (
    <>
      {creating && (
        <RuleForm
          geofences={geofences}
          vehicles={vehicles}
          onClose={() => setCreating(false)}
          onCreated={async () => {
            await load();
            notify({ tone: 'success', title: 'Alert rule saved' });
          }}
        />
      )}

      <section className="card">
        <div className="card__header">
          <h2>Alert rules ({rules.length})</h2>
          {!creating && (
            <button className="button button--primary button--small" onClick={() => setCreating(true)}>
              + New rule
            </button>
          )}
        </div>
        <FormError message={loadError} />
        {loading ? (
          <Loading label="Loading alert rules…" />
        ) : rules.length === 0 && !loadError ? (
          <Empty title="No alert rules yet">Rules decide when you get a live alert.</Empty>
        ) : (
          <ul className="list">
            {rules.map((rule) => {
              const busy = busyRule === rule.alert_id;
              const isActive = rule.status === 'active';
              return (
                <li key={rule.alert_id}>
                  <div className={`list__item list__item--static ${isActive ? '' : 'list__item--off'}`}>
                    <span className="list__title">
                      {ruleSentence(rule)}
                      <span className={isActive ? 'rule-status rule-status--on' : 'rule-status'}>{isActive ? 'Active' : 'Paused'}</span>
                    </span>
                    <span className="button-row">
                      <button
                        className="button button--small"
                        disabled={busy}
                        onClick={() => changeRule(rule, () => api.setAlertRuleStatus(rule.alert_id, isActive ? 'inactive' : 'active'))}
                      >
                        {isActive ? 'Pause' : 'Resume'}
                      </button>
                      {confirmingDelete === rule.alert_id ? (
                        <>
                          <button className="button button--small button--danger" disabled={busy} onClick={() => changeRule(rule, () => api.deleteAlertRule(rule.alert_id))}>
                            Confirm delete
                          </button>
                          <button className="button button--small" disabled={busy} onClick={() => setConfirmingDelete(null)}>
                            Keep
                          </button>
                        </>
                      ) : (
                        <button className="button button--small" disabled={busy} onClick={() => setConfirmingDelete(rule.alert_id)}>
                          Delete
                        </button>
                      )}
                    </span>
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </>
  );
}

interface RuleFormProps {
  geofences: Geofence[];
  vehicles: Vehicle[];
  onClose: () => void;
  onCreated: () => Promise<void>;
}

function RuleForm({ geofences, vehicles, onClose, onCreated }: RuleFormProps) {
  const [geofenceId, setGeofenceId] = useState('');
  const [vehicleId, setVehicleId] = useState('');
  const [eventType, setEventType] = useState<AlertEventType>('both');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(event: FormEvent) {
    event.preventDefault();
    setError(null);
    if (!geofenceId) return setError('Choose a geofence.');

    setSaving(true);
    try {
      await api.createAlertRule({ geofence_id: geofenceId, vehicle_id: vehicleId || undefined, event_type: eventType });
      await onCreated();
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  }

  return (
    <section className="card card--active">
      <h2>New alert rule</h2>
      <form onSubmit={submit} className="form">
        <Field label="Alert me when">
          <select value={vehicleId} onChange={(e) => setVehicleId(e.target.value)}>
            <option value="">Any vehicle</option>
            {vehicles.map((vehicle) => (
              <option key={vehicle.id} value={vehicle.id}>
                {vehicle.vehicle_number}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Does this">
          <select value={eventType} onChange={(e) => setEventType(e.target.value as AlertEventType)}>
            <option value="both">Enters or leaves</option>
            <option value="entry">Enters</option>
            <option value="exit">Leaves</option>
          </select>
        </Field>
        <Field label="Geofence">
          <select value={geofenceId} onChange={(e) => setGeofenceId(e.target.value)}>
            <option value="">Choose a geofence…</option>
            {geofences.map((geofence) => (
              <option key={geofence.id} value={geofence.id}>
                {geofence.name} ({categoryLabel(geofence.category)})
              </option>
            ))}
          </select>
        </Field>
        <FormError message={error} />
        <div className="button-row">
          <button className="button button--primary" disabled={saving}>
            {saving ? 'Saving…' : 'Save rule'}
          </button>
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </section>
  );
}
