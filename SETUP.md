# Geofencing & Real-time Alert System: Setup

## Prerequisites

| Tool | Needed for |
| --- | --- |
| Docker with Compose v2 | Running the stack (the only hard requirement) |
| Go 1.26 | Optional, for running the backend outside Docker |

## Run with Docker Compose

```bash
cp .env.example .env   # then set JWT_SECRET in .env before starting
docker compose up -d --build
curl http://localhost:8080/health
```

This starts PostgreSQL/PostGIS and the API. Migrations run automatically when the API starts.

Before starting Compose, set a private JWT signing secret in `.env`. On Windows PowerShell, generate one with:

```powershell
[Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
```

Copy the result into `.env` as `JWT_SECRET=...`. Leave `ALLOWED_ORIGINS=http://localhost:5173` for the local frontend, or set it to the exact browser origin(s) that will host the frontend. Open the frontend and choose **Create an account** to register. Passwords are stored as bcrypt hashes, access tokens expire after 15 minutes, and refresh sessions rotate in a Secure, HttpOnly cookie. A session expires after 30 days of inactivity and has a 90-day maximum lifetime. Keep the signing secret private and use HTTPS outside local development.

If port 8080 is taken, set `API_PORT` in `.env` and use that port below. To stop the stack, run `docker compose down`; add `-v` to also delete the data.

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `DATABASE_URL` | required (set by Compose) | PostgreSQL connection string; the database must allow the `postgis` extension |
| `JWT_SECRET` | required | Private secret of at least 32 characters used to sign access tokens |
| `PORT` | `8080` | Port the server listens on inside the container |
| `API_PORT` | `8080` | Compose only: port published on the host |
| `ALLOWED_ORIGINS` | `http://localhost:5173` | Explicit comma-separated browser origins for CORS, WebSocket, and refresh-token CSRF protection. Wildcards are rejected. |
| `AUTH_REQUIRED` | `true` | Set to `false` to accept requests without a token; they then act on one shared workspace, which lets the documented endpoints be tested exactly as specified. `GET /health` reports the current value as `auth_required`. |
| `LOCATION_RATE_PER_SEC` | `20` | Sustained location updates allowed per vehicle; `0` disables the limit |
| `LOCATION_RATE_BURST` | `40` | Burst allowance per vehicle |

## Run the backend without Docker

Start a PostGIS database, then. In PowerShell, set the database URL and generate a private JWT secret in the same terminal before starting the server:

```powershell
Set-Location backend
$env:DATABASE_URL = 'postgres://postgres:YOUR_PASSWORD@localhost:5432/geofence?sslmode=disable'
$env:JWT_SECRET = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
go run ./cmd/server
```

Replace `YOUR_PASSWORD` with your PostgreSQL password.

```bash
cd backend
DATABASE_URL='postgres://geofence:geofence_dev@localhost:5432/geofence?sslmode=disable' go run ./cmd/server
```

## Tests

The frontend keeps the short-lived access token in memory. The refresh token is stored in a Secure, HttpOnly cookie, rotated on refresh, and revoked on logout or detected reuse. Use HTTPS in deployments and never expose the signing secret to the frontend.

```bash
cd backend
go test ./...
```

The store tests exercise real PostGIS queries and are skipped unless `TEST_DATABASE_URL` is set. To run everything with Docker alone, while the stack is up:

```bash
docker compose exec db createdb -U geofence geofence_test
docker run --rm --network geofence-tracker_default -v "$PWD/backend:/src" -w /src \
  -e TEST_DATABASE_URL='postgres://geofence:geofence_dev@db:5432/geofence_test?sslmode=disable' \
  golang:1.26 go test -race -count=1 ./...
```

## API testing guide

Every application endpoint needs a `Bearer` access token, obtained from `POST /auth/register` or `POST /auth/login` as shown below. To call the endpoints exactly as the assessment lists them, without any token, set `AUTH_REQUIRED=false` in `.env`, restart with `docker compose up -d`, and drop the `Authorization` headers and the `bearer.` WebSocket subprotocol from the commands below.

