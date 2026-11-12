// FILE OVERVIEW
// This file is the heart of the tracking system. Every time a vehicle reports
// "I am at this latitude and longitude at this time", the report comes here.
// Step by step it:
//   1. locks the vehicle's record so two reports cannot be processed at once,
//   2. writes the report into the permanent history,
//   3. ignores reports that are older than what we already know (late arrivals),
//   4. works out which zones the vehicle was in before and which it is in now,
//   5. saves the new position as the vehicle's current state,
//   6. records every zone it just entered or left as an event, and
//   7. creates an alert for each event that an active alert rule asked for.
// The alerts it returns are handed to the real-time system, which pushes them
// to the browsers that are watching.

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/jackc/pgx/v5"
)

// ApplyLocation records a position report and, unless it is out of date,
// updates the vehicle's state and records any geofence entries and exits.
//
// Everything happens in one transaction holding a lock on the vehicle row, so
// concurrent reports for the same vehicle cannot both detect the same entry.
// (A transaction is a group of database steps that succeed or fail together.)
func (s *Store) ApplyLocation(ctx context.Context, update model.LocationUpdate) (model.LocationResult, error) {
	var result model.LocationResult
	// Run the real work inside a transaction; any error rolls everything back.
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		result, err = applyLocation(ctx, tx, update)
		return err
	})
	if err != nil {
		return model.LocationResult{}, err
	}
	return result, nil
}

// applyLocation does the actual processing of one report inside the
// transaction tx. See the file overview for the sequence of steps.
func applyLocation(ctx context.Context, tx pgx.Tx, update model.LocationUpdate) (model.LocationResult, error) {
	vehicle := model.AlertVehicle{ID: update.VehicleID}
	// Step 1: find the vehicle and lock its row for the rest of the
	// transaction. "FOR NO KEY UPDATE" is a row lock: other reports for the
	// same vehicle wait their turn, while unrelated work carries on.
	// NO KEY keeps foreign-key inserts referencing this vehicle unblocked.
	err := tx.QueryRow(ctx, `SELECT vehicle_number, driver_name FROM vehicles WHERE id = $1 AND user_id = $2 FOR NO KEY UPDATE`,
		update.VehicleID, update.UserID).Scan(&vehicle.Number, &vehicle.DriverName)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.LocationResult{}, model.NotFound("vehicle", update.VehicleID)
	}
	if err != nil {
		return model.LocationResult{}, fmt.Errorf("lock vehicle: %w", err)
	}

	// Step 2: append the report to the history table no matter what.
	// ST_MakePoint builds a map point from longitude and latitude (in that
	// order), and ST_SetSRID tags it as ordinary GPS coordinates (code 4326).
	if _, err := tx.Exec(ctx, `
		INSERT INTO vehicle_locations (vehicle_id, location, recorded_at)
		VALUES ($1, ST_SetSRID(ST_MakePoint($2::float8, $3::float8), 4326), $4)`,
		update.VehicleID, update.Longitude, update.Latitude, update.Timestamp); err != nil {
		return model.LocationResult{}, fmt.Errorf("insert location history: %w", err)
	}

	// Step 3: if we already hold a newer position, do not move the vehicle
	// backwards in time. Report which zones it is in now and stop here.
	stale, err := isStale(ctx, tx, update)
	if err != nil {
		return model.LocationResult{}, err
	}
	if stale {
		current, err := currentGeofences(ctx, tx, update.VehicleID, update.UserID)
		if err != nil {
			return model.LocationResult{}, err
		}
		return model.LocationResult{Applied: false, Geofences: current}, nil
	}

	// Step 4: the zones it was in at its last report, and the zones that
	// contain the new point.
	previous, err := previousGeofences(ctx, tx, update.VehicleID)
	if err != nil {
		return model.LocationResult{}, err
	}
	current, err := geofencesContaining(ctx, tx, update.UserID, update.Latitude, update.Longitude)
	if err != nil {
		return model.LocationResult{}, err
	}

	// Step 5: this report becomes the vehicle's current position.
	if err := saveVehicleState(ctx, tx, update); err != nil {
		return model.LocationResult{}, err
	}

	// Step 6: compare before and after. Zones in "current" but not
	// "previous" are entries; the reverse are exits. Nothing changed means
	// nothing more to do.
	transitions := model.DetectTransitions(previous, current)
	if len(transitions) == 0 {
		return model.LocationResult{Applied: true, Geofences: current}, nil
	}

	// Remember the new set of zones, then write the events and alerts.
	if err := saveMembership(ctx, tx, update, transitions); err != nil {
		return model.LocationResult{}, err
	}
	// Step 7: record each transition and build alerts for the ones rules want.
	alerts, err := recordTransitions(ctx, tx, update, vehicle, transitions)
	if err != nil {
		return model.LocationResult{}, err
	}
	return model.LocationResult{Applied: true, Geofences: current, Alerts: alerts}, nil
}

