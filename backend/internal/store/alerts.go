// FILE OVERVIEW
// This file is the filing clerk for alert rules and for the history of zone
// entries and exits ("violations"). An alert rule is an instruction such as
// "tell me when vehicle X enters zone Y" or "tell me when any vehicle leaves
// zone Z". This file can:
//   - create a rule, or re-activate one that already exists (CreateAlertRule),
//   - list rules page by page (ListAlertRules),
//   - pause or resume a rule (SetAlertRuleStatus) and delete it (DeleteAlertRule),
//   - list the recorded entry and exit events (ListViolations).
// Deciding when an event actually happens lives in locations.go; this file
// only manages the rules and reads the resulting history.

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/jackc/pgx/v5"
)

// alertRuleColumns is the list of columns every alert-rule query returns, in
// the order scanAlertRule expects them. The short names r, g and v stand for
// the alert_rules, geofences and vehicles tables (see alertRuleSource).
const alertRuleColumns = `
	r.id, r.geofence_id, g.name, r.vehicle_id, v.vehicle_number, r.event_type, r.status, r.created_at`

// alertRuleSource is the "FROM" part shared by the rule queries. A JOIN links
// each rule to its geofence so the geofence name can be shown; the LEFT JOIN
// to vehicles keeps rules that apply to all vehicles (which have no vehicle).
const alertRuleSource = `
	alert_rules r
	JOIN geofences g ON g.id = r.geofence_id
	LEFT JOIN vehicles v ON v.id = r.vehicle_id`

// CreateAlertRule ensures a rule exists and is active. Configuring a rule that
// already exists returns it, so a request for the entry rule a restricted zone
// starts with succeeds. Referencing an unknown geofence or vehicle is reported
// as a client error.
func (s *Store) CreateAlertRule(ctx context.Context, input model.NewAlertRule) (model.AlertRule, error) {
	// One statement does everything: it inserts the rule only if the geofence
	// (and the vehicle, if one was given) belongs to this user, re-activates
	// the rule if it already exists ("ON CONFLICT ... DO UPDATE", an upsert),
	// and then reads the finished rule back with its geofence and vehicle
	// names. "WITH created AS (...)" names the insert so the SELECT can use
	// its result.
	rows, err := s.pool.Query(ctx, `
		WITH created AS (
			INSERT INTO alert_rules (user_id, geofence_id, vehicle_id, event_type)
			SELECT $1, g.id, v.id, $4
			FROM geofences g
			LEFT JOIN vehicles v ON v.id = $3 AND v.user_id = $1
			WHERE g.id = $2 AND g.user_id = $1 AND ($3::text IS NULL OR v.id IS NOT NULL)
			ON CONFLICT (user_id, geofence_id, COALESCE(vehicle_id, ''), event_type)
			DO UPDATE SET status = 'active'
			RETURNING *
		)
		SELECT `+alertRuleColumns+`
		FROM created r
		JOIN geofences g ON g.id = r.geofence_id
		LEFT JOIN vehicles v ON v.id = r.vehicle_id`,
		input.UserID, input.GeofenceID, input.VehicleID, input.EventType)
	if err != nil {
		return model.AlertRule{}, fmt.Errorf("insert alert rule: %w", err)
	}

	// Exactly one row is expected. Work out which friendly error to return
	// if the geofence or vehicle could not be found.
	rule, err := pgx.CollectExactlyOneRow(rows, scanAlertRule)
	if pgErr, missing := isPgError(err, pgForeignKeyViolation); missing {
		if strings.Contains(pgErr.ConstraintName, "vehicle") {
			return model.AlertRule{}, model.NotFound("vehicle", *input.VehicleID)
		}
		return model.AlertRule{}, model.NotFound("geofence", input.GeofenceID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return model.AlertRule{}, model.NotFound("geofence", input.GeofenceID)
	}
	if err != nil {
		return model.AlertRule{}, fmt.Errorf("insert alert rule: %w", err)
	}
	return rule, nil
}

// ListAlertRules returns rules newest first with the total matching count.
// criteria can narrow the list to one geofence and/or one vehicle.
func (s *Store) ListAlertRules(ctx context.Context, criteria model.AlertRuleFilter, page model.Page) ([]model.AlertRule, int, error) {
	// Build the filters: always the owner, then any optional narrowing.
	var filter conditions
	filter.add("r.user_id = $%d", criteria.UserID)
	if criteria.GeofenceID != "" {
		filter.add("r.geofence_id = $%d", criteria.GeofenceID)
	}
	if criteria.VehicleID != "" {
		filter.add("r.vehicle_id = $%d", criteria.VehicleID)
	}

	// Fetch the requested page.
	pageSQL, args := filter.pageClause(page.Limit, page.Offset)
	rows, err := s.pool.Query(ctx, "SELECT "+alertRuleColumns+" FROM "+alertRuleSource+filter.where()+
		" ORDER BY r.created_at DESC, r.id"+pageSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("query alert rules: %w", err)
	}
	rules, err := pgx.CollectRows(rows, scanAlertRule)
	if err != nil {
		return nil, 0, fmt.Errorf("read alert rules: %w", err)
	}

	// Count every match so the client can show page numbers.
	total, err := s.countFor(ctx, alertRuleSource, &filter, page, len(rules))
	return rules, total, err
}

// SetAlertRuleStatus enables or disables a rule. status is "active" or
// "inactive". A paused rule is kept but produces no alerts.
func (s *Store) SetAlertRuleStatus(ctx context.Context, userID int64, id, status string) (model.AlertRule, error) {
	// Update only if the rule belongs to this user.
	tag, err := s.pool.Exec(ctx, `UPDATE alert_rules SET status = $3 WHERE id = $1 AND user_id = $2`, id, userID, status)
	if err != nil {
		return model.AlertRule{}, fmt.Errorf("update alert rule: %w", err)
	}
	// Nothing updated means no such rule for this user.
	if tag.RowsAffected() == 0 {
		return model.AlertRule{}, model.NotFound("alert", id)
	}

	// Read the rule back with its geofence and vehicle names for the response.
	rows, err := s.pool.Query(ctx, "SELECT "+alertRuleColumns+" FROM "+alertRuleSource+" WHERE r.id = $1 AND r.user_id = $2", id, userID)
	if err != nil {
		return model.AlertRule{}, fmt.Errorf("query alert rule: %w", err)
	}
	rule, err := pgx.CollectExactlyOneRow(rows, scanAlertRule)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.AlertRule{}, model.NotFound("alert", id)
	}
	if err != nil {
		return model.AlertRule{}, fmt.Errorf("read alert rule: %w", err)
	}
	return rule, nil
}

