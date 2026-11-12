// FILE OVERVIEW
// This file contains the automated tests for the store package. A test is a
// small program that sets up a situation, performs an action, and checks that
// the outcome is what we expect; if not, it reports a failure. These tests
// talk to a REAL PostgreSQL + PostGIS database because the behaviour being
// tested (which points fall inside which shapes, row locking, uniqueness
// rules) lives in the database itself and cannot be faked convincingly.
// The database address is read from the TEST_DATABASE_URL environment
// variable. When it is not set, every test is skipped rather than failed, so
// the rest of the project's tests can still run on a machine without a
// database. The tests only ever add rows and check the rows they created, so
// they can be run again and again against the same database.

package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/auth"
	"github.com/akhilesh/geofence-tracker/backend/internal/model"
)

// These tests exercise real PostGIS behaviour. They run only when
// TEST_DATABASE_URL is set, and only add rows, asserting on the IDs they create.

// integrationUserID is the account all test data is created under. It is
// filled in by openTestStore.
var integrationUserID int64

// openTestStore connects to the test database, applies the migrations, and
// makes sure the shared test account exists. It skips the calling test when
// no database address is configured.
func openTestStore(t *testing.T) *Store {
	t.Helper()
	// No address configured: skip instead of fail.
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	store, err := Open(context.Background(), url)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	// Close the connection automatically when the test finishes.
	t.Cleanup(store.Close)
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Reuse the test account if an earlier run created it, else create it.
	user, found, err := store.UserByEmail(context.Background(), "integration-test@example.invalid")
	if err != nil {
		t.Fatalf("find integration user: %v", err)
	}
	if !found {
		user, err = store.CreateUser(context.Background(), "integration-test@example.invalid", "test-password-hash")
		if err != nil {
			t.Fatalf("create integration user: %v", err)
		}
	}
	integrationUserID = user.ID
	return store
}

// square builds the outline of a square zone whose bottom-left corner is at
// (minLat, minLon) and whose sides are "size" degrees long. The first point
// is repeated at the end because a polygon must close back on itself.
func square(minLat, minLon, size float64) [][]float64 {
	return [][]float64{
		{minLat, minLon},
		{minLat + size, minLon},
		{minLat + size, minLon + size},
		{minLat, minLon + size},
		{minLat, minLon},
	}
}

// newFixture creates a fresh vehicle and a restricted zone with the given
// outline, the standard starting point for most tests. The vehicle number
// includes the current time in nanoseconds so it never clashes with earlier
// runs.
func newFixture(t *testing.T, store *Store, ring [][]float64) (model.Vehicle, model.Geofence) {
	t.Helper()
	ctx := context.Background()
	vehicle, err := store.CreateVehicle(ctx, model.NewVehicle{
		UserID:        integrationUserID,
		VehicleNumber: fmt.Sprintf("TEST-%d", time.Now().UnixNano()),
		DriverName:    "Test Driver",
		VehicleType:   "van",
		Phone:         "+1234567890",
	})
	if err != nil {
		t.Fatalf("create vehicle: %v", err)
	}
	geofence, err := store.CreateGeofence(ctx, model.NewGeofence{UserID: integrationUserID, Name: "Test Zone", Coordinates: ring, Category: "restricted_zone"})
	if err != nil {
		t.Fatalf("create geofence: %v", err)
	}
	return vehicle, geofence
}

// report pretends the vehicle sent a position (lat, lon) at time "at" and
// returns what the store made of it. Any error fails the test immediately.
func report(t *testing.T, store *Store, vehicleID string, lat, lon float64, at time.Time) model.LocationResult {
	t.Helper()
	result, err := store.ApplyLocation(context.Background(), model.LocationUpdate{
		UserID: integrationUserID, VehicleID: vehicleID, Latitude: lat, Longitude: lon, Timestamp: at,
	})
	if err != nil {
		t.Fatalf("apply location: %v", err)
	}
	return result
}

// inside reports whether the result says the vehicle is in the given zone.
func inside(result model.LocationResult, geofenceID string) bool {
	for _, geofence := range result.Geofences {
		if geofence.ID == geofenceID {
			return true
		}
	}
	return false
}

// alertsFor picks out the alerts in a result that concern the given zone,
// ignoring alerts for any other zones the point may also fall in.
func alertsFor(result model.LocationResult, geofenceID string) []model.AlertMessage {
	var alerts []model.AlertMessage
	for _, alert := range result.Alerts {
		if alert.Geofence.ID == geofenceID {
			alerts = append(alerts, alert)
		}
	}
	return alerts
}

