// FILE OVERVIEW
// This file is the filing clerk for vehicles. It is the only code that reads and
// writes the "vehicles" drawer of the database, and it also answers the
// question "where is this vehicle right now and which zones is it in?".
// It can:
//   - register a new vehicle (CreateVehicle),
//   - list a user's vehicles page by page (ListVehicles),
//   - report a vehicle's latest position and the geofences around it
//     (VehicleStatus).
// A "geofence" is a zone drawn on the map; "containment" means the vehicle's
// point lies inside that zone's shape.

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/jackc/pgx/v5"
)

// CreateVehicle registers a vehicle. Vehicle numbers must be unique.
// The record is saved under the user who created it, so two different users
// may both register a vehicle called "KA-01-1234" without clashing.
func (s *Store) CreateVehicle(ctx context.Context, input model.NewVehicle) (model.Vehicle, error) {
	// Start from what the caller supplied; the database will fill in the rest.
	created := model.Vehicle{
		VehicleNumber: input.VehicleNumber,
		DriverName:    input.DriverName,
		VehicleType:   input.VehicleType,
		Phone:         input.Phone,
	}
	// Insert the row and read back the generated ID, status and creation time.
	err := s.pool.QueryRow(ctx, `
		INSERT INTO vehicles (user_id, vehicle_number, driver_name, vehicle_type, phone)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, status, created_at`,
		input.UserID, input.VehicleNumber, input.DriverName, input.VehicleType, input.Phone,
	).Scan(&created.ID, &created.Status, &created.CreatedAt)
	// A "unique violation" means this user already has a vehicle with that number.
	if _, duplicate := isPgError(err, pgUniqueViolation); duplicate {
		return model.Vehicle{}, model.Conflict(fmt.Sprintf("vehicle number %q is already registered", input.VehicleNumber))
	}
	if err != nil {
		return model.Vehicle{}, fmt.Errorf("insert vehicle: %w", err)
	}
	// Report times in UTC so every client sees the same clock.
	created.CreatedAt = created.CreatedAt.UTC()
	return created, nil
}

// ListVehicles returns vehicles newest first with the total count.
// page says how many rows to return and how many to skip (see pageClause in
// store.go); a zero page means "return everything".
func (s *Store) ListVehicles(ctx context.Context, userID int64, page model.Page) ([]model.Vehicle, int, error) {
	// Only this user's vehicles are visible.
	var filter conditions
	filter.add("user_id = $%d", userID)
	pageSQL, args := filter.pageClause(page.Limit, page.Offset)
	rows, err := s.pool.Query(ctx, `
		SELECT id, vehicle_number, driver_name, vehicle_type, phone, status, created_at
		FROM vehicles
		`+filter.where()+`
		ORDER BY created_at DESC, id`+pageSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("query vehicles: %w", err)
	}
	// Turn each database row into a Vehicle value.
	vehicles, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Vehicle, error) {
		var v model.Vehicle
		err := row.Scan(&v.ID, &v.VehicleNumber, &v.DriverName, &v.VehicleType, &v.Phone, &v.Status, &v.CreatedAt)
		v.CreatedAt = v.CreatedAt.UTC()
		return v, err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read vehicles: %w", err)
	}

	// Count how many vehicles match in total so the client can show page numbers.
	total, err := s.countFor(ctx, "vehicles", &filter, page, len(vehicles))
	return vehicles, total, err
}

// VehicleStatus returns a vehicle's newest position and the geofences that
// contain it now. A vehicle that has never sent a position comes back with no
// location and an empty geofence list rather than an error.
func (s *Store) VehicleStatus(ctx context.Context, userID int64, vehicleID string) (model.VehicleStatus, error) {
	status := model.VehicleStatus{VehicleID: vehicleID, Geofences: []model.GeofenceRef{}}

	// These are pointers so they can be "nullable": empty when the vehicle has
	// no recorded position yet.
	var (
		latitude, longitude *float64
		recordedAt          *time.Time
	)
	// Join the vehicle with its latest known position (vehicle_state). The
	// LEFT JOIN keeps the vehicle even if no position row exists. ST_Y and
	// ST_X are PostGIS functions that pull latitude and longitude out of a
	// stored point.
	err := s.pool.QueryRow(ctx, `
		SELECT v.vehicle_number, ST_Y(s.location), ST_X(s.location), s.recorded_at
		FROM vehicles v
		LEFT JOIN vehicle_state s ON s.vehicle_id = v.id
		WHERE v.id = $1 AND v.user_id = $2`, vehicleID, userID,
	).Scan(&status.VehicleNumber, &latitude, &longitude, &recordedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.VehicleStatus{}, model.NotFound("vehicle", vehicleID)
	}
	if err != nil {
		return model.VehicleStatus{}, fmt.Errorf("query vehicle status: %w", err)
	}
	if recordedAt == nil {
		return status, nil // the vehicle has never reported
	}

	// Fill in the position, then ask which zones currently contain it.
	status.Location = &model.Position{Latitude: *latitude, Longitude: *longitude, Timestamp: recordedAt.UTC()}
	status.Geofences, err = currentGeofences(ctx, s.pool, vehicleID, userID)
	if err != nil {
		return model.VehicleStatus{}, err
	}
	return status, nil
}

// querier is satisfied by both a connection pool and a transaction.
// It lets currentGeofences be called either on its own (from VehicleStatus)
// or as part of a larger transaction (from the location update code).
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// currentGeofences evaluates containment live so that a geofence created after
// the vehicle's last report is still reflected. ST_Covers is the PostGIS test
// "does this shape cover this point?", and it counts a point sitting exactly
// on the border as inside.
func currentGeofences(ctx context.Context, q querier, vehicleID string, userID int64) ([]model.GeofenceRef, error) {
	rows, err := q.Query(ctx, `
		SELECT g.id, g.name, g.category
		FROM vehicle_state s
		JOIN geofences g ON ST_Covers(g.boundary, s.location)
		WHERE s.vehicle_id = $1 AND g.status = 'active' AND g.user_id = $2
		ORDER BY g.name, g.id`, vehicleID, userID)
	if err != nil {
		return nil, fmt.Errorf("query current geofences: %w", err)
	}
	return collectGeofenceRefs(rows)
}

// collectGeofenceRefs turns rows of (id, name, category) into a list of short
// geofence references. Several queries in this package return exactly those
// three columns, so they share this helper.
func collectGeofenceRefs(rows pgx.Rows) ([]model.GeofenceRef, error) {
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.GeofenceRef])
	if err != nil {
		return nil, fmt.Errorf("read geofences: %w", err)
	}
	return refs, nil
}