```bash
API=http://localhost:8080

# Create an account and save the short-lived access token.
TOKEN=$(curl -s -c refresh-cookies.txt -H 'Content-Type: application/json' \
  -d '{"email":"driver@example.com","password":"correct horse battery"}' \
  $API/auth/register | jq -r '.access_token')

# Refresh rotates the HttpOnly cookie and returns a new short-lived access token.
TOKEN=$(curl -s -b refresh-cookies.txt -c refresh-cookies.txt \
  -H 'Origin: http://localhost:5173' -X POST $API/auth/refresh | jq -r '.access_token')

# 1. Create a restricted geofence
curl -s -X POST $API/geofences -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
  "name": "Downtown Delivery Zone",
  "description": "Main delivery area",
  "coordinates": [[37.7749,-122.4194],[37.7849,-122.4194],[37.7849,-122.4094],[37.7749,-122.4094],[37.7749,-122.4194]],
  "category": "restricted_zone"
}'

# 2. Register a vehicle
curl -s -X POST $API/vehicles -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
  "vehicle_number": "KA-01-AB-1234", "driver_name": "John Doe", "vehicle_type": "truck", "phone": "+1234567890"
}'

# 3. Alert on entry and exit (use the IDs returned above; omit vehicle_id for all vehicles)
curl -s -X POST $API/alerts/configure -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
  "geofence_id": "geo_1", "vehicle_id": "veh_1", "event_type": "both"
}'

# 4. In a second terminal, listen for alerts
npx wscat -c ws://localhost:8080/ws/alerts -s fenceline -s "bearer.$TOKEN"

# 5. Move the vehicle into the zone; the alert arrives on the WebSocket
curl -s -X POST $API/vehicles/location -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d "{
  \"vehicle_id\": \"veh_1\", \"latitude\": 37.78, \"longitude\": -122.415,
  \"timestamp\": \"$(date -u +%FT%TZ)\"
}"

# 6. Read the results
curl -s -H "Authorization: Bearer $TOKEN" $API/vehicles/location/veh_1
curl -s -H "Authorization: Bearer $TOKEN" "$API/violations/history?vehicle_id=veh_1&limit=100"
curl -s -H "Authorization: Bearer $TOKEN" "$API/geofences?category=restricted_zone"
curl -s -H "Authorization: Bearer $TOKEN" $API/vehicles
curl -s -H "Authorization: Bearer $TOKEN" "$API/alerts?geofence_id=geo_1"

# Logout revokes this refresh-token family.
curl -s -b refresh-cookies.txt -H 'Origin: http://localhost:5173' \
  -X POST $API/auth/logout
```

### Behaviour worth knowing

- **Boundaries count as inside.** A point exactly on a polygon's edge or corner is inside the geofence.
- **Out-of-order reports.** A report older than the vehicle's newest position is kept in history but changes nothing else. The response has `location_updated: false` and describes the newest position.
- **Future timestamps.** Anything more than 5 minutes ahead of the server is rejected.
- **History and alerts differ.** Every entry and exit is recorded in `/violations/history`. Only events matching an active alert rule are pushed over the WebSocket, once per event however many rules match.
- **Restricted zones alert by default.** Creating a `restricted_zone` also creates an active entry rule for all vehicles. It can be paused or deleted like any other rule.
- **Configuring a rule is idempotent.** Posting a rule that already exists returns it and makes it active.
- **Status codes.** Creating a resource returns `201`. Errors use `400`, `401`, `404`, `409`, `413` and `429`, with a body of `{"error", "details", "time_ns"}`.

### Additions beyond the required endpoints

| Addition | Details |
| --- | --- |
| `PATCH /alerts/{alert_id}` | Body `{"status": "active" \| "inactive"}` |
| `DELETE /alerts/{alert_id}` | Removes a rule |
| `GET /health` | Checks database connectivity |
| `limit` / `offset` | Optional on every list endpoint (maximum 500); `total_count` is included when paging |

## Architecture

```
POST /vehicles/location
        │
   internal/api ── validates, rate limits, measures time_ns
        │
   internal/store ── one transaction with the vehicle row locked:
        │             save history → find containing geofences (PostGIS, GiST index)
        │             → compare with previous set → save events and alerts
        │   commit
        ▼
   internal/realtime ── Dispatcher queue → Hub → every WebSocket client
```

