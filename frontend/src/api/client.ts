import type {
  AlertRule,
  Geofence,
  LocationResult,
  LocationUpdate,
  NewAlertRule,
  NewGeofence,
  NewVehicle,
  Vehicle,
  VehicleStatus,
  ViolationPage,
  ViolationQuery,
} from './types';

const API_URL = (import.meta.env.VITE_API_URL ?? 'http://localhost:8080').replace(/\/+$/, '');
const TOKEN_KEY = 'fenceline.access_token';
const EMAIL_KEY = 'fenceline.account_email';
let accessToken: string | null = null;

localStorage.removeItem(TOKEN_KEY);

export function getAccessToken(): string | null {
  return accessToken;
}

export function saveAccessToken(token: string, email: string): void {
  accessToken = token;
  localStorage.setItem(EMAIL_KEY, email);
}

export function getAccountEmail(): string {
  return localStorage.getItem(EMAIL_KEY) ?? '';
}

export function clearAccessToken(): void {
  accessToken = null;
  localStorage.removeItem(TOKEN_KEY);
  localStorage.removeItem(EMAIL_KEY);
}

let refreshInFlight: Promise<AuthResponse> | null = null;

export class ApiError extends Error {
  readonly status: number;
  readonly details: string[];

  constructor(message: string, status: number, details: string[] = []) {
    super(message);
    this.status = status;
    this.details = details;
  }
}

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'DELETE';
  body?: unknown;
  signal?: AbortSignal;
}

async function send(path: string, method: NonNullable<RequestOptions['method']>, body: unknown, signal: AbortSignal | undefined, token: string | null): Promise<Response> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (token) headers.Authorization = `Bearer ${token}`;

  try {
    return await fetch(API_URL + path, {
      method,
      headers,
      signal,
      credentials: 'include',
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch (cause) {
    if (signal?.aborted) throw cause;
    throw new ApiError("Can't reach the server. Check that the backend is running and try again.", 0);
  }
}

async function refreshAccessToken(): Promise<AuthResponse> {
  async function rotate(): Promise<AuthResponse> {
    return send('/auth/refresh', 'POST', undefined, undefined, null)
      .then(async (response) => {
        const payload = await response.json().catch(() => null);
        if (!response.ok) {
          throw new ApiError(payload?.error ?? `The request failed (${response.status}).`, response.status, payload?.details ?? []);
        }
        return payload as AuthResponse;
      });
  }
  if (!refreshInFlight) {
    const coordinated = () => navigator.locks
      ? navigator.locks.request('fenceline-refresh-token', rotate)
      : rotate();
    refreshInFlight = coordinated().finally(() => {
      refreshInFlight = null;
    });
  }
  return refreshInFlight;
}

async function request<T>(path: string, { method = 'GET', body, signal }: RequestOptions = {}): Promise<T> {
  const originalToken = getAccessToken();
  let token = originalToken;
  let response = await send(path, method, body, signal, token);

  if (response.status === 401 && originalToken && !path.startsWith('/auth/')) {
    try {
      const refreshed = await refreshAccessToken();
      saveAccessToken(refreshed.access_token, refreshed.email);
      token = refreshed.access_token;
      response = await send(path, method, body, signal, token);
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 401 && getAccessToken() === originalToken) {
        clearAccessToken();
        window.dispatchEvent(new Event('auth:expired'));
      }
      throw cause;
    }
  }

  const payload = await response.json().catch(() => null);
  if (!response.ok) {
    if (response.status === 401 && token && getAccessToken() === token) {
      clearAccessToken();
      window.dispatchEvent(new Event('auth:expired'));
    }
    throw new ApiError(payload?.error ?? `The request failed (${response.status}).`, response.status, payload?.details ?? []);
  }
  return payload as T;
}

/** Turns any thrown value into a sentence that can be shown to the user. */
export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.details.length > 0) {
      return error.details.map((detail) => detail.charAt(0).toUpperCase() + detail.slice(1)).join('. ') + '.';
    }
    return error.message.charAt(0).toUpperCase() + error.message.slice(1);
  }
  return 'Something went wrong. Please try again.';
}

function queryString(params: object): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value));
  }
  const encoded = search.toString();
  return encoded ? `?${encoded}` : '';
}

export function alertSocketUrl(): string {
  return `${API_URL.replace(/^http/, 'ws')}/ws/alerts`;
}

export function alertSocketProtocols(): string[] {
  const token = getAccessToken();
  return token ? ['fenceline', `bearer.${token}`] : ['fenceline'];
}

export const api = {
  register: (email: string, password: string) =>
    request<AuthResponse>('/auth/register', { method: 'POST', body: { email, password } }),
  login: (email: string, password: string) =>
    request<AuthResponse>('/auth/login', { method: 'POST', body: { email, password } }),
  refresh: () => request<AuthResponse>('/auth/refresh', { method: 'POST' }),
  logout: () => request<{ logged_out: boolean }>('/auth/logout', { method: 'POST' }),
  health: () => request<HealthResponse>('/health'),

  listGeofences: () => request<{ geofences: Geofence[] }>('/geofences').then((r) => r.geofences),
  createGeofence: (input: NewGeofence) =>
    request<{ id: string; name: string; status: string }>('/geofences', { method: 'POST', body: input }),

  listVehicles: () => request<{ vehicles: Vehicle[] }>('/vehicles').then((r) => r.vehicles),
  createVehicle: (input: NewVehicle) =>
    request<{ id: string; vehicle_number: string; status: string }>('/vehicles', { method: 'POST', body: input }),

  updateLocation: (input: LocationUpdate) =>
    request<LocationResult>('/vehicles/location', { method: 'POST', body: input }),
  vehicleStatus: (id: string) => request<VehicleStatus>(`/vehicles/location/${encodeURIComponent(id)}`),

  listAlertRules: (signal?: AbortSignal) =>
    request<{ alerts: AlertRule[] }>('/alerts', { signal }).then((r) => r.alerts),
  createAlertRule: (input: NewAlertRule) =>
    request<{ alert_id: string }>('/alerts/configure', { method: 'POST', body: input }),
  setAlertRuleStatus: (id: string, status: 'active' | 'inactive') =>
    request<AlertRule>(`/alerts/${encodeURIComponent(id)}`, { method: 'PATCH', body: { status } }),
  deleteAlertRule: (id: string) =>
    request<{ deleted: boolean }>(`/alerts/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  listViolations: (query: ViolationQuery, signal?: AbortSignal) =>
    request<ViolationPage>(`/violations/history${queryString(query)}`, { signal }),
};

export interface AuthResponse {
  access_token: string;
  token_type: 'Bearer';
  expires_in: number;
  email: string;
}

export interface HealthResponse {
  status: string;
  /** False when the backend runs with AUTH_REQUIRED=false and shares one workspace. */
  auth_required: boolean;
}
