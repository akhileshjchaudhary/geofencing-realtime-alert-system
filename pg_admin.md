# Database Design and pgAdmin Guide

The application uses PostgreSQL 16 with PostGIS 3.4. It owns **10 tables** in the `public` schema. The schema is created automatically by the backend from the SQL files in [`backend/internal/store/migrations`](backend/internal/store/migrations) when it starts.

## Tables at a glance

| Table | Purpose | Written when |
| --- | --- | --- |
| `app_users` | Login email and bcrypt password hash for each account | An account is registered |
| `geofences` | Virtual boundaries stored as polygons | A geofence is created |
| `vehicles` | Registered vehicles and drivers | A vehicle is registered |
| `vehicle_locations` | Every location report ever received | Every location update |
| `vehicle_state` | The newest known position of each vehicle | A location update that is not out of date |
| `vehicle_geofence_state` | The geofences each vehicle is currently inside | A vehicle enters or exits a geofence |
| `alert_rules` | Which geofence events should raise alerts | A rule is configured, or a restricted zone is created |
| `geofence_events` | History of every entry and exit | A vehicle enters or exits a geofence |
| `alert_notifications` | Alerts sent to WebSocket clients | An event matches an active rule |
| `schema_migrations` | Migrations already applied | The backend starts and applies a new migration |

## Relationships

```text
vehicles  1 ──── * vehicle_locations
vehicles  1 ──── 0..1 vehicle_state
vehicles  1 ──── * vehicle_geofence_state * ──── 1 geofences
vehicles  1 ──── * geofence_events        * ──── 1 geofences
vehicles  0..1 ─ * alert_rules            * ──── 1 geofences
geofence_events 1 ──── 0..1 alert_notifications
```

All foreign keys use `ON DELETE CASCADE`. A `NULL` `alert_rules.vehicle_id` means the rule applies to all vehicles.

## Table details

Coordinates in `geometry` columns are WGS 84 (SRID 4326), and PostGIS stores them in longitude, latitude order. The API uses latitude, longitude order and converts between the two.

### `app_users`

Stores account credentials. Passwords are saved as bcrypt hashes; the original password is never stored.

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | Generated identity | Primary key |
| `email` | `text` | No | | Unique account email |
| `password_hash` | `text` | No | | Bcrypt password hash |
| `created_at` | `timestamptz` | No | `now()` | |

### `geofences`

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `text` | No | `'geo_' \|\| nextval('geofence_id_seq')` | Primary key |
| `name` | `text` | No | | |
| `description` | `text` | No | `''` | |
| `category` | `text` | No | | `delivery_zone`, `restricted_zone`, `toll_zone` or `customer_area` |
| `boundary` | `geometry(Polygon, 4326)` | No | | The polygon |
| `status` | `text` | No | `'active'` | `active` or `inactive` |
| `created_at` | `timestamptz` | No | `now()` | |

**Indexes:** `geofences_boundary_idx` (GiST on `boundary`, used for point-in-polygon lookups) and `geofences_category_idx` (`category`).

### `vehicles`

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `text` | No | `'veh_' \|\| nextval('vehicle_id_seq')` | Primary key |
| `vehicle_number` | `text` | No | | Unique |
| `driver_name` | `text` | No | | |
| `vehicle_type` | `text` | No | | |
| `phone` | `text` | No | | |
| `status` | `text` | No | `'active'` | `active` or `inactive` |
| `created_at` | `timestamptz` | No | `now()` | |

### `vehicle_locations`

An append-only record of every report, including out-of-order ones.

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | Generated identity | Primary key |
| `vehicle_id` | `text` | No | | References `vehicles(id)` |
| `location` | `geometry(Point, 4326)` | No | | |
| `recorded_at` | `timestamptz` | No | | When the vehicle recorded the position |
| `received_at` | `timestamptz` | No | `now()` | When the server received it |

**Index:** `vehicle_locations_vehicle_time_idx` (`vehicle_id`, `recorded_at DESC`).

### `vehicle_state`

One row per vehicle that has reported, so reads never scan the history table.

| Column | Type | Null | Notes |
| --- | --- | --- | --- |
| `vehicle_id` | `text` | No | Primary key; references `vehicles(id)` |
| `location` | `geometry(Point, 4326)` | No | Newest position |
| `recorded_at` | `timestamptz` | No | Time of that position |

### `vehicle_geofence_state`

