# Work Summary: Backend and Frontend

Status as of 9 November 2026. The backend and frontend are complete and tested locally. They are not yet on GitHub, on Docker Hub or deployed.

## Backend (`backend/`)

The backend already existed when this work began. It was reviewed against the assessment, tested, and then changed in the four ways listed under [Changes made](#changes-made).

### What it contains

| Area | Implementation |
| --- | --- |
| Language and storage | Go 1.26, PostgreSQL 16, PostGIS 3.4 |
| Required endpoints | All 9, with the specified paths, methods and response fields |
| `time_ns` | Included as a string on every JSON response, including errors |
| Geofence detection | PostGIS `ST_Covers` with a GiST index; points on an edge or corner count as inside |
| Entry and exit detection | Compares the geofences a vehicle was in with those it is in now, inside one transaction holding a lock on the vehicle row |
| Real-time alerts | WebSocket at `/ws/alerts` using Gorilla WebSocket; queued only after the database commit, so the HTTP response is not blocked |
| Database | 10 tables, documented in [pg_admin.md](pg_admin.md) |
| Authentication | Email registration and login, bcrypt password hashes, 15-minute JWT access tokens, rotating and revocable refresh-token sessions |
| Bonus items | Per-user data isolation, refresh-token replay detection, per-vehicle rate limiting, JWT authentication, pagination, unit tests |
| Additions | `PATCH /alerts/{alert_id}`, `DELETE /alerts/{alert_id}`, `GET /health` |
| Containers | Multi-stage Dockerfile and Docker Compose; migrations run automatically at startup |

### Changes made

| Change | Before | After |
| --- | --- | --- |
| Restricted zones alert by default | Entering a restricted zone with no rule sent no alert | Creating a `restricted_zone` also creates an active "all vehicles, entry" rule in the same transaction |
| Invalid text | A NUL character or invalid UTF-8 returned `500` | Returns `400` on every endpoint |
| Antimeridian polygons | Accepted, and silently became a strip around the rest of the world | Rejected with `400` and a clear message |
| Repeating an alert rule | `POST /alerts/configure` returned `409` | Returns the existing rule and makes it active, so configuring a restricted zone's automatic rule cannot fail |

Tests were added for each change. The two existing tests affected by the new behaviour were updated.

## Frontend (`frontend/`)

The frontend was built from scratch with React 19, TypeScript, Vite 8 and Leaflet.

| Feature | What it does |
| --- | --- |
| Getting started | A 3-step guide for first use: draw a geofence, register a vehicle, move it on the map. It ticks off each step and disappears when finished. |
| Geofences | Draw by clicking the map, with Undo and Finish controls on the map, or enter coordinates. Filter by category on both the list and the map. Select a geofence to zoom to it. |
| Vehicles | Register vehicles and see each one's position and current geofences. Selecting a marker on the map finds its vehicle. |
| Location updates | Move a vehicle with one click on the map, or enter a position with the current time or a chosen time. The result shows which geofences the vehicle is inside. |
| Alert rules | Rules read as sentences, such as "Alert when any vehicle enters Yard", for one vehicle or all, on entry, exit or both. Pause, resume or delete them. |
| Live alerts | Real-time feed with an unread count and toasts on every tab. Vehicle markers pulse, and restricted-zone entries appear in red. |
| Violation history | Filter by vehicle, geofence and date range, with paging and a choice of page size. |
| Connection handling | Reconnects automatically with backoff, shows the connection status, and reports how many events happened while offline. |
| General | Loading, empty and error states, plus a layout that adapts to phone and tablet widths. |

### Code layout

| Path | Purpose |
| --- | --- |
| `src/api/` | Typed API client and response types |
| `src/hooks/useAlertSocket.ts` | WebSocket connection and reconnection |
| `src/hooks/useFleet.ts` | Geofences, vehicles and their current status |
| `src/components/AuthGate.tsx` | Account registration, login and JWT session |
| `src/hooks/useToasts.ts` | Notifications |
| `src/components/MapView.tsx` | Map, polygons, vehicle markers and click handling |
| `src/features/` | One panel per tab |
| `src/lib/coordinates.ts` | Coordinate parsing and polygon helpers, with unit tests |
| `src/App.tsx` | Shared state and layout |

## Documentation

| File | Contents |
| --- | --- |
| [SETUP.md](SETUP.md) | Setup, API testing guide, frontend usage, deployment settings and architecture |
| [pg_admin.md](pg_admin.md) | Database tables, full SQL and pgAdmin connection steps |

## Test results

From the last run on 9 November 2026:

| Check | Result |
| --- | --- |
| Backend `go vet` and tests with the race detector, against real PostGIS | Clean, all passing |
| Live API checks against the Docker image, including exact response fields and WebSocket delivery | 141 of 141 passed |
| Browser checks in Chrome, following a first-time user through every tab, plus error messages, a backend restart and small screen widths | 86 of 86 passed, no console errors |
| Frontend type-check, production build and unit tests | Build succeeded, 12 of 12 passed |
| Location update with 20,000 geofences loaded | 1.3 ms median, 9.4 ms maximum, with the GiST index in use (measured before the changes above, none of which touch location updates) |

The live API and browser checks were temporary scripts and are not included in the repository. The Go and frontend unit tests are.

### Not tested

- Real phones, and browsers other than Chrome
- JWT authentication against a running database/container (registration and token validation are covered by unit tests)
- The pgAdmin steps in `pg_admin.md`
- Any deployed environment

## Known limitations

- The WebSocket hub and rate limiter run in one process, so running several backend instances would need a shared channel such as Redis or PostgreSQL `LISTEN/NOTIFY`.
- Alerts raised while a client is disconnected are stored but not replayed; the frontend reports how many events were missed.
- Polygons with an edge spanning more than 180° of longitude are rejected.
- Restricted zones created before the default-rule change have no automatic rule.
- Access tokens stay in browser memory; refresh tokens are Secure, HttpOnly cookies. Use HTTPS in deployments and keep the JWT signing secret private.
- Refresh sessions expire after 30 days of inactivity or 90 days maximum; reuse of a rotated token revokes its session family.
- A location report older than the vehicle's newest position is saved to history but does not change its current state.

## Remaining work

1. Create the private GitHub repository and push the code.
2. Push the backend image to Docker Hub.
3. Deploy the backend and frontend, then test on the live URLs.
4. Add a README with the live URLs and video link.
5. Record the 30–45 minute video.
6. Add the nine reviewers, share the video and submit the Google form.

## Update: 12 November 2026

A review against the assessment specification found the code complete for every required endpoint, response field, validation rule, WebSocket message and frontend feature. The following were changed:

| Change | Reason |
| --- | --- |
| `AUTH_REQUIRED` setting (default `true`) | The assessment's endpoint contract has no authentication, and evaluation is "strict on endpoint structure". With `AUTH_REQUIRED=false` the documented endpoints and `/ws/alerts` work without tokens, acting on one shared workspace account; tokens that are presented are still verified. `GET /health` now reports `auth_required`, and the frontend skips the sign-in screen when it is false. |
| Root `README.md` | Required by the submission guidelines to hold the live URLs and the video link; it was missing. |
| `SETUP.md` | Documents `AUTH_REQUIRED`, how to publish the image to Docker Hub, and how to deploy the backend. |
| `backend/.dockerignore` | Excludes the local `server.exe` from the Docker build context. |
| Local `.env` | Added the `JWT_SECRET` that Compose requires, so `docker compose up` starts. |

Verified on this date: `go vet` and all Go unit tests pass (store tests still need `TEST_DATABASE_URL`); the frontend type-checks, builds and passes its 12 unit tests. Docker was not available on the review machine, so the Compose stack and the PostGIS-backed store tests were not re-run.

## Update: 12 November 2026 (plain-English code comments)

Every text file under `backend/` (28 Go files, 4 SQL migrations, Dockerfile, .dockerignore, go.mod)
now carries a `FILE OVERVIEW` header, a doc comment on every type, field, function and constant,
and step-by-step comments inside functions written for readers with no programming background.
Only comments were added; no code, SQL or test expectations changed. `go.sum` cannot hold comments.
Verified: `gofmt -l` clean, `go vet ./...` clean, `go test ./...` all packages ok
(store tests skip without `TEST_DATABASE_URL`).
