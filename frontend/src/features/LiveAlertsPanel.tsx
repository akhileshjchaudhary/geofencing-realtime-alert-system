import type { AlertMessage, LatLng } from '../api/types';
import { CategoryBadge, Empty, EventBadge } from '../components/common';
import { formatDateTime, formatPosition } from '../lib/format';

interface LiveAlertsPanelProps {
  alerts: AlertMessage[];
  onClear: () => void;
  onFocus: (points: LatLng[]) => void;
}

export function LiveAlertsPanel({ alerts, onClear, onFocus }: LiveAlertsPanelProps) {
  return (
    <section className="card">
      <div className="card__header">
        <h2>Live alerts ({alerts.length})</h2>
        <button className="button button--small" disabled={alerts.length === 0} onClick={onClear}>
          Clear
        </button>
      </div>
      {alerts.length === 0 ? (
        <Empty title="Waiting for alerts">Alerts appear here the moment a vehicle enters a restricted zone or matches an alert rule.</Empty>
      ) : (
        <ul className="list">
          {alerts.map((alert) => (
            <li key={alert.event_id}>
              <button
                className={`list__item alert-item alert-item--${alert.geofence.category}`}
                onClick={() => onFocus([[alert.location.latitude, alert.location.longitude]])}
                title="Show on map"
              >
                <span className="list__title">
                  {alert.vehicle.vehicle_number}
                  <EventBadge type={alert.event_type} />
                </span>
                <span className="list__body">Driver: {alert.vehicle.driver_name}</span>
                <span className="zone">
                  {alert.geofence.geofence_name} <CategoryBadge category={alert.geofence.category} />
                </span>
                <span className="list__meta">
                  {formatDateTime(alert.timestamp)} · {formatPosition([alert.location.latitude, alert.location.longitude])}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
