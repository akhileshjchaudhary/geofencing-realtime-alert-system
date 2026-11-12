-- FILE OVERVIEW
-- This is the first "migration": a script that builds the database tables the
-- application needs, like setting up labelled drawers in a new filing cabinet.
-- It runs once, automatically, the first time the server starts against an
-- empty database (see store.go, Migrate). Later migrations (002, 003, ...)
-- add to or adjust what this script creates. Lines starting with "--" are
-- comments and are ignored by the database.
--
-- Vocabulary used below:
--   table       a drawer: a grid of rows (records) and columns (fields).
--   PRIMARY KEY the column that uniquely identifies each row.
--   REFERENCES  this column must match a row in another table (a "foreign
--               key"); ON DELETE CASCADE means "if that row is deleted, delete
--               this one too", so no orphaned records are left behind.
--   index       a lookup aid, like the index at the back of a book, that lets
--               the database find matching rows without reading every row.
--   CHECK       a rule the database enforces on every write.
--   timestamptz a date and time with time zone.

-- PostGIS is the map add-on for PostgreSQL. It provides the geometry column
-- types and functions such as ST_Covers (point-in-shape test) used by the app.
CREATE EXTENSION IF NOT EXISTS postgis;

-- Counters used to build readable IDs such as geo_1, veh_2, alert_3.
-- Each call to nextval() hands out the next number.
CREATE SEQUENCE geofence_id_seq;
CREATE SEQUENCE vehicle_id_seq;
CREATE SEQUENCE alert_rule_id_seq;
CREATE SEQUENCE violation_id_seq;
CREATE SEQUENCE alert_notification_id_seq;

-- geofences: one row per zone drawn on the map.
CREATE TABLE geofences (
    -- id: readable identifier like "geo_7", generated automatically.
    id          text PRIMARY KEY DEFAULT ('geo_' || nextval('geofence_id_seq')),
    -- name: the label people see, for example "Warehouse A".
    name        text NOT NULL,
    -- description: optional free text; empty when not given.
    description text NOT NULL DEFAULT '',
    -- category: what kind of zone it is, limited to the four allowed values.
    category    text NOT NULL CHECK (category IN ('delivery_zone', 'restricted_zone', 'toll_zone', 'customer_area')),
    -- boundary: the zone's outline as a map polygon in GPS coordinates (4326).
    boundary    geometry(Polygon, 4326) NOT NULL,
    -- status: "active" zones are checked on every location update;
    -- "inactive" ones are kept but ignored.
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    -- created_at: when the zone was saved; set automatically.
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- Serves the point-in-polygon lookup that runs on every location update.
-- GIST is the index type PostGIS uses for shapes: it lets the database skip
-- zones that are nowhere near the vehicle instead of testing every zone.
CREATE INDEX geofences_boundary_idx ON geofences USING GIST (boundary);
-- Speeds up "list zones of category X".
CREATE INDEX geofences_category_idx ON geofences (category);

-- vehicles: one row per registered vehicle.
CREATE TABLE vehicles (
    -- id: readable identifier like "veh_3", generated automatically.
    id             text PRIMARY KEY DEFAULT ('veh_' || nextval('vehicle_id_seq')),
    -- vehicle_number: the number plate or fleet number. UNIQUE here means no
    -- two vehicles may share it (relaxed to per-user in migration 003).
    vehicle_number text NOT NULL UNIQUE,
    -- driver_name: who drives it.
    driver_name    text NOT NULL,
    -- vehicle_type: free text such as "truck" or "van".
    vehicle_type   text NOT NULL,
    -- phone: contact number for the driver.
    phone          text NOT NULL,
    -- status: "active" or "inactive".
    status         text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    -- created_at: when the vehicle was registered; set automatically.
    created_at     timestamptz NOT NULL DEFAULT now()
);

-- Append-only record of every location report, including out-of-order ones.
-- Nothing is ever updated here; it is the complete travel log of each vehicle.
CREATE TABLE vehicle_locations (
    -- id: a plain running number assigned by the database.
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- vehicle_id: which vehicle sent the report.
    vehicle_id  text NOT NULL REFERENCES vehicles (id) ON DELETE CASCADE,
    -- location: the reported point on the map in GPS coordinates.
    location    geometry(Point, 4326) NOT NULL,
    -- recorded_at: the time the vehicle says it was there.
    recorded_at timestamptz NOT NULL,
    -- received_at: the time the server actually received the report.
    received_at timestamptz NOT NULL DEFAULT now()
);

-- Speeds up "show the recent history of vehicle X", newest first.
CREATE INDEX vehicle_locations_vehicle_time_idx ON vehicle_locations (vehicle_id, recorded_at DESC);

-- The newest known position per vehicle, so reads never scan the history table.
-- Exactly one row per vehicle; it is overwritten on each newer report.
CREATE TABLE vehicle_state (
    -- vehicle_id: the vehicle; also the primary key, so one row per vehicle.
    vehicle_id  text PRIMARY KEY REFERENCES vehicles (id) ON DELETE CASCADE,
    -- location: the latest point on the map.
    location    geometry(Point, 4326) NOT NULL,
    -- recorded_at: the time of that latest report.
    recorded_at timestamptz NOT NULL
);

-- The geofences each vehicle was inside at its last update. Entry and exit
-- events are the difference between this set and the newly computed one.
CREATE TABLE vehicle_geofence_state (
    -- vehicle_id: the vehicle.
    vehicle_id  text NOT NULL REFERENCES vehicles (id) ON DELETE CASCADE,
    -- geofence_id: a zone the vehicle is currently inside.
    geofence_id text NOT NULL REFERENCES geofences (id) ON DELETE CASCADE,
    -- entered_at: when the vehicle entered that zone.
    entered_at  timestamptz NOT NULL,
    -- A vehicle can be listed in a given zone only once.
    PRIMARY KEY (vehicle_id, geofence_id)
);

-- alert_rules: one row per "tell me when ..." instruction.
CREATE TABLE alert_rules (
    -- id: readable identifier like "alert_5", generated automatically.
    id          text PRIMARY KEY DEFAULT ('alert_' || nextval('alert_rule_id_seq')),
    -- geofence_id: the zone the rule watches.
    geofence_id text NOT NULL REFERENCES geofences (id) ON DELETE CASCADE,
    -- vehicle_id: the vehicle the rule is about, or empty (NULL) for "every
    -- vehicle".
    vehicle_id  text REFERENCES vehicles (id) ON DELETE CASCADE,
    -- event_type: alert on "entry", on "exit", or on "both".
    event_type  text NOT NULL CHECK (event_type IN ('entry', 'exit', 'both')),
    -- status: "inactive" rules are kept but produce no alerts.
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    -- created_at: when the rule was created; set automatically.
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- COALESCE makes "all vehicles" rules (NULL vehicle_id) collide with each other.
-- Without it, the database would treat two NULLs as different values and allow
-- the same rule to be created twice. This index both prevents duplicates and
-- lets CreateAlertRule re-activate an existing rule instead of failing.
CREATE UNIQUE INDEX alert_rules_unique_idx ON alert_rules (geofence_id, COALESCE(vehicle_id, ''), event_type);
-- Speeds up "list rules for vehicle X".
CREATE INDEX alert_rules_vehicle_idx ON alert_rules (vehicle_id);

-- Every entry and exit, whether or not a rule asked for an alert.
-- This is the history shown on the "violations" screen.
CREATE TABLE geofence_events (
    -- id: readable identifier like "viol_9", generated automatically.
    id          text PRIMARY KEY DEFAULT ('viol_' || nextval('violation_id_seq')),
    -- vehicle_id: the vehicle that moved.
    vehicle_id  text NOT NULL REFERENCES vehicles (id) ON DELETE CASCADE,
    -- geofence_id: the zone it entered or left.
    geofence_id text NOT NULL REFERENCES geofences (id) ON DELETE CASCADE,
    -- event_type: "entry" or "exit".
    event_type  text NOT NULL CHECK (event_type IN ('entry', 'exit')),
    -- latitude and longitude: where the vehicle was when the event happened.
    latitude    double precision NOT NULL,
    longitude   double precision NOT NULL,
    -- occurred_at: the time of the report that triggered the event.
    occurred_at timestamptz NOT NULL
);

-- Speed up the three ways the history is browsed: all events newest first,
-- events of one vehicle, and events in one zone.
CREATE INDEX geofence_events_time_idx ON geofence_events (occurred_at DESC, id);
CREATE INDEX geofence_events_vehicle_time_idx ON geofence_events (vehicle_id, occurred_at DESC);
CREATE INDEX geofence_events_geofence_time_idx ON geofence_events (geofence_id, occurred_at DESC);

-- One row per alert sent to clients. Its content is derived by joining the
-- event, vehicle and geofence.
CREATE TABLE alert_notifications (
    -- id: readable identifier like "evt_4", the ID clients see in alerts.
    id         text PRIMARY KEY DEFAULT ('evt_' || nextval('alert_notification_id_seq')),
    -- event_id: the entry/exit event this alert is about. UNIQUE guarantees at
    -- most one alert per event, however many rules matched it.
    event_id   text NOT NULL UNIQUE REFERENCES geofence_events (id) ON DELETE CASCADE,
    -- created_at: when the alert was raised; set automatically.
    created_at timestamptz NOT NULL DEFAULT now()
);