// DeleteAlertRule removes a rule. Deleting a rule that does not exist (or
// belongs to someone else) is reported as "not found".
func (s *Store) DeleteAlertRule(ctx context.Context, userID int64, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM alert_rules WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete alert rule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.NotFound("alert", id)
	}
	return nil
}

// scanAlertRule turns one row (in alertRuleColumns order) into an AlertRule.
func scanAlertRule(row pgx.CollectableRow) (model.AlertRule, error) {
	var rule model.AlertRule
	err := row.Scan(&rule.ID, &rule.GeofenceID, &rule.GeofenceName, &rule.VehicleID,
		&rule.VehicleNumber, &rule.EventType, &rule.Status, &rule.CreatedAt)
	rule.CreatedAt = rule.CreatedAt.UTC()
	return rule, err
}

// ListViolations returns geofence events newest first with the total count of
// events matching the filter. Every entry and exit is listed, whether or not
// an alert rule asked to be told about it. criteria can narrow the list by
// vehicle, by geofence and by a start and end time.
func (s *Store) ListViolations(ctx context.Context, criteria model.ViolationFilter) ([]model.Violation, int, error) {
	// Events are joined to their vehicle and geofence so names can be shown.
	const source = `
		geofence_events e
		JOIN vehicles v ON v.id = e.vehicle_id
		JOIN geofences g ON g.id = e.geofence_id`

	// Build the filters. Both the vehicle and the geofence must belong to
	// this user, then apply any optional narrowing.
	var filter conditions
	filter.add("v.user_id = $%d", criteria.UserID)
	filter.add("g.user_id = $%d", criteria.UserID)
	if criteria.VehicleID != "" {
		filter.add("e.vehicle_id = $%d", criteria.VehicleID)
	}
	if criteria.GeofenceID != "" {
		filter.add("e.geofence_id = $%d", criteria.GeofenceID)
	}
	if criteria.Start != nil {
		filter.add("e.occurred_at >= $%d", *criteria.Start)
	}
	if criteria.End != nil {
		filter.add("e.occurred_at <= $%d", *criteria.End)
	}

	// Fetch the requested page, newest event first.
	pageSQL, args := filter.pageClause(criteria.Page.Limit, criteria.Page.Offset)
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.vehicle_id, v.vehicle_number, e.geofence_id, g.name,
		       e.event_type, e.latitude, e.longitude, e.occurred_at
		FROM `+source+filter.where()+`
		ORDER BY e.occurred_at DESC, e.id DESC`+pageSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("query violations: %w", err)
	}
	violations, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Violation, error) {
		var v model.Violation
		err := row.Scan(&v.ID, &v.VehicleID, &v.VehicleNumber, &v.GeofenceID, &v.GeofenceName,
			&v.EventType, &v.Latitude, &v.Longitude, &v.Timestamp)
		v.Timestamp = v.Timestamp.UTC()
		return v, err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read violations: %w", err)
	}

	// Always count the total here, because the API reports it even when the
	// caller did not ask for a specific page.
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM "+source+filter.where(), filter.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count violations: %w", err)
	}
	return violations, total, nil
}
