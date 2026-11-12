// FILE OVERVIEW
// This file is the filing clerk for geofences, the zones drawn on the map.
// It is the only code that reads and writes the "geofences" drawer of the
// database. It can:
//   - save a new zone and refuse shapes that do not make sense (CreateGeofence),
//   - list a user's zones page by page (ListGeofences),
//   - translate between the two coordinate orders used in the system:
//     the API speaks in [latitude, longitude] pairs, while the map database
//     speaks GeoJSON, a text format that lists [longitude, latitude] instead.
// A zone is stored as a "polygon": a closed outline made of straight edges,
// like a fence drawn with a ruler where the last post joins the first one.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/jackc/pgx/v5"
)

// geoJSONDecimalDigits is how many decimal places the database keeps when it
// writes coordinates back out as text. Nine places is finer than a millimetre,
// and rounding hides the tiny noise that binary number storage adds.
const geoJSONDecimalDigits = 9 // sub-millimetre, and avoids binary float noise

// geoJSONPolygon mirrors the GeoJSON text layout of a polygon, for example:
// {"type":"Polygon","coordinates":[[[lon,lat],[lon,lat],...]]}. The outer list
// holds "rings"; the first ring is the outline and later rings would be holes.
type geoJSONPolygon struct {
	// Type is always "Polygon" for this application.
	Type string `json:"type"`
	// Coordinates is a list of rings, each ring a list of [longitude, latitude].
	Coordinates [][][]float64 `json:"coordinates"`
}

// CreateGeofence stores a polygon, rejecting shapes PostGIS considers invalid
// such as self-intersecting boundaries. A restricted zone also gets an entry
// alert rule for all vehicles, which can be paused or deleted like any other.
func (s *Store) CreateGeofence(ctx context.Context, input model.NewGeofence) (model.Geofence, error) {
	// Convert the [lat, lon] list from the API into GeoJSON text for PostGIS.
	shape, err := ringToGeoJSON(input.Coordinates)
	if err != nil {
		return model.Geofence{}, err
	}

	created := model.Geofence{
		Name:        input.Name,
		Description: input.Description,
		Coordinates: input.Coordinates,
		Category:    input.Category,
	}
	// A transaction makes the zone and its default alert rule one unit: either
	// both are saved or neither is.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// ST_GeomFromGeoJSON turns the text into a real shape; ST_IsValid is
		// PostGIS's check that the outline does not cross itself and has
		// area. If the check fails the INSERT saves nothing and the query
		// returns no row, which is caught below as a validation error.
		if err := tx.QueryRow(ctx, `
			INSERT INTO geofences (user_id, name, description, category, boundary)
			SELECT $1::bigint, $2::text, $3::text, $4::text, shape
			FROM (SELECT ST_GeomFromGeoJSON($5::text) AS shape) AS candidate
			WHERE ST_IsValid(shape)
			RETURNING id, status, created_at`,
			input.UserID, input.Name, input.Description, input.Category, shape,
		).Scan(&created.ID, &created.Status, &created.CreatedAt); err != nil {
			return err
		}
		// Only restricted zones get an automatic "alert when any vehicle
		// enters" rule.
		if input.Category != model.CategoryRestricted {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO alert_rules (user_id, geofence_id, event_type) VALUES ($1, $2, $3)`, input.UserID, created.ID, model.EventEntry)
		return err
	})
	// No row came back: the shape failed ST_IsValid.
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Geofence{}, model.Invalid("coordinates must form a simple polygon: edges cannot cross and the area cannot be zero")
	}
	if err != nil {
		return model.Geofence{}, fmt.Errorf("insert geofence: %w", err)
	}
	created.CreatedAt = created.CreatedAt.UTC()
	return created, nil
}

// ListGeofences returns geofences newest first with the total matching count.
// category is optional: when empty, zones of every category are listed.
func (s *Store) ListGeofences(ctx context.Context, userID int64, category string, page model.Page) ([]model.Geofence, int, error) {
	// Build the filters: always the owner, optionally the category.
	var filter conditions
	filter.add("user_id = $%d", userID)
	if category != "" {
		filter.add("category = $%d", category)
	}

	// ST_AsGeoJSON writes the stored shape back out as GeoJSON text.
	pageSQL, args := filter.pageClause(page.Limit, page.Offset)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT id, name, description, category, status, created_at, ST_AsGeoJSON(boundary, %d)
		FROM geofences%s
		ORDER BY created_at DESC, id%s`, geoJSONDecimalDigits, filter.where(), pageSQL), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("query geofences: %w", err)
	}
	geofences, err := pgx.CollectRows(rows, scanGeofence)
	if err != nil {
		return nil, 0, fmt.Errorf("read geofences: %w", err)
	}

	// Count all matches so the client can show "page 2 of 5".
	total, err := s.countFor(ctx, "geofences", &filter, page, len(geofences))
	return geofences, total, err
}