| Path | Responsibility |
| --- | --- |
| `backend/cmd/server` | Wiring, startup and graceful shutdown |
| `backend/internal/api` | Routes, request validation, response format, middleware |
| `backend/internal/store` | SQL, PostGIS queries, migrations |
| `backend/internal/realtime` | WebSocket hub and asynchronous dispatcher |
| `backend/internal/model` | Domain types and entry/exit detection |
| `backend/internal/geo` | Coordinate and polygon validation |
| `backend/internal/ratelimit` | Per-vehicle token bucket |

### Known limitations

- Polygons crossing the antimeridian (±180° longitude) are rejected with a `400`, because containment is computed on planar lat/lon geometry. Any polygon with an edge spanning more than 180° of longitude is treated this way.
- The WebSocket hub and rate limiter live in one process. Running several instances needs a shared channel such as Redis or PostgreSQL `LISTEN/NOTIFY`.
- Alerts raised while a client is disconnected are stored but not replayed to it on reconnect.

## Publish the backend image

```bash
cd backend
docker build -t <dockerhub-user>/geofence-backend:latest .
docker login
docker push <dockerhub-user>/geofence-backend:latest
```

The image is a two-stage build: Go compiles a static binary, which runs in a distroless image as a non-root user on port 8080. It needs only the environment variables from the [Configuration](#configuration) table.

## Deploy the backend

Any host that runs a Docker image works, for example Render, Railway, Fly.io or a VM with Docker Compose. Provide:

1. A PostgreSQL database with the PostGIS extension available (managed PostGIS from the host, Neon, Supabase, or the `postgis/postgis` image). The API creates the extension and all tables itself on first start.
2. `DATABASE_URL`, `JWT_SECRET` and `ALLOWED_ORIGINS` set to the exact deployed frontend origin, such as `https://your-app.vercel.app`.
3. HTTPS, which hosted platforms provide. The refresh-token cookie is marked `Secure` and `SameSite=None`, so the browser only sends it over HTTPS and only when the backend origin allows credentials.

Check `https://<backend-host>/health` once it is up, then deploy the frontend with `VITE_API_URL` pointing at that host. Browsers that block third-party cookies (Safari by default) cannot keep a sign-in across page reloads when the frontend and backend are on different sites; signing in again, or running with `AUTH_REQUIRED=false`, avoids this.

## Frontend

The dashboard is a React and TypeScript app built with Vite and Leaflet. It needs Node.js 22 or later.

```bash
cd frontend
cp .env.example .env   # set VITE_API_URL to your backend, for example http://localhost:8080
npm install
npm run dev            # http://localhost:5173
```

`npm test` runs the unit tests and `npm run build` type-checks and produces `dist/`.

To deploy to Vercel, Netlify or Cloudflare Pages, use `frontend` as the root directory, `npm run build` as the build command and `dist` as the output directory. Set `VITE_API_URL` to the backend's `https://` URL, then set the backend's `ALLOWED_ORIGINS` to the frontend's URL. The WebSocket address is derived from `VITE_API_URL`.

### Using the dashboard

| Tab | What you can do |
| --- | --- |
| Geofences | Choose **New geofence** and click each corner on the map, or enter coordinates. Filter by category; select a geofence to zoom to it. |
| Vehicles | Register vehicles and see each one's position and geofences. Use **Move on map** to place a vehicle with one click, or **Enter position** to type coordinates and an optional time. Select a marker on the map to find its vehicle. |
| Alert rules | Create rules such as "any vehicle enters a zone", for one vehicle or all. Pause, resume or delete them. |
| Live alerts | See alerts as they arrive. Toasts appear on every tab, and the status in the header shows the connection. |
| History | Filter past events by vehicle, geofence and date range, with pagination. |

To see an alert, create a restricted zone and move a vehicle inside. Other categories need an alert rule first. A **Get started** guide walks through these steps on first use, and `Esc` cancels drawing or moving.