Entries and exits are detected by comparing this set with the geofences containing the new position.

| Column | Type | Null | Notes |
| --- | --- | --- | --- |
| `vehicle_id` | `text` | No | Part of primary key; references `vehicles(id)` |
| `geofence_id` | `text` | No | Part of primary key; references `geofences(id)` |
| `entered_at` | `timestamptz` | No | When the vehicle entered |

### `alert_rules`

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `text` | No | `'alert_' \|\| nextval('alert_rule_id_seq')` | Primary key |
| `geofence_id` | `text` | No | | References `geofences(id)` |
| `vehicle_id` | `text` | Yes | | References `vehicles(id)`; `NULL` means all vehicles |
| `event_type` | `text` | No | | `entry`, `exit` or `both` |
| `status` | `text` | No | `'active'` | `active` or `inactive` |
| `created_at` | `timestamptz` | No | `now()` | |

**Indexes:** `alert_rules_unique_idx` (unique on `geofence_id`, `COALESCE(vehicle_id, '')`, `event_type`) and `alert_rules_vehicle_idx` (`vehicle_id`).

Creating a `restricted_zone` also inserts an active `entry` rule with a `NULL` `vehicle_id`.

### `geofence_events`

Every entry and exit, whether or not a rule asked for an alert. This table serves `GET /violations/history`.

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `text` | No | `'viol_' \|\| nextval('violation_id_seq')` | Primary key |
| `vehicle_id` | `text` | No | | References `vehicles(id)` |
| `geofence_id` | `text` | No | | References `geofences(id)` |
| `event_type` | `text` | No | | `entry` or `exit` |
| `latitude` | `double precision` | No | | |
| `longitude` | `double precision` | No | | |
| `occurred_at` | `timestamptz` | No | | |

**Indexes:** `geofence_events_time_idx` (`occurred_at DESC`, `id`), `geofence_events_vehicle_time_idx` (`vehicle_id`, `occurred_at DESC`) and `geofence_events_geofence_time_idx` (`geofence_id`, `occurred_at DESC`).

### `alert_notifications`

One row per alert sent to clients. Its content comes from joining the event, vehicle and geofence.

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `text` | No | `'evt_' \|\| nextval('alert_notification_id_seq')` | Primary key; sent as the WebSocket `event_id` |
| `event_id` | `text` | No | | Unique; references `geofence_events(id)` |
| `created_at` | `timestamptz` | No | `now()` | |

### `schema_migrations`

| Column | Type | Null | Default | Notes |
| --- | --- | --- | --- | --- |
| `version` | `text` | No | | Primary key; the migration file name |
| `applied_at` | `timestamptz` | No | `now()` | |

The backend creates this table itself at startup, so it is not part of `001_init.sql`.

## Full schema (SQL)

This is the content of `001_init.sql`. The backend also runs later migration files automatically; `002_users.sql` creates the `app_users` table.