// scanGeofence turns one database row into a Geofence value, converting the
// GeoJSON text of the shape back into [lat, lon] pairs.
func scanGeofence(row pgx.CollectableRow) (model.Geofence, error) {
	var (
		geofence model.Geofence
		shape    string
	)
	if err := row.Scan(&geofence.ID, &geofence.Name, &geofence.Description, &geofence.Category,
		&geofence.Status, &geofence.CreatedAt, &shape); err != nil {
		return model.Geofence{}, err
	}
	ring, err := ringFromGeoJSON(shape)
	if err != nil {
		return model.Geofence{}, fmt.Errorf("decode boundary of %s: %w", geofence.ID, err)
	}
	geofence.Coordinates = ring
	geofence.CreatedAt = geofence.CreatedAt.UTC()
	return geofence, nil
}

// countFor returns the total rows matching filter. It skips the query when the
// caller fetched the complete list, since the total is then already known.
// from is the table (or join) to count in; fetched is how many rows the
// listing query returned.
func (s *Store) countFor(ctx context.Context, from string, filter *conditions, page model.Page, fetched int) (int, error) {
	// No paging requested means the list already contains every match.
	if page.IsZero() {
		return fetched, nil
	}
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM "+from+filter.where(), filter.args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count %s: %w", from, err)
	}
	return total, nil
}

// ringToGeoJSON converts [lat, lon] pairs to GeoJSON, whose order is [lon, lat].
// The result is the text PostGIS expects, for example
// {"type":"Polygon","coordinates":[[[77.5,12.9],[77.6,12.9],...]]}.
func ringToGeoJSON(ring [][]float64) (string, error) {
	polygon := geoJSONPolygon{Type: "Polygon", Coordinates: [][][]float64{swapAxes(ring)}}
	encoded, err := json.Marshal(polygon)
	if err != nil {
		return "", fmt.Errorf("encode polygon: %w", err)
	}
	return string(encoded), nil
}

// ringFromGeoJSON converts a GeoJSON polygon's outer ring to [lat, lon] pairs.
// Only the first ring (the outline) is used; this application never stores
// holes.
func ringFromGeoJSON(encoded string) ([][]float64, error) {
	var polygon geoJSONPolygon
	if err := json.Unmarshal([]byte(encoded), &polygon); err != nil {
		return nil, err
	}
	if len(polygon.Coordinates) == 0 {
		return nil, errors.New("polygon has no rings")
	}
	return swapAxes(polygon.Coordinates[0]), nil
}

// swapAxes flips every [a, b] pair into [b, a]. It converts [lat, lon] to
// [lon, lat] and back again, since the operation is its own reverse.
func swapAxes(ring [][]float64) [][]float64 {
	swapped := make([][]float64, len(ring))
	for i, point := range ring {
		swapped[i] = []float64{point[1], point[0]}
	}
	return swapped
}
