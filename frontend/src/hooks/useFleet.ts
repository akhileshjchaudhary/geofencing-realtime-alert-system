import { useCallback, useEffect, useState } from 'react';
import { api, errorMessage } from '../api/client';
import type { Geofence, Vehicle, VehicleStatus } from '../api/types';

const STATUS_CONCURRENCY = 8;

/** The API has no bulk status endpoint, so requests run a few at a time. */
async function fetchStatuses(vehicles: Vehicle[]): Promise<Record<string, VehicleStatus>> {
  const statuses: Record<string, VehicleStatus> = {};
  let next = 0;
  async function worker() {
    while (next < vehicles.length) {
      const vehicle = vehicles[next++];
      statuses[vehicle.id] = await api.vehicleStatus(vehicle.id);
    }
  }
  await Promise.all(Array.from({ length: STATUS_CONCURRENCY }, worker));
  return statuses;
}

/** Loads the geofences and vehicles shared by the map and the panels. */
export function useFleet() {
  const [geofences, setGeofences] = useState<Geofence[]>([]);
  const [vehicles, setVehicles] = useState<Vehicle[]>([]);
  const [statuses, setStatuses] = useState<Record<string, VehicleStatus>>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const reload = useCallback(async () => {
    try {
      const [nextGeofences, nextVehicles] = await Promise.all([api.listGeofences(), api.listVehicles()]);
      const nextStatuses = await fetchStatuses(nextVehicles);
      setGeofences(nextGeofences);
      setVehicles(nextVehicles);
      setStatuses(nextStatuses);
      setError(null);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setLoading(false);
    }
  }, []);

  const refreshVehicle = useCallback(async (vehicleId: string) => {
    try {
      const status = await api.vehicleStatus(vehicleId);
      setStatuses((current) => ({ ...current, [vehicleId]: status }));
    } catch (cause) {
      console.error('Could not refresh vehicle', vehicleId, cause);
    }
  }, []);

  useEffect(() => {
    void reload();
  }, [reload]);

  return { geofences, vehicles, statuses, loading, error, reload, refreshVehicle };
}
