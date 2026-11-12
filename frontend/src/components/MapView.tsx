import L from 'leaflet';
import { useEffect, useRef } from 'react';
import {
  CircleMarker,
  MapContainer,
  Marker,
  Polygon,
  Polyline,
  TileLayer,
  Tooltip,
  useMap,
  useMapEvents,
} from 'react-leaflet';
import type { Geofence, LatLng, VehicleStatus } from '../api/types';
import { categoryColor, categoryLabel, CATEGORIES } from '../lib/format';

export type MapMode = 'idle' | 'draw' | 'pick';

/** A request to move the map. The nonce lets the same place be focused twice. */
export interface MapFocus {
  points: LatLng[];
  nonce: number;
}

interface MapViewProps {
  geofences: Geofence[];
  vehicles: VehicleStatus[];
  mode: MapMode;
  draftPoints: LatLng[];
  focus: MapFocus | null;
  alertingVehicleIds: ReadonlySet<string>;
  movingVehicleNumber: string | null;
  onMapClick: (point: LatLng) => void;
  onVehicleClick: (vehicleId: string) => void;
  onUndoCorner: () => void;
  onFinishMapAction: () => void;
}

const WORLD_CENTER: LatLng = [20, 0];
const FIT_OPTIONS: L.FitBoundsOptions = { padding: [48, 48], maxZoom: 15 };
const MIN_CORNERS = 3;

function drawingPrompt(corners: number): string {
  if (corners === 0) return 'Click the map to place the first corner';
  if (corners < MIN_CORNERS) {
    const needed = MIN_CORNERS - corners;
    return `Keep clicking: ${needed} more ${needed === 1 ? 'corner' : 'corners'} needed`;
  }
  return `${corners} corners placed. Add more, or finish.`;
}

function vehicleIcon(tone: 'free' | 'zone' | 'restricted', alerting: boolean): L.DivIcon {
  return L.divIcon({
    className: `vehicle-marker vehicle-marker--${tone}${alerting ? ' vehicle-marker--alerting' : ''}`,
    html: '<span></span>',
    iconSize: [22, 22],
    iconAnchor: [11, 11],
  });
}

function ClickHandler({ onClick }: { onClick: (point: LatLng) => void }) {
  useMapEvents({
    click: (event) => {
      // Clicks on a repeated copy of the world report longitudes beyond ±180.
      const { lat, lng } = event.latlng.wrap();
      onClick([lat, lng]);
    },
  });
  return null;
}

/** Leaflet only notices window resizes, but the panel can change width on its own. */
function SizeWatcher() {
  const map = useMap();
  useEffect(() => {
    const observer = new ResizeObserver(() => map.invalidateSize());
    observer.observe(map.getContainer());
    return () => observer.disconnect();
  }, [map]);
  return null;
}

function FocusController({ focus }: { focus: MapFocus | null }) {
  const map = useMap();
  useEffect(() => {
    if (focus && focus.points.length > 0) map.flyToBounds(L.latLngBounds(focus.points), { ...FIT_OPTIONS, duration: 0.7 });
  }, [map, focus]);
  return null;
}

/** Frames everything once, the first time there is something to show. */
function InitialFit({ points }: { points: LatLng[] }) {
  const map = useMap();
  const done = useRef(false);
  useEffect(() => {
    if (!done.current && points.length > 0) {
      done.current = true;
      map.fitBounds(L.latLngBounds(points), FIT_OPTIONS);
    }
  }, [map, points]);
  return null;
}

function vehiclePosition(status: VehicleStatus): LatLng | null {
  const location = status.current_location;
  return location ? [location.latitude, location.longitude] : null;
}