// TestEntryAndExitFollowAlertRules
// This test checks that alerts obey the rule that was configured. Story: a
// vehicle has an "alert me on entry" rule for a zone. It starts outside (no
// alert), drives in (one entry alert with the right details), moves around
// inside (no repeat alert), then drives out (no alert, because the rule is
// entry-only). Finally the history must still show both the entry and the
// exit, because history records everything regardless of rules.
func TestEntryAndExitFollowAlertRules(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	vehicle, geofence := newFixture(t, store, square(10, 20, 1))

	// Configure an entry-only rule for this specific vehicle.
	if _, err := store.CreateAlertRule(ctx, model.NewAlertRule{
		UserID: integrationUserID, GeofenceID: geofence.ID, VehicleID: &vehicle.ID, EventType: model.EventEntry,
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}

	start := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)

	// Outside the square: not inside, no alerts.
	outside := report(t, store, vehicle.ID, 9, 19, start)
	if inside(outside, geofence.ID) || len(alertsFor(outside, geofence.ID)) != 0 {
		t.Fatalf("point outside the zone should not match: %+v", outside)
	}

	// Drive into the square: exactly one entry alert carrying vehicle and
	// zone details.
	entered := report(t, store, vehicle.ID, 10.5, 20.5, start.Add(time.Minute))
	alerts := alertsFor(entered, geofence.ID)
	if !inside(entered, geofence.ID) || len(alerts) != 1 || alerts[0].EventType != model.EventEntry {
		t.Fatalf("expected one entry alert, got %+v", entered)
	}
	if alerts[0].Vehicle.Number != vehicle.VehicleNumber || alerts[0].Geofence.Category != "restricted_zone" {
		t.Fatalf("alert missing vehicle or geofence detail: %+v", alerts[0])
	}

	// Still inside: no second alert.
	stayed := report(t, store, vehicle.ID, 10.6, 20.6, start.Add(2*time.Minute))
	if !inside(stayed, geofence.ID) || len(alertsFor(stayed, geofence.ID)) != 0 {
		t.Fatalf("remaining inside must not alert again: %+v", stayed)
	}

	// Drive out: the entry-only rule stays silent.
	exited := report(t, store, vehicle.ID, 9, 19, start.Add(3*time.Minute))
	if inside(exited, geofence.ID) || len(alertsFor(exited, geofence.ID)) != 0 {
		t.Fatalf("an entry-only rule must not alert on exit: %+v", exited)
	}

	// History lists two events, newest first: the exit, then the entry.
	history, total, err := store.ListViolations(ctx, model.ViolationFilter{
		UserID:    integrationUserID,
		VehicleID: vehicle.ID, GeofenceID: geofence.ID, Page: model.Page{Limit: 50},
	})
	if err != nil {
		t.Fatalf("list violations: %v", err)
	}
	if total != 2 || history[0].EventType != model.EventExit || history[1].EventType != model.EventEntry {
		t.Fatalf("history should record entry then exit regardless of rules: total=%d %+v", total, history)
	}
}

