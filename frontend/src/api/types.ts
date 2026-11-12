export type LatLng = [latitude: number, longitude: number];

export type GeofenceCategory = 'delivery_zone' | 'restricted_zone' | 'toll_zone' | 'customer_area';
export type AlertEventType = 'entry' | 'exit' | 'both';
export type GeofenceEventType = 'entry' | 'exit';

export interface Geofence {
  id: string;
  name: string;
  description: string;
  coordinates: LatLng[];
  category: GeofenceCategory;
  created_at: string;
}

export interface NewGeofence {
  name: string;
  description: string;
  coordinates: LatLng[];
  category: GeofenceCategory;
}

export interface Vehicle {
  id: string;
  vehicle_number: string;
  driver_name: string;
  vehicle_type: string;
  phone: string;
  status: string;
  created_at: string;
}

export interface NewVehicle {
  vehicle_number: string;
  driver_name: string;
  vehicle_type: string;
  phone: string;
}

export interface LocationUpdate {
  vehicle_id: string;
  latitude: number;
  longitude: number;
  timestamp: string;
}

export interface LocationResult {
  vehicle_id: string;
  location_updated: boolean;
  current_geofences: { geofence_id: string; geofence_name: string; status: string }[];
}

export interface GeofenceRef {
  geofence_id: string;
  geofence_name: string;
  category: GeofenceCategory;
}

export interface VehicleStatus {
  vehicle_id: string;
  vehicle_number: string;
  current_location: { latitude: number; longitude: number; timestamp: string } | null;
  current_geofences: GeofenceRef[];
}

export interface NewAlertRule {
  geofence_id: string;
  vehicle_id?: string;
  event_type: AlertEventType;
}

export interface AlertRule {
  alert_id: string;
  geofence_id: string;
  geofence_name: string;
  vehicle_id: string | null;
  vehicle_number: string | null;
  event_type: AlertEventType;
  status: string;
  created_at: string;
}

export interface Violation {
  id: string;
  vehicle_id: string;
  vehicle_number: string;
  geofence_id: string;
  geofence_name: string;
  event_type: GeofenceEventType;
  latitude: number;
  longitude: number;
  timestamp: string;
}

export interface ViolationQuery {
  vehicle_id?: string;
  geofence_id?: string;
  start_date?: string;
  end_date?: string;
  limit?: number;
  offset?: number;
}

export interface ViolationPage {
  violations: Violation[];
  total_count: number;
}

export interface AlertMessage {
  event_id: string;
  event_type: GeofenceEventType;
  timestamp: string;
  vehicle: { vehicle_id: string; vehicle_number: string; driver_name: string };
  geofence: GeofenceRef;
  location: { latitude: number; longitude: number };
}
