// FILE OVERVIEW
// A "geofence" is an invisible boundary drawn on a map, like chalk around a
// parking lot. This file handles the two web requests about geofences:
//   - POST /geofences: draw a new one (a closed shape made of GPS points).
//   - GET /geofences:  list the ones the logged-in user has drawn.
// Each geofence has a category (delivery zone, restricted zone, toll zone or
// customer area) which the rest of the system uses to decide which alerts
// matter.

package api

import (
	"net/http"
	"strings"

	"github.com/akhilesh/geofence-tracker/backend/internal/geo"
	"github.com/akhilesh/geofence-tracker/backend/internal/model"
)

// invalidCategoryProblem is the message sent when the category is not one of
// the four allowed values.
const invalidCategoryProblem = "category must be one of: delivery_zone, restricted_zone, toll_zone, customer_area"

// createGeofenceRequest is the JSON body for drawing a new geofence.
type createGeofenceRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Coordinates is a list of [longitude, latitude] pairs forming a closed
	// ring: the last point must repeat the first.
	Coordinates [][]float64 `json:"coordinates"`
	Category    string      `json:"category"`
}

// createGeofenceResponse confirms the new geofence and its generated ID.
type createGeofenceResponse struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	timing
}

// listGeofencesResponse carries the list; TotalCount appears only when the
// client asked for a page (limit/offset), matching the documented shape.
type listGeofencesResponse struct {
	Geofences  []model.Geofence `json:"geofences"`
	TotalCount *int             `json:"total_count,omitempty"`
	timing
}

// createGeofence handles POST /geofences.
func (s *server) createGeofence(r *http.Request) (int, responseBody, error) {
	// Step 1: read the JSON body.
	var req createGeofenceRequest
	if err := decodeJSON(r, &req); err != nil {
		return 0, nil, err
	}

	// Step 2: collect every validation problem at once so the client can fix
	// them all in one go: name present, category allowed, shape well formed.
	var problems []string
	name := required(&problems, "name", req.Name)
	if !model.IsGeofenceCategory(req.Category) {
		problems = append(problems, invalidCategoryProblem)
	}
	if len(req.Coordinates) == 0 {
		problems = append(problems, "coordinates is required")
	} else {
		problems = append(problems, geo.ValidateRing(req.Coordinates)...)
	}
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 3: find out who is logged in; the geofence belongs to them.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	// Step 4: save it and answer 201 Created.
	created, err := s.store.CreateGeofence(r.Context(), model.NewGeofence{
		UserID:      userID,
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		Coordinates: req.Coordinates,
		Category:    req.Category,
	})
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, &createGeofenceResponse{ID: created.ID, Name: created.Name, Status: created.Status}, nil
}

// listGeofences handles GET /geofences, with optional ?category=, ?limit= and
// ?offset= filters.
func (s *server) listGeofences(r *http.Request) (int, responseBody, error) {
	// Step 1: read and check the query parameters.
	query := r.URL.Query()
	page, problems := parsePage(query, 0)
	category := query.Get("category")
	if category != "" && !model.IsGeofenceCategory(category) {
		problems = append(problems, invalidCategoryProblem)
	}
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 2: fetch only the logged-in user's geofences.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	geofences, total, err := s.store.ListGeofences(r.Context(), userID, category, page)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, &listGeofencesResponse{Geofences: geofences, TotalCount: totalIfPaged(page, total)}, nil
}
