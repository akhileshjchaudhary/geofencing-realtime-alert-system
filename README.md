# Fenceline: Geofencing & Real-time Vehicle Alert System

A full-stack geofencing and vehicle tracking system built for the MapUp full-stack developer assessment.
Users draw virtual boundaries (geofences) on a map, register vehicles, post location updates, and receive
live WebSocket alerts the moment a vehicle enters or exits a zone.

| Part | Stack |
| --- | --- |
| Backend | Go 1.26, PostgreSQL 16 + PostGIS 3.4, Gorilla WebSocket, Docker |
| Frontend | React 19, TypeScript, Vite, Leaflet |

## Links

| Item | Link |
| --- | --- |
| Backend Docker image | [akhileshchaudhary/geofence-backend](https://hub.docker.com/r/akhileshchaudhary/geofence-backend) (`docker pull akhileshchaudhary/geofence-backend:latest`) |
| Deployed backend | [https://geofencing-backend-isp0.onrender.com](https://geofencing-backend-isp0.onrender.com) (health check: [/health](https://geofencing-backend-isp0.onrender.com/health)) |
| Deployed frontend | [https://geofencing-realtime-alert-system-ten.vercel.app](https://geofencing-realtime-alert-system-ten.vercel.app) |
| Video walkthrough (30–45 min) | [Watch the video](https://drive.google.com/file/d/1WutaL5RNQkF2wL6A4W2uiTShBiqra3Wt/view?usp=sharing) |

## Quick start

```bash
cp .env.example .env            # set JWT_SECRET (any private string of 32+ characters)
docker compose up -d --build    # PostGIS + API on http://localhost:8080
cd frontend && cp .env.example .env && npm install && npm run dev   # http://localhost:5173
```

The complete guide, including every curl example, is in [SETUP.md](SETUP.md). A step-by-step guide for a
fresh machine is in [HOW_TO_RUN.md](HOW_TO_RUN.md), and the database design is in [pg_admin.md](pg_admin.md).

## What is implemented

**Required API** (all responses carry `time_ns` as a string):

| Endpoint | Purpose |
| --- | --- |
| `POST /geofences`, `GET /geofences?category=` | Create and list polygon geofences |
| `POST /vehicles`, `GET /vehicles` | Register and list vehicles |
| `POST /vehicles/location` | Store a position, detect entry/exit, trigger alerts |
| `GET /vehicles/location/{vehicle_id}` | Current position and containing geofences |
| `POST /alerts/configure`, `GET /alerts` | Alert rules per geofence, vehicle (optional) and event type |
| `GET /violations/history` | Entry/exit history with filters, `limit` (default 50, max 500) and `total_count` |
| `GET /ws/alerts` | WebSocket feed of alerts in the specified message format |

**Frontend**: interactive map for drawing geofences and placing vehicles, geofence and vehicle management,
location updates by map click or coordinates, alert-rule configuration, a live alert feed with toasts, and
paginated, filterable violation history. Loading, empty and error states throughout; responsive layout.

**Bonus items**: JWT authentication with rotating refresh tokens, per-vehicle rate limiting on location
updates, pagination on every list endpoint, and unit tests (Go and Vitest).

## Authentication note for reviewers

All application endpoints require a `Bearer` access token by default (`POST /auth/register` then
`POST /auth/login`). To test the endpoints exactly as written in the assessment, without tokens, start the
backend with `AUTH_REQUIRED=false`; every request then acts on one shared workspace and the frontend skips
the sign-in screen. See [SETUP.md](SETUP.md#configuration).

## Repository layout

```
backend/    Go API, WebSocket hub, migrations, Dockerfile
frontend/   React dashboard (Vite)
docker-compose.yml, .env.example
SETUP.md, HOW_TO_RUN.md, pg_admin.md, WORK_SUMMARY.md
```

## Submission checklist

- [ ] Private GitHub repository with the nine reviewers added as collaborators
- [ ] Backend image pushed to Docker Hub (see "Publish the backend image" in SETUP.md)
- [ ] Backend deployed (Docker-capable host with a PostGIS database)
- [ ] Frontend deployed to Vercel, Netlify or Cloudflare Pages with `VITE_API_URL` set
- [ ] Backend `ALLOWED_ORIGINS` set to the deployed frontend origin
- [ ] Video recorded and linked above
- [ ] Google form submitted
