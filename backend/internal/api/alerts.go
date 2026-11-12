// FILE OVERVIEW
// An "alert rule" is an instruction like "tell me whenever vehicle X enters
// geofence Y" (or leaves it, or both). A "violation" is the record of one such
// entry or exit actually happening. This file handles:
//   - POST   /alerts/configure:     create an alert rule.
//   - GET    /alerts:               list the user's rules.
//   - PATCH  /alerts/{alert_id}:    switch a rule on (active) or off (inactive).
//   - DELETE /alerts/{alert_id}:    remove a rule.
//   - GET    /violations/history:   browse past entry/exit events with filters.

package api

import (
	"net/http"
	"strings"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
)

// configureAlertRequest is the JSON body for creating an alert rule.
type configureAlertRequest struct {
	GeofenceID string `json:"geofence_id"`
	// VehicleID is a pointer so "absent" and "blank" can both mean all vehicles.
	VehicleID *string `json:"vehicle_id"`
	EventType string  `json:"event_type"` // "entry", "exit" or "both"
}

// configureAlertResponse confirms the new rule.
type configureAlertResponse struct {
	AlertID    string  `json:"alert_id"`
	GeofenceID string  `json:"geofence_id"`
	VehicleID  *string `json:"vehicle_id"` // null means the rule covers every vehicle
	EventType  string  `json:"event_type"`
	Status     string  `json:"status"`
	timing
}

// listAlertsResponse carries the rules; TotalCount appears only on paged requests.
type listAlertsResponse struct {
	Alerts     []model.AlertRule `json:"alerts"`
	TotalCount *int              `json:"total_count,omitempty"`
	timing
}

// updateAlertRequest is the JSON body for switching a rule on or off.
type updateAlertRequest struct {
	Status string `json:"status"` // "active" or "inactive"
}

// alertRuleResponse returns the full rule after an update.
type alertRuleResponse struct {
	model.AlertRule
	timing
}

// deleteAlertResponse confirms a deletion.
type deleteAlertResponse struct {
	AlertID string `json:"alert_id"`
	Deleted bool   `json:"deleted"`
	timing
}

// violationHistoryResponse lists past events. TotalCount is always present
// here because the history route is always paged (default 50 per page).
type violationHistoryResponse struct {
	Violations []model.Violation `json:"violations"`
	TotalCount int               `json:"total_count"`
	timing
}

// configureAlert handles POST /alerts/configure.
func (s *server) configureAlert(r *http.Request) (int, responseBody, error) {
	// Step 1: read the JSON body.
	var req configureAlertRequest
	if err := decodeJSON(r, &req); err != nil {
		return 0, nil, err
	}

	// Step 2: validate. geofence_id is required; vehicle_id is optional;
	// event_type must be one of the three allowed words.
	var problems []string
	input := model.NewAlertRule{
		GeofenceID: required(&problems, "geofence_id", req.GeofenceID),
		EventType:  req.EventType,
	}
	if req.VehicleID != nil {
		if id := strings.TrimSpace(*req.VehicleID); id != "" {
			input.VehicleID = &id // a blank value means "all vehicles"
		}
	}
	if !model.IsAlertEventType(req.EventType) {
		problems = append(problems, "event_type must be one of: entry, exit, both")
	}
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 3: save the rule under the logged-in user and answer 201 Created.
	// The store checks that the geofence (and vehicle, if given) belong to them.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	input.UserID = userID
	rule, err := s.store.CreateAlertRule(r.Context(), input)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, &configureAlertResponse{
		AlertID:    rule.ID,
		GeofenceID: rule.GeofenceID,
		VehicleID:  rule.VehicleID,
		EventType:  rule.EventType,
		Status:     rule.Status,
	}, nil
}

// listAlerts handles GET /alerts with optional ?geofence_id=, ?vehicle_id=,
// ?limit= and ?offset= filters.
func (s *server) listAlerts(r *http.Request) (int, responseBody, error) {
	query := r.URL.Query()
	page, problems := parsePage(query, 0)
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Only the logged-in user's rules are returned.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	rules, total, err := s.store.ListAlertRules(r.Context(), model.AlertRuleFilter{
		UserID:     userID,
		GeofenceID: query.Get("geofence_id"),
		VehicleID:  query.Get("vehicle_id"),
	}, page)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, &listAlertsResponse{Alerts: rules, TotalCount: totalIfPaged(page, total)}, nil
}

// updateAlert handles PATCH /alerts/{alert_id}: the only editable field is the
// status, which pauses or resumes the rule.
func (s *server) updateAlert(r *http.Request) (int, responseBody, error) {
	var req updateAlertRequest
	if err := decodeJSON(r, &req); err != nil {
		return 0, nil, err
	}
	if req.Status != model.StatusActive && req.Status != model.StatusInactive {
		return 0, nil, model.Invalid("status must be one of: active, inactive")
	}

	// The store answers 404 if the rule is unknown or belongs to someone else.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	rule, err := s.store.SetAlertRuleStatus(r.Context(), userID, r.PathValue("alert_id"), req.Status)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, &alertRuleResponse{AlertRule: rule}, nil
}

// deleteAlert handles DELETE /alerts/{alert_id}.
func (s *server) deleteAlert(r *http.Request) (int, responseBody, error) {
	id := r.PathValue("alert_id")
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	if err := s.store.DeleteAlertRule(r.Context(), userID, id); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, &deleteAlertResponse{AlertID: id, Deleted: true}, nil
}

// violationHistory handles GET /violations/history. Optional filters:
// ?vehicle_id=, ?geofence_id=, ?start_date=, ?end_date=, ?limit=, ?offset=.
func (s *server) violationHistory(r *http.Request) (int, responseBody, error) {
	// Step 1: read every query parameter and gather all problems together.
	query := r.URL.Query()
	page, problems := parsePage(query, defaultHistoryLimit)
	start, startProblems := parseDate(query, "start_date")
	end, endProblems := parseDate(query, "end_date")
	problems = append(append(problems, startProblems...), endProblems...)
	if start != nil && end != nil && start.After(*end) {
		problems = append(problems, "start_date must not be after end_date")
	}
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 2: ask the store for the matching events of the logged-in user.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	violations, total, err := s.store.ListViolations(r.Context(), model.ViolationFilter{
		UserID:     userID,
		VehicleID:  query.Get("vehicle_id"),
		GeofenceID: query.Get("geofence_id"),
		Start:      start,
		End:        end,
		Page:       page,
	})
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, &violationHistoryResponse{Violations: violations, TotalCount: total}, nil
}