// isStale reports whether the vehicle already has a newer position. Equal
// timestamps are processed normally. Reports can arrive out of order, for
// example when a phone lost signal and later sends a backlog.
func isStale(ctx context.Context, tx pgx.Tx, update model.LocationUpdate) (bool, error) {
	var latest time.Time
	err := tx.QueryRow(ctx, `SELECT recorded_at FROM vehicle_state WHERE vehicle_id = $1`, update.VehicleID).Scan(&latest)
	// No state row yet means this is the vehicle's very first report.
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read vehicle state: %w", err)
	}
	return update.Timestamp.Before(latest), nil
}

// previousGeofences lists the zones the vehicle was inside at its last
// applied report, as remembered in the vehicle_geofence_state table.
func previousGeofences(ctx context.Context, tx pgx.Tx, vehicleID string) ([]model.GeofenceRef, error) {
	rows, err := tx.Query(ctx, `
		SELECT g.id, g.name, g.category
		FROM vehicle_geofence_state m
		JOIN geofences g ON g.id = m.geofence_id
		WHERE m.vehicle_id = $1`, vehicleID)
	if err != nil {
		return nil, fmt.Errorf("query previous geofences: %w", err)
	}
	return collectGeofenceRefs(rows)
}

// geofencesContaining uses ST_Covers rather than ST_Contains so that a point
// exactly on a polygon's edge or corner counts as inside. ST_Covers is served
// by the GiST index on boundary.
//
// In plain terms: ask PostGIS which of this user's active zones cover the
// given point. The "GiST index" is a spatial lookup table that lets the
// database skip zones that are nowhere near the point, so this stays fast
// even with many zones.
func geofencesContaining(ctx context.Context, tx pgx.Tx, userID int64, latitude, longitude float64) ([]model.GeofenceRef, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, name, category
		FROM geofences
		WHERE status = 'active' AND user_id = $3
		  AND ST_Covers(boundary, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326))
		ORDER BY name, id`, longitude, latitude, userID)
	if err != nil {
		return nil, fmt.Errorf("query containing geofences: %w", err)
	}
	return collectGeofenceRefs(rows)
}

// saveVehicleState stores the report as the vehicle's current position. The
// "ON CONFLICT ... DO UPDATE" part (an upsert) inserts a row the first time
// and overwrites it on every later report, so there is always exactly one
// current-position row per vehicle.
func saveVehicleState(ctx context.Context, tx pgx.Tx, update model.LocationUpdate) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO vehicle_state (vehicle_id, location, recorded_at)
		VALUES ($1, ST_SetSRID(ST_MakePoint($2::float8, $3::float8), 4326), $4)
		ON CONFLICT (vehicle_id) DO UPDATE
		SET location = EXCLUDED.location, recorded_at = EXCLUDED.recorded_at`,
		update.VehicleID, update.Longitude, update.Latitude, update.Timestamp)
	if err != nil {
		return fmt.Errorf("save vehicle state: %w", err)
	}
	return nil
}

// saveMembership updates the "which zones is this vehicle in" table: zones
// that were exited are removed and zones that were entered are added.
func saveMembership(ctx context.Context, tx pgx.Tx, update model.LocationUpdate, transitions []model.Transition) error {
	// Split the transitions into the two kinds.
	var entered, exited []string
	for _, transition := range transitions {
		if transition.EventType == model.EventEntry {
			entered = append(entered, transition.Geofence.ID)
		} else {
			exited = append(exited, transition.Geofence.ID)
		}
	}

	// Remove the exited zones in one statement ("= ANY" matches a list).
	if len(exited) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM vehicle_geofence_state WHERE vehicle_id = $1 AND geofence_id = ANY($2)`,
			update.VehicleID, exited); err != nil {
			return fmt.Errorf("remove geofence membership: %w", err)
		}
	}
	// Add the entered zones in one statement ("unnest" expands a list into
	// rows).
	if len(entered) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO vehicle_geofence_state (vehicle_id, geofence_id, entered_at)
			SELECT $1, geofence_id, $3 FROM unnest($2::text[]) AS geofence_id`,
			update.VehicleID, entered, update.Timestamp); err != nil {
			return fmt.Errorf("add geofence membership: %w", err)
		}
	}
	return nil
}

