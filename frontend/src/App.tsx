import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, errorMessage } from './api/client';
import type { AlertMessage, GeofenceCategory, LatLng, Vehicle } from './api/types';
import { FormError } from './components/common';
import { GettingStarted } from './components/GettingStarted';
import { MapView, type MapFocus, type MapMode } from './components/MapView';
import { Toasts } from './components/Toasts';
import { AlertRulesPanel } from './features/AlertRulesPanel';
import { GeofencePanel } from './features/GeofencePanel';
import { HistoryPanel } from './features/HistoryPanel';
import { LiveAlertsPanel } from './features/LiveAlertsPanel';
import { VehiclePanel } from './features/VehiclePanel';
import { useAlertSocket, type SocketStatus } from './hooks/useAlertSocket';
import { useFleet } from './hooks/useFleet';
import { useToasts } from './hooks/useToasts';
import { appendPoint, openRing, parseCoordinates, removeLastPoint, roundPoint } from './lib/coordinates';
import { categoryLabel } from './lib/format';

type Tab = 'geofences' | 'vehicles' | 'rules' | 'live' | 'history';

const TABS: { id: Tab; label: string }[] = [
  { id: 'geofences', label: 'Geofences' },
  { id: 'vehicles', label: 'Vehicles' },
  { id: 'rules', label: 'Alert rules' },
  { id: 'live', label: 'Live alerts' },
  { id: 'history', label: 'History' },
];

const MAX_FEED_SIZE = 200;
const MARKER_FLASH_MS = 5_000;

const SOCKET_LABEL: Record<SocketStatus, string> = {
  connecting: 'Connecting…',
  open: 'Live',
  reconnecting: 'Reconnecting…',
};

const SOCKET_HINT: Record<SocketStatus, string> = {
  connecting: 'Connecting to live alerts',
  open: 'Connected: alerts arrive instantly',
  reconnecting: 'Connection lost: trying to reconnect',
};

function countLabel(count: number, noun: string): string {
  return `${count} ${noun}${count === 1 ? '' : 's'}`;
}