// TestRuleForAllVehiclesAndBothEvents
// This test checks that a rule with no specific vehicle applies to any
// vehicle, and that "both" means an alert on entry AND on exit.
func TestRuleForAllVehiclesAndBothEvents(t *testing.T) {
	store := openTestStore(t)
	vehicle, geofence := newFixture(t, store, square(12, 22, 1))
	if _, err := store.CreateAlertRule(context.Background(), model.NewAlertRule{
		UserID: integrationUserID, GeofenceID: geofence.ID, EventType: model.EventBoth,
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	start := time.Now().Add(-time.Hour)

	// Entering produces an entry alert; leaving produces an exit alert.
	if got := alertsFor(report(t, store, vehicle.ID, 12.5, 22.5, start), geofence.ID); len(got) != 1 || got[0].EventType != model.EventEntry {
		t.Fatalf("expected entry alert, got %+v", got)
	}
	if got := alertsFor(report(t, store, vehicle.ID, 0, 0, start.Add(time.Minute)), geofence.ID); len(got) != 1 || got[0].EventType != model.EventExit {
		t.Fatalf("expected exit alert, got %+v", got)
	}
}

// TestPointOnBoundaryCountsAsInside
// This test checks that a vehicle sitting exactly on the corner of a zone is
// treated as inside it (the reason the code uses ST_Covers, not ST_Contains).
func TestPointOnBoundaryCountsAsInside(t *testing.T) {
	store := openTestStore(t)
	vehicle, geofence := newFixture(t, store, square(14, 24, 1))

	if result := report(t, store, vehicle.ID, 15, 24, time.Now().Add(-time.Hour)); !inside(result, geofence.ID) {
		t.Fatalf("polygon corner should count as inside: %+v", result)
	}
}

// TestConcaveNotchIsOutside
// This test checks that containment follows the real outline, not just the
// rectangle around it. The zone is U-shaped; a point in the gap of the U is
// outside even though it is surrounded by the zone on three sides, while a
// point in one arm of the U is inside.
func TestConcaveNotchIsOutside(t *testing.T) {
	store := openTestStore(t)
	// A U shape: the middle of the top edge is cut out, so the point at
	// (16.8, 26.5) is inside the bounding box but outside the polygon.
	ring := [][]float64{{16, 26}, {17, 26}, {17, 26.25}, {16.5, 26.25}, {16.5, 26.75}, {17, 26.75}, {17, 27}, {16, 27}, {16, 26}}
	vehicle, geofence := newFixture(t, store, ring)
	start := time.Now().Add(-time.Hour)

	if result := report(t, store, vehicle.ID, 16.8, 26.5, start); inside(result, geofence.ID) {
		t.Fatalf("point in the notch should be outside: %+v", result)
	}
	if result := report(t, store, vehicle.ID, 16.8, 26.1, start.Add(time.Minute)); !inside(result, geofence.ID) {
		t.Fatalf("point in the arm should be inside: %+v", result)
	}
}

// TestOutOfOrderReportDoesNotChangeState
// This test checks that a late-arriving report with an OLDER time stamp does
// not move the vehicle backwards. Story: the vehicle reports "inside the zone
// at 12:00", then a delayed report says "far away at 11:59". The late report
// must be marked not applied, the reply must still describe the newest
// position, and the vehicle's current status must still be 12:00 inside.
func TestOutOfOrderReportDoesNotChangeState(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	vehicle, geofence := newFixture(t, store, square(18, 28, 1))
	now := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)

	report(t, store, vehicle.ID, 18.5, 28.5, now)

	// The older report is recorded but not applied.
	stale := report(t, store, vehicle.ID, 0, 0, now.Add(-time.Minute))
	if stale.Applied {
		t.Fatal("older report must not be applied")
	}
	if !inside(stale, geofence.ID) {
		t.Fatalf("result should describe the newest position: %+v", stale)
	}

	// The vehicle's current position is unchanged.
	status, err := store.VehicleStatus(ctx, integrationUserID, vehicle.ID)
	if err != nil {
		t.Fatalf("vehicle status: %v", err)
	}
	if status.Location == nil || status.Location.Latitude != 18.5 || !status.Location.Timestamp.Equal(now) {
		t.Fatalf("current location changed by stale report: %+v", status.Location)
	}
}

// TestConcurrentReportsProduceOneEntry
// This test checks the row lock. Twelve identical "inside the zone" reports
// are sent at the same moment from twelve parallel workers. Because the
// vehicle row is locked while each report is processed, only the first one
// can see "it was outside before", so exactly one entry event is recorded.
func TestConcurrentReportsProduceOneEntry(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	vehicle, geofence := newFixture(t, store, square(30, 40, 1))
	at := time.Now().Add(-time.Hour)

	// Fire the twelve reports in parallel and wait for all of them.
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.ApplyLocation(ctx, model.LocationUpdate{
				UserID: integrationUserID, VehicleID: vehicle.ID, Latitude: 30.5, Longitude: 40.5, Timestamp: at,
			}); err != nil {
				t.Errorf("apply location: %v", err)
			}
		}()
	}
	wg.Wait()

	// Exactly one event must exist for this vehicle in this zone.
	_, total, err := store.ListViolations(ctx, model.ViolationFilter{
		UserID:    integrationUserID,
		VehicleID: vehicle.ID, GeofenceID: geofence.ID, Page: model.Page{Limit: 50},
	})
	if err != nil {
		t.Fatalf("list violations: %v", err)
	}
	if total != 1 {
		t.Fatalf("expected exactly one entry event, got %d", total)
	}
}