export function MapView({
  geofences,
  vehicles,
  mode,
  draftPoints,
  focus,
  alertingVehicleIds,
  movingVehicleNumber,
  onMapClick,
  onVehicleClick,
  onUndoCorner,
  onFinishMapAction,
}: MapViewProps) {
  const idle = mode === 'idle';
  const container = useRef<HTMLDivElement>(null);

  // On narrow screens the map sits above the panels and may be scrolled away.
  useEffect(() => {
    if (!idle) container.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  }, [idle]);

  const located = vehicles.flatMap((status) => {
    const position = vehiclePosition(status);
    return position ? [{ status, position }] : [];
  });
  const allPoints = [...geofences.flatMap((geofence) => geofence.coordinates), ...located.map((v) => v.position)];

  return (
    <div ref={container} className={`map ${idle ? '' : 'map--picking'}`}>
      <MapContainer center={WORLD_CENTER} zoom={2} minZoom={2} worldCopyJump className="map__canvas">
        <TileLayer
          attribution='&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors'
          url="https://tile.openstreetmap.org/{z}/{x}/{y}.png"
          maxZoom={19}
        />
        <ClickHandler onClick={onMapClick} />
        <SizeWatcher />
        <FocusController focus={focus} />
        <InitialFit points={allPoints} />

        {geofences.map((geofence) => (
          <Polygon
            key={geofence.id}
            positions={geofence.coordinates}
            pathOptions={{ color: categoryColor(geofence.category), weight: 2, fillOpacity: 0.16 }}
          >
            {/* Always mounted: unbinding a tooltip leaves a Leaflet focus listener that then throws. */}
            <Tooltip sticky>
              <strong>{geofence.name}</strong>
              <br />
              {categoryLabel(geofence.category)}
            </Tooltip>
          </Polygon>
        ))}

        {draftPoints.length >= 3 && (
          <Polygon positions={draftPoints} pathOptions={{ color: '#7c3aed', weight: 2, dashArray: '6 6', fillOpacity: 0.12 }} />
        )}
        {draftPoints.length === 2 && <Polyline positions={draftPoints} pathOptions={{ color: '#7c3aed', weight: 2, dashArray: '6 6' }} />}
        {draftPoints.map((point, index) => (
          <CircleMarker
            key={`${index}-${point[0]}-${point[1]}`}
            center={point}
            radius={5}
            pathOptions={{ color: '#7c3aed', fillColor: '#ffffff', fillOpacity: 1, weight: 2 }}
          />
        ))}

        {located.map(({ status, position }) => {
          const zones = status.current_geofences;
          const tone = zones.some((zone) => zone.category === 'restricted_zone') ? 'restricted' : zones.length > 0 ? 'zone' : 'free';
          return (
            <Marker
              key={status.vehicle_id}
              position={position}
              icon={vehicleIcon(tone, alertingVehicleIds.has(status.vehicle_id))}
              eventHandlers={{ click: () => onVehicleClick(status.vehicle_id) }}
            >
              <Tooltip direction="top" offset={[0, -10]}>
                <strong>{status.vehicle_number}</strong>
                <br />
                {zones.length > 0 ? `Inside: ${zones.map((zone) => zone.geofence_name).join(', ')}` : 'Outside all geofences'}
              </Tooltip>
            </Marker>
          );
        })}
      </MapContainer>

      {mode === 'draw' && (
        <div className="map__banner" role="status">
          <span>{drawingPrompt(draftPoints.length)}</span>
          <button className="button button--small" disabled={draftPoints.length === 0} onClick={onUndoCorner}>
            Undo
          </button>
          <button className="button button--small" disabled={draftPoints.length < MIN_CORNERS} onClick={onFinishMapAction}>
            Finish shape
          </button>
        </div>
      )}
      {mode === 'pick' && (
        <div className="map__banner" role="status">
          <span>Click where {movingVehicleNumber} should go</span>
          <button className="button button--small" onClick={onFinishMapAction}>
            Cancel
          </button>
        </div>
      )}

      <div className="map__legend" aria-label="Map legend">
        {CATEGORIES.map((category) => (
          <span key={category.value}>
            <i style={{ background: category.color }} />
            {category.label}
          </span>
        ))}
        <span className="map__legend-vehicle map__legend-gap">
          <i className="map__legend-dot" style={{ background: '#475569' }} />
          Vehicle outside zones
        </span>
        <span className="map__legend-vehicle">
          <i className="map__legend-dot" style={{ background: '#1d4ed8' }} />
          Vehicle in a zone
        </span>
        <span className="map__legend-vehicle">
          <i className="map__legend-dot" style={{ background: '#dc2626' }} />
          Vehicle in restricted zone
        </span>
      </div>
    </div>
  );
}