// recordTransitions stores every transition as a history event and creates at
// most one alert per event, however many rules match it.
// It returns the alert messages ready to be pushed to connected browsers.
func recordTransitions(ctx context.Context, tx pgx.Tx, update model.LocationUpdate, vehicle model.AlertVehicle, transitions []model.Transition) ([]model.AlertMessage, error) {
	// Find out in advance which (zone, event type) pairs have an active rule.
	wanted, err := alertedEvents(ctx, tx, update.UserID, update.VehicleID, transitions)
	if err != nil {
		return nil, err
	}

	var alerts []model.AlertMessage
	for _, transition := range transitions {
		// Always write the event to history, rule or no rule.
		var violationID string
		err := tx.QueryRow(ctx, `
			INSERT INTO geofence_events (vehicle_id, geofence_id, event_type, latitude, longitude, occurred_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id`,
			update.VehicleID, transition.Geofence.ID, transition.EventType, update.Latitude, update.Longitude, update.Timestamp,
		).Scan(&violationID)
		if err != nil {
			return nil, fmt.Errorf("insert geofence event: %w", err)
		}

		// Skip the alert if no active rule asked for this event.
		if !wanted[alertKey{transition.Geofence.ID, transition.EventType}] {
			continue
		}

		// Record that an alert was raised for this event, then build the
		// message that will be sent to the watching browsers.
		var notificationID string
		if err := tx.QueryRow(ctx, `INSERT INTO alert_notifications (event_id) VALUES ($1) RETURNING id`,
			violationID).Scan(&notificationID); err != nil {
			return nil, fmt.Errorf("insert alert notification: %w", err)
		}
		alerts = append(alerts, model.AlertMessage{
			UserID:    update.UserID,
			EventID:   notificationID,
			EventType: transition.EventType,
			Timestamp: update.Timestamp.UTC(),
			Vehicle:   vehicle,
			Geofence:  transition.Geofence,
			Location:  model.AlertLocation{Latitude: update.Latitude, Longitude: update.Longitude},
		})
	}
	return alerts, nil
}

// alertKey identifies one kind of event in one zone, for example
// {"geo_12", "entry"}. It is used as the lookup key in the wanted map.
type alertKey struct {
	// geofenceID is the zone the event happened in.
	geofenceID string
	// eventType is "entry" or "exit".
	eventType string
}

// alertedEvents returns the geofence and event combinations covered by an
// active rule for this vehicle. Rules with no vehicle apply to every vehicle,
// and a rule for "both" counts for entry and for exit.
func alertedEvents(ctx context.Context, tx pgx.Tx, userID int64, vehicleID string, transitions []model.Transition) (map[alertKey]bool, error) {
	// Collect the zones involved so the query can look them all up at once.
	geofenceIDs := make([]string, len(transitions))
	for i, transition := range transitions {
		geofenceIDs[i] = transition.Geofence.ID
	}

	// Fetch active rules for those zones that are either for all vehicles
	// (vehicle_id IS NULL) or for this specific vehicle.
	rows, err := tx.Query(ctx, `
		SELECT geofence_id, event_type
		FROM alert_rules
		WHERE status = 'active'
		  AND geofence_id = ANY($1)
		  AND user_id = $2
		  AND (vehicle_id IS NULL OR vehicle_id = $3)`, geofenceIDs, userID, vehicleID)
	if err != nil {
		return nil, fmt.Errorf("query alert rules: %w", err)
	}

	// Build a lookup set: a rule for "both" expands into entry and exit.
	wanted := make(map[alertKey]bool)
	var geofenceID, eventType string
	_, err = pgx.ForEachRow(rows, []any{&geofenceID, &eventType}, func() error {
		if eventType == model.EventBoth {
			wanted[alertKey{geofenceID, model.EventEntry}] = true
			wanted[alertKey{geofenceID, model.EventExit}] = true
		} else {
			wanted[alertKey{geofenceID, eventType}] = true
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read alert rules: %w", err)
	}
	return wanted, nil
}