// TestGeofenceCoordinatesRoundTripInLatLonOrder
// This test checks that a zone saved with [latitude, longitude] points comes
// back exactly the same. The database stores them the other way round
// (longitude first), so this proves the two conversions cancel out and no
// precision is lost.
func TestGeofenceCoordinatesRoundTripInLatLonOrder(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	ring := [][]float64{{37.7749, -122.4194}, {37.7849, -122.4194}, {37.7849, -122.4094}, {37.7749, -122.4094}, {37.7749, -122.4194}}
	created, err := store.CreateGeofence(ctx, model.NewGeofence{UserID: integrationUserID, Name: "Round Trip", Coordinates: ring, Category: "toll_zone"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Find the zone we just created in the listing and compare its outline.
	geofences, _, err := store.ListGeofences(ctx, integrationUserID, "toll_zone", model.Page{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, geofence := range geofences {
		if geofence.ID != created.ID {
			continue
		}
		if fmt.Sprint(geofence.Coordinates) != fmt.Sprint(ring) {
			t.Fatalf("coordinates changed: %v", geofence.Coordinates)
		}
		return
	}
	t.Fatalf("geofence %s not listed", created.ID)
}

// TestClientErrors
// This test checks that bad input is reported as a clear, specific error kind
// (validation, conflict, not found) rather than a vague database failure.
// Each sub-test is one kind of mistake a client could make.
func TestClientErrors(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	vehicle, geofence := newFixture(t, store, square(50, 60, 1))

	// assertKind fails the test unless err is an application error of the
	// wanted kind.
	assertKind := func(t *testing.T, err error, want model.ErrorKind) {
		t.Helper()
		var appErr *model.Error
		if !errors.As(err, &appErr) || appErr.Kind != want {
			t.Fatalf("got error %v, want kind %d", err, want)
		}
	}

	// A bow-tie outline crosses itself, which is not a valid zone.
	t.Run("self-intersecting polygon", func(t *testing.T) {
		bowtie := [][]float64{{0, 0}, {1, 1}, {1, 0}, {0, 1}, {0, 0}}
		_, err := store.CreateGeofence(ctx, model.NewGeofence{UserID: integrationUserID, Name: "Bowtie", Coordinates: bowtie, Category: "toll_zone"})
		assertKind(t, err, model.KindValidation)
	})
	// Registering the same vehicle number twice is a conflict.
	t.Run("duplicate vehicle number", func(t *testing.T) {
		_, err := store.CreateVehicle(ctx, model.NewVehicle{UserID: integrationUserID, VehicleNumber: vehicle.VehicleNumber, DriverName: "A", VehicleType: "car", Phone: "+1234567"})
		assertKind(t, err, model.KindConflict)
	})
	// A position for a vehicle that does not exist is "not found".
	t.Run("location for unknown vehicle", func(t *testing.T) {
		_, err := store.ApplyLocation(ctx, model.LocationUpdate{UserID: integrationUserID, VehicleID: "veh_missing", Timestamp: time.Now()})
		assertKind(t, err, model.KindNotFound)
	})
	// A rule for a zone that does not exist is "not found".
	t.Run("rule for unknown geofence", func(t *testing.T) {
		_, err := store.CreateAlertRule(ctx, model.NewAlertRule{UserID: integrationUserID, GeofenceID: "geo_missing", EventType: model.EventEntry})
		assertKind(t, err, model.KindNotFound)
	})
	// A rule for a vehicle that does not exist is "not found".
	t.Run("rule for unknown vehicle", func(t *testing.T) {
		missing := "veh_missing"
		_, err := store.CreateAlertRule(ctx, model.NewAlertRule{UserID: integrationUserID, GeofenceID: geofence.ID, VehicleID: &missing, EventType: model.EventEntry})
		assertKind(t, err, model.KindNotFound)
	})
}

// TestConfiguringAnExistingRuleReturnsItActive
// This test checks that creating a rule which already exists does not fail
// and does not create a duplicate: it switches the existing rule back on.
// Story: create a rule, pause it, create "the same" rule again, and expect
// the original rule back with status active.
func TestConfiguringAnExistingRuleReturnsItActive(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	_, geofence := newFixture(t, store, square(52, 62, 1))
	input := model.NewAlertRule{UserID: integrationUserID, GeofenceID: geofence.ID, EventType: model.EventExit}

	first, err := store.CreateAlertRule(ctx, input)
	if err != nil {
		t.Fatalf("first rule: %v", err)
	}
	if _, err := store.SetAlertRuleStatus(ctx, integrationUserID, first.ID, model.StatusInactive); err != nil {
		t.Fatalf("pause rule: %v", err)
	}

	second, err := store.CreateAlertRule(ctx, input)
	if err != nil {
		t.Fatalf("second rule: %v", err)
	}
	// Same ID as before, and active again.
	if second.ID != first.ID || second.Status != model.StatusActive {
		t.Fatalf("expected the same rule reactivated, got %+v after %+v", second, first)
	}
}

// TestRestrictedZoneAlertsOnEntryByDefault
// This test checks that a restricted zone comes with a built-in "alert on
// entry, any vehicle" rule without anyone configuring it: entering alerts,
// leaving does not, the rule shows up in the rule list, and asking for that
// same rule explicitly succeeds instead of complaining about a duplicate.
func TestRestrictedZoneAlertsOnEntryByDefault(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	vehicle, geofence := newFixture(t, store, square(54, 64, 1))
	start := time.Now().Add(-time.Hour)

	entered := report(t, store, vehicle.ID, 54.5, 64.5, start)
	if got := alertsFor(entered, geofence.ID); len(got) != 1 || got[0].EventType != model.EventEntry {
		t.Fatalf("expected a default entry alert, got %+v", entered)
	}
	exited := report(t, store, vehicle.ID, 0, 0, start.Add(time.Minute))
	if got := alertsFor(exited, geofence.ID); len(got) != 0 {
		t.Fatalf("the default rule covers entry only, got %+v", got)
	}

	// Exactly one rule exists: all vehicles, entry only.
	rules, _, err := store.ListAlertRules(ctx, model.AlertRuleFilter{UserID: integrationUserID, GeofenceID: geofence.ID}, model.Page{})
	if err != nil {
		t.Fatalf("list rules: %v", err)
	}
	if len(rules) != 1 || rules[0].VehicleID != nil || rules[0].EventType != model.EventEntry {
		t.Fatalf("expected one all-vehicles entry rule, got %+v", rules)
	}

	if _, err := store.CreateAlertRule(ctx, model.NewAlertRule{UserID: integrationUserID, GeofenceID: geofence.ID, EventType: model.EventEntry}); err != nil {
		t.Fatalf("configuring the default rule explicitly should succeed: %v", err)
	}
}

// TestOtherCategoriesHaveNoDefaultRule
// This test checks the flip side: a zone of any other category (here a toll
// zone) starts with no alert rules at all.
func TestOtherCategoriesHaveNoDefaultRule(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	geofence, err := store.CreateGeofence(ctx, model.NewGeofence{UserID: integrationUserID, Name: "Toll", Coordinates: square(56, 66, 1), Category: "toll_zone"})
	if err != nil {
		t.Fatalf("create geofence: %v", err)
	}
	rules, _, err := store.ListAlertRules(ctx, model.AlertRuleFilter{UserID: integrationUserID, GeofenceID: geofence.ID}, model.Page{})
	if err != nil {
		t.Fatalf("list rules: %v", err)
	}
	if len(rules) != 0 {
		t.Fatalf("expected no rules, got %+v", rules)
	}
}

// TestAccountDataIsIsolated
// This test checks privacy between accounts. Story: the test account owns a
// vehicle, a zone and some rules. A brand-new "other" account is created and
// tries every operation on that data: listing, reading status, sending a
// position, creating, pausing and deleting rules, and viewing history. Each
// attempt must either see nothing or be told "not found", exactly as if the
// data did not exist.
func TestAccountDataIsIsolated(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	vehicle, geofence := newFixture(t, store, square(60, 70, 1))
	if result := report(t, store, vehicle.ID, 60.5, 70.5, time.Now().Add(-time.Hour)); len(result.Alerts) == 0 {
		t.Fatal("expected an alert for the restricted zone")
	}

	if _, err := store.CreateAlertRule(ctx, model.NewAlertRule{
		UserID: integrationUserID, GeofenceID: geofence.ID, EventType: model.EventExit,
	}); err != nil {
		t.Fatalf("create alert rule: %v", err)
	}

	// The other account sees empty lists ...
	other, err := store.CreateUser(ctx, fmt.Sprintf("other-%d@example.invalid", time.Now().UnixNano()), "test-password-hash")
	if err != nil {
		t.Fatalf("create other user: %v", err)
	}
	if vehicles, total, err := store.ListVehicles(ctx, other.ID, model.Page{}); err != nil || len(vehicles) != 0 || total != 0 {
		t.Fatalf("other user vehicles = %d, total %d, error %v", len(vehicles), total, err)
	}
	if geofences, total, err := store.ListGeofences(ctx, other.ID, "", model.Page{}); err != nil || len(geofences) != 0 || total != 0 {
		t.Fatalf("other user geofences = %d, total %d, error %v", len(geofences), total, err)
	}
	// ... and "not found" when it names the data directly.
	if _, err := store.VehicleStatus(ctx, other.ID, vehicle.ID); !errors.As(err, new(*model.Error)) {
		t.Fatalf("other user vehicle status error = %v, want not found", err)
	}
	if _, err := store.ApplyLocation(ctx, model.LocationUpdate{
		UserID: other.ID, VehicleID: vehicle.ID, Latitude: 60.5, Longitude: 70.5, Timestamp: time.Now(),
	}); !errors.As(err, new(*model.Error)) {
		t.Fatalf("other user location error = %v, want not found", err)
	}
	if rules, total, err := store.ListAlertRules(ctx, model.AlertRuleFilter{UserID: other.ID}, model.Page{}); err != nil || len(rules) != 0 || total != 0 {
		t.Fatalf("other user alert rules = %d, total %d, error %v", len(rules), total, err)
	}
	if _, err := store.CreateAlertRule(ctx, model.NewAlertRule{
		UserID: other.ID, GeofenceID: geofence.ID, EventType: model.EventEntry,
	}); !errors.As(err, new(*model.Error)) {
		t.Fatalf("other user alert creation error = %v, want not found", err)
	}
	// The owner can still see its own rules (the default one plus the exit
	// rule created above), but the other account cannot change them.
	ownRules, _, err := store.ListAlertRules(ctx, model.AlertRuleFilter{UserID: integrationUserID, GeofenceID: geofence.ID}, model.Page{})
	if err != nil || len(ownRules) < 2 {
		t.Fatalf("list own alert rules: %d, %v", len(ownRules), err)
	}
	if _, err := store.SetAlertRuleStatus(ctx, other.ID, ownRules[0].ID, model.StatusInactive); !errors.As(err, new(*model.Error)) {
		t.Fatalf("other user alert update error = %v, want not found", err)
	}
	if err := store.DeleteAlertRule(ctx, other.ID, ownRules[0].ID); !errors.As(err, new(*model.Error)) {
		t.Fatalf("other user alert deletion error = %v, want not found", err)
	}
	if violations, total, err := store.ListViolations(ctx, model.ViolationFilter{UserID: other.ID}); err != nil || len(violations) != 0 || total != 0 {
		t.Fatalf("other user violations = %d, total %d, error %v", len(violations), total, err)
	}
}

// TestRefreshSessionRotationAndReuseRevokesFamily
// This test checks the "stay logged in" safety rules. Story: a user logs in
// and gets token 1. Swapping token 1 for token 2 works and identifies the
// user. Presenting token 1 AGAIN (as a thief who copied it would) must be
// refused, and because that reuse is suspicious, even the legitimate token 2
// must now be refused too: the whole family has been cancelled.
func TestRefreshSessionRotationAndReuseRevokesFamily(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user, err := store.CreateUser(ctx, fmt.Sprintf("refresh-%d@example.invalid", time.Now().UnixNano()), "test-password-hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	now := time.Now().UTC()
	// Generate three tokens and their fingerprints.
	firstToken, firstHash, err := auth.NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	_, secondHash, err := auth.NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	_, thirdHash, err := auth.NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	// Log in: the first token starts a family that lives for 90 days.
	familyExpiry := now.Add(90 * 24 * time.Hour)
	if err := store.CreateRefreshSession(ctx, user.ID, firstHash[:], firstHash[:], now.Add(30*24*time.Hour), familyExpiry); err != nil {
		t.Fatalf("create refresh session: %v", err)
	}

	// Normal rotation: token 1 becomes token 2 and names the user.
	got, err := store.RotateRefreshSession(ctx, firstHash[:], secondHash[:], now, now.Add(30*24*time.Hour))
	if err != nil || got.ID != user.ID || got.Email != user.Email {
		t.Fatalf("rotate refresh session: user=%+v error=%v", got, err)
	}
	// Reusing token 1 must be refused ...
	if _, err := store.RotateRefreshSession(ctx, firstHash[:], thirdHash[:], now, now.Add(30*24*time.Hour)); err == nil {
		t.Fatal("reused refresh token was accepted")
	}
	// ... and must have cancelled token 2 as well.
	if _, err := store.RotateRefreshSession(ctx, secondHash[:], thirdHash[:], now, now.Add(30*24*time.Hour)); err == nil {
		t.Fatal("family was not revoked after refresh-token reuse")
	}
	// Sanity check that the generated token text is well formed.
	if _, ok := auth.HashRefreshToken(firstToken); !ok {
		t.Fatal("generated refresh token was malformed")
	}
}