```sql
CREATE EXTENSION IF NOT EXISTS postgis;

CREATE SEQUENCE geofence_id_seq;
CREATE SEQUENCE vehicle_id_seq;
CREATE SEQUENCE alert_rule_id_seq;
CREATE SEQUENCE violation_id_seq;
CREATE SEQUENCE alert_notification_id_seq;

CREATE TABLE geofences (
    id          text PRIMARY KEY DEFAULT ('geo_' || nextval('geofence_id_seq')),
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    category    text NOT NULL CHECK (category IN ('delivery_zone', 'restricted_zone', 'toll_zone', 'customer_area')),
    boundary    geometry(Polygon, 4326) NOT NULL,
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX geofences_boundary_idx ON geofences USING GIST (boundary);
CREATE INDEX geofences_category_idx ON geofences (category);

CREATE TABLE vehicles (
    id             text PRIMARY KEY DEFAULT ('veh_' || nextval('vehicle_id_seq')),
    vehicle_number text NOT NULL UNIQUE,
    driver_name    text NOT NULL,
    vehicle_type   text NOT NULL,
    phone          text NOT NULL,
    status         text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE vehicle_locations (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    vehicle_id  text NOT NULL REFERENCES vehicles (id) ON DELETE CASCADE,
    location    geometry(Point, 4326) NOT NULL,
    recorded_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX vehicle_locations_vehicle_time_idx ON vehicle_locations (vehicle_id, recorded_at DESC);

CREATE TABLE vehicle_state (
    vehicle_id  text PRIMARY KEY REFERENCES vehicles (id) ON DELETE CASCADE,
    location    geometry(Point, 4326) NOT NULL,
    recorded_at timestamptz NOT NULL
);

CREATE TABLE vehicle_geofence_state (
    vehicle_id  text NOT NULL REFERENCES vehicles (id) ON DELETE CASCADE,
    geofence_id text NOT NULL REFERENCES geofences (id) ON DELETE CASCADE,
    entered_at  timestamptz NOT NULL,
    PRIMARY KEY (vehicle_id, geofence_id)
);

CREATE TABLE alert_rules (
    id          text PRIMARY KEY DEFAULT ('alert_' || nextval('alert_rule_id_seq')),
    geofence_id text NOT NULL REFERENCES geofences (id) ON DELETE CASCADE,
    vehicle_id  text REFERENCES vehicles (id) ON DELETE CASCADE,
    event_type  text NOT NULL CHECK (event_type IN ('entry', 'exit', 'both')),
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX alert_rules_unique_idx ON alert_rules (geofence_id, COALESCE(vehicle_id, ''), event_type);
CREATE INDEX alert_rules_vehicle_idx ON alert_rules (vehicle_id);

CREATE TABLE geofence_events (
    id          text PRIMARY KEY DEFAULT ('viol_' || nextval('violation_id_seq')),
    vehicle_id  text NOT NULL REFERENCES vehicles (id) ON DELETE CASCADE,
    geofence_id text NOT NULL REFERENCES geofences (id) ON DELETE CASCADE,
    event_type  text NOT NULL CHECK (event_type IN ('entry', 'exit')),
    latitude    double precision NOT NULL,
    longitude   double precision NOT NULL,
    occurred_at timestamptz NOT NULL
);

CREATE INDEX geofence_events_time_idx ON geofence_events (occurred_at DESC, id);
CREATE INDEX geofence_events_vehicle_time_idx ON geofence_events (vehicle_id, occurred_at DESC);
CREATE INDEX geofence_events_geofence_time_idx ON geofence_events (geofence_id, occurred_at DESC);

CREATE TABLE alert_notifications (
    id         text PRIMARY KEY DEFAULT ('evt_' || nextval('alert_notification_id_seq')),
    event_id   text NOT NULL UNIQUE REFERENCES geofence_events (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now()
);
```

## Viewing the database in pgAdmin

The Docker Compose database does not publish a port on the host, so a pgAdmin installed on your computer cannot reach it directly. The simplest route is to run pgAdmin in Docker on the same network, while the stack is up:

```bash
docker run -d --name pgadmin --network geofence-tracker_default -p 5050:80 \
  -e PGADMIN_DEFAULT_EMAIL=admin@example.com \
  -e PGADMIN_DEFAULT_PASSWORD=admin \
  dpage/pgadmin4
```

Open http://localhost:5050, sign in with the email and password above, and choose **Add New Server**:

| Setting | Value |
| --- | --- |
| Name | Any name, for example `Geofence` |
| Host name/address | `db` |
| Port | `5432` |
| Maintenance database | `geofence` |
| Username | `geofence` |
| Password | `geofence_dev`, or your `POSTGRES_PASSWORD` if you changed it |

The tables are under **Databases > geofence > Schemas > public > Tables**.

You will also see `spatial_ref_sys`, plus the `tiger` and `topology` schemas. These come from PostGIS and the database image, and are not part of the application design.

To remove pgAdmin afterwards, run `docker rm -f pgadmin`.

### Useful queries

Read a geofence boundary as text:

```sql
SELECT id, name, category, ST_AsText(boundary) AS boundary FROM geofences;
```

See each vehicle's newest position:

```sql
SELECT v.vehicle_number, ST_Y(s.location) AS latitude, ST_X(s.location) AS longitude, s.recorded_at
FROM vehicle_state s
JOIN vehicles v ON v.id = s.vehicle_id;
```

See recent entries and exits, and whether each raised an alert:

```sql
SELECT e.id, v.vehicle_number, g.name AS geofence, e.event_type, e.occurred_at, n.id AS alert_id
FROM geofence_events e
JOIN vehicles v ON v.id = e.vehicle_id
JOIN geofences g ON g.id = e.geofence_id
LEFT JOIN alert_notifications n ON n.event_id = e.id
ORDER BY e.occurred_at DESC
LIMIT 50;
```
