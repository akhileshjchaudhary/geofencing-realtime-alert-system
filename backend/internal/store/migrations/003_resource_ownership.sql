-- FILE OVERVIEW
-- Third migration: gives every geofence, vehicle and alert rule an owner.
-- Before this script, all data lived in one shared pool. After it, each row
-- carries a user_id, so one person's zones and vehicles are invisible to
-- everyone else. It also changes the "no duplicate vehicle numbers" rule from
-- global to per-user, so two different users can both register "KA-01-1234".

-- Add an owner column to geofences. ON DELETE CASCADE: deleting an account
-- removes its zones as well.
ALTER TABLE geofences
    ADD COLUMN user_id bigint REFERENCES app_users (id) ON DELETE CASCADE;

-- Add an owner column to vehicles.
ALTER TABLE vehicles
    ADD COLUMN user_id bigint REFERENCES app_users (id) ON DELETE CASCADE;

-- Drop the old global "vehicle number must be unique" rule from 001.
ALTER TABLE vehicles
    DROP CONSTRAINT vehicles_vehicle_number_key;

-- Replace it with "unique per user": the same number may appear once per owner.
CREATE UNIQUE INDEX vehicles_user_number_idx ON vehicles (user_id, vehicle_number);

-- Add an owner column to alert rules.
ALTER TABLE alert_rules
    ADD COLUMN user_id bigint REFERENCES app_users (id) ON DELETE CASCADE;

-- The "no duplicate rules" index from 001 did not consider the owner, so
-- rebuild it with user_id included. COALESCE still turns an empty vehicle_id
-- into '' so that two "all vehicles" rules are recognised as duplicates.
DROP INDEX alert_rules_unique_idx;

CREATE UNIQUE INDEX alert_rules_unique_idx
    ON alert_rules (user_id, geofence_id, COALESCE(vehicle_id, ''), event_type);

-- Nearly every query starts with "only rows owned by this user", so each
-- table gets an index on user_id to make that filter fast.
CREATE INDEX geofences_user_idx ON geofences (user_id);
CREATE INDEX vehicles_user_idx ON vehicles (user_id);
CREATE INDEX alert_rules_user_idx ON alert_rules (user_id);