/** accountEmail and onLogout are null when the backend runs without authentication. */
export default function App({ accountEmail, onLogout }: { accountEmail: string | null; onLogout: (() => void) | null }) {
  const fleet = useFleet();
  const { toasts, notify, dismiss } = useToasts();

  const [tab, setTab] = useState<Tab>('geofences');
  const [mode, setMode] = useState<MapMode>('idle');
  const [movingVehicle, setMovingVehicle] = useState<Vehicle | null>(null);
  const [geofenceFormOpen, setGeofenceFormOpen] = useState(false);
  const [vehicleFormOpen, setVehicleFormOpen] = useState(false);
  const [guideHidden, setGuideHidden] = useState(false);
  const [categoryFilter, setCategoryFilter] = useState<GeofenceCategory | ''>('');
  const [coordinatesText, setCoordinatesText] = useState('');
  const [focus, setFocus] = useState<MapFocus | null>(null);
  const [highlight, setHighlight] = useState<{ id: string; nonce: number } | null>(null);
  const [feed, setFeed] = useState<AlertMessage[]>([]);
  const [unread, setUnread] = useState(0);
  const [alertingVehicles, setAlertingVehicles] = useState<ReadonlySet<string>>(new Set());
  const [dataVersion, setDataVersion] = useState(0);

  const tabRef = useRef(tab);
  tabRef.current = tab;

  const bumpData = useCallback(() => setDataVersion((version) => version + 1), []);

  const focusOn = useCallback((points: LatLng[]) => {
    setFocus((current) => ({ points, nonce: (current?.nonce ?? 0) + 1 }));
  }, []);

  const endMapAction = useCallback(() => {
    setMode('idle');
    setMovingVehicle(null);
  }, []);

  useEffect(() => {
    if (mode === 'idle') return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === 'Escape') endMapAction();
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [mode, endMapAction]);

  function flashVehicle(vehicleId: string) {
    setAlertingVehicles((current) => new Set(current).add(vehicleId));
    setTimeout(() => {
      setAlertingVehicles((current) => {
        const next = new Set(current);
        next.delete(vehicleId);
        return next;
      });
    }, MARKER_FLASH_MS);
  }

  function handleAlert(alert: AlertMessage) {
    setFeed((current) => {
      if (current.some((existing) => existing.event_id === alert.event_id)) return current;
      return [alert, ...current].slice(0, MAX_FEED_SIZE);
    });
    if (tabRef.current !== 'live') setUnread((count) => count + 1);

    const restricted = alert.geofence.category === 'restricted_zone';
    notify({
      tone: restricted && alert.event_type === 'entry' ? 'danger' : 'info',
      title: `${alert.vehicle.vehicle_number} ${alert.event_type === 'entry' ? 'entered' : 'left'} ${alert.geofence.geofence_name}`,
      body: `${categoryLabel(alert.geofence.category)} · ${alert.vehicle.driver_name}`,
    });
    flashVehicle(alert.vehicle.vehicle_id);
    void fleet.refreshVehicle(alert.vehicle.vehicle_id);
    bumpData();
  }

  async function handleReconnected(lostAt: string) {
    await fleet.reload();
    bumpData();
    // The server doesn't replay alerts, so say how many events were missed.
    try {
      const { total_count: missed } = await api.listViolations({ start_date: lostAt, limit: 1 });
      if (missed > 0) {
        notify({
          tone: 'info',
          title: 'Connection restored',
          body: `${missed} geofence ${missed === 1 ? 'event' : 'events'} happened while offline. See History.`,
        });
      }
    } catch {
      // The reconnect itself worked, and History will show the events.
    }
  }

  const socketStatus = useAlertSocket({ onAlert: handleAlert, onReconnected: handleReconnected });

  function changeTab(next: Tab) {
    setTab(next);
    endMapAction();
    if (next === 'live') setUnread(0);
  }

  function openGeofenceForm() {
    changeTab('geofences');
    setGeofenceFormOpen(true);
    setMode('draw');
  }

  function closeGeofenceForm() {
    setGeofenceFormOpen(false);
    setCoordinatesText('');
    endMapAction();
  }

  function openVehicleForm() {
    changeTab('vehicles');
    setVehicleFormOpen(true);
  }

  function startMove(vehicle: Vehicle) {
    changeTab('vehicles');
    setMovingVehicle(vehicle);
    setMode('pick');
  }

  function toggleMove(vehicle: Vehicle) {
    if (movingVehicle?.id === vehicle.id) endMapAction();
    else startMove(vehicle);
  }

  function showVehicle(vehicleId: string) {
    changeTab('vehicles');
    setHighlight((current) => ({ id: vehicleId, nonce: (current?.nonce ?? 0) + 1 }));
  }

  async function moveVehicle(vehicle: Vehicle, point: LatLng) {
    const [latitude, longitude] = roundPoint(point);
    try {
      const result = await api.updateLocation({ vehicle_id: vehicle.id, latitude, longitude, timestamp: new Date().toISOString() });
      await fleet.refreshVehicle(vehicle.id);
      bumpData();
      const names = result.current_geofences.map((zone) => zone.geofence_name).join(', ');
      notify({
        tone: 'success',
        title: `${vehicle.vehicle_number} moved`,
        body: names ? `Now inside ${names}` : 'Now outside all geofences',
      });
    } catch (cause) {
      notify({ tone: 'error', title: `Could not move ${vehicle.vehicle_number}`, body: errorMessage(cause) });
    }
  }

  function handleMapClick(point: LatLng) {
    if (mode === 'draw') {
      setCoordinatesText((text) => appendPoint(text, point));
    } else if (mode === 'pick' && movingVehicle) {
      const vehicle = movingVehicle;
      endMapAction();
      void moveVehicle(vehicle, point);
    }
  }

  async function handleLocationSaved(vehicleId: string) {
    await fleet.refreshVehicle(vehicleId);
    bumpData();
  }

  const draftPoints = useMemo(() => (tab === 'geofences' ? openRing(parseCoordinates(coordinatesText).points) : []), [tab, coordinatesText]);

  const mappedGeofences = useMemo(
    () => (categoryFilter ? fleet.geofences.filter((g) => g.category === categoryFilter) : fleet.geofences),
    [fleet.geofences, categoryFilter],
  );
  const mappedVehicles = useMemo(() => Object.values(fleet.statuses), [fleet.statuses]);

  const hasGeofence = fleet.geofences.length > 0;
  const hasVehicle = fleet.vehicles.length > 0;
  const hasLocation = mappedVehicles.some((status) => status.current_location !== null);
  const formOpen = geofenceFormOpen || vehicleFormOpen;
  const showGuide = !fleet.loading && !fleet.error && !guideHidden && !formOpen && !(hasGeofence && hasVehicle && hasLocation);

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <span className="brand__mark" aria-hidden="true" />
          Fenceline
        </div>
        <div className="topbar__stats">
          <span>{countLabel(fleet.geofences.length, 'geofence')}</span>
          <span>{countLabel(fleet.vehicles.length, 'vehicle')}</span>
          <span className={`socket socket--${socketStatus}`} role="status" title={SOCKET_HINT[socketStatus]}>
            <i aria-hidden="true" />
            {SOCKET_LABEL[socketStatus]}
          </span>
          <span title={accountEmail ? undefined : 'Sign-in is switched off on this server, so everyone shares one workspace'}>
            {accountEmail ?? 'Shared workspace'}
          </span>
          {onLogout && (
            <button className="button button--small topbar__logout" onClick={onLogout}>
              Log out
            </button>
          )}
        </div>
      </header>

      <main className={`layout ${tab === 'history' ? 'layout--wide' : ''}`}>
        <aside className="sidebar">
          <nav className="tabs" aria-label="Sections">
            {TABS.map(({ id, label }) => (
              <button key={id} className={tab === id ? 'tab tab--active' : 'tab'} aria-current={tab === id ? 'page' : undefined} onClick={() => changeTab(id)}>
                {label}
                {id === 'live' && unread > 0 && <span className="tab__count">{unread}</span>}
              </button>
            ))}
          </nav>

          <div className="sidebar__body">
            {fleet.error && (
              <div className="banner-error">
                <FormError message={fleet.error} />
                <button className="button button--small" onClick={() => void fleet.reload()}>
                  Try again
                </button>
              </div>
            )}

            {showGuide && (
              <GettingStarted
                hasGeofence={hasGeofence}
                hasVehicle={hasVehicle}
                hasLocation={hasLocation}
                onCreateGeofence={openGeofenceForm}
                onRegisterVehicle={openVehicleForm}
                onMoveVehicle={() => startMove(fleet.vehicles[0])}
                onDismiss={() => setGuideHidden(true)}
              />
            )}

            {/* Panels stay mounted so that half-finished forms survive switching tabs. */}
            <div hidden={tab !== 'geofences'} className="panel">
              <GeofencePanel
                geofences={fleet.geofences}
                loading={fleet.loading}
                categoryFilter={categoryFilter}
                onCategoryFilterChange={setCategoryFilter}
                formOpen={geofenceFormOpen}
                onOpenForm={openGeofenceForm}
                onCloseForm={closeGeofenceForm}
                coordinatesText={coordinatesText}
                onCoordinatesTextChange={setCoordinatesText}
                mode={mode}
                onModeChange={setMode}
                onCreated={fleet.reload}
                onFocus={focusOn}
                notify={notify}
              />
            </div>
            <div hidden={tab !== 'vehicles'} className="panel">
              <VehiclePanel
                vehicles={fleet.vehicles}
                statuses={fleet.statuses}
                loading={fleet.loading}
                formOpen={vehicleFormOpen}
                onOpenForm={openVehicleForm}
                onCloseForm={() => setVehicleFormOpen(false)}
                movingVehicleId={movingVehicle?.id ?? null}
                onToggleMove={toggleMove}
                highlight={highlight}
                onVehicleCreated={fleet.reload}
                onLocationSaved={handleLocationSaved}
                onFocus={focusOn}
                notify={notify}
              />
            </div>
            <div hidden={tab !== 'rules'} className="panel">
              <AlertRulesPanel active={tab === 'rules'} geofences={fleet.geofences} vehicles={fleet.vehicles} notify={notify} />
            </div>
            <div hidden={tab !== 'live'} className="panel">
              <LiveAlertsPanel alerts={feed} onClear={() => setFeed([])} onFocus={focusOn} />
            </div>
            <div hidden={tab !== 'history'} className="panel">
              <HistoryPanel active={tab === 'history'} geofences={fleet.geofences} vehicles={fleet.vehicles} dataVersion={dataVersion} />
            </div>
          </div>
        </aside>

        <MapView
          geofences={mappedGeofences}
          vehicles={mappedVehicles}
          mode={mode}
          draftPoints={draftPoints}
          focus={focus}
          alertingVehicleIds={alertingVehicles}
          movingVehicleNumber={movingVehicle?.vehicle_number ?? null}
          onMapClick={handleMapClick}
          onVehicleClick={showVehicle}
          onUndoCorner={() => setCoordinatesText(removeLastPoint)}
          onFinishMapAction={endMapAction}
        />
      </main>

      <Toasts toasts={toasts} onDismiss={dismiss} />
    </div>
  );
}
