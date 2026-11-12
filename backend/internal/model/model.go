// FILE OVERVIEW
// This file is the "dictionary" of the application. It defines the shapes of
// the things the system talks about: geofences (fenced areas on a map),
// vehicles, drivers, user accounts, location reports, alert rules and the
// alert messages that get pushed to the screen. Every other part of the
// program (the web layer, the database layer, the live-alert layer) uses
// these same definitions so they all agree on what a "vehicle" looks like.
// The small json:"..." labels next to fields say what each field is called
// when it is sent to or from the browser as JSON text.

// Package model holds the domain types shared by the API, store and realtime
// layers. JSON tags match the wire format required by the API contract.
package model

import (
	"slices"
	"time"
)

const (
	// StatusActive marks a record that is in use.
	StatusActive = "active"
	// StatusInactive marks a record that has been switched off or soft-deleted.
	StatusInactive = "inactive"

	// EventEntry is the event raised when a vehicle moves into a geofence.
	EventEntry = "entry"
	// EventExit is the event raised when a vehicle moves out of a geofence.
	EventExit = "exit"
	// EventBoth, used in alert rules, means "notify me on both entry and exit".
	EventBoth = "both"

	// CategoryRestricted is the geofence category that automatically gets an
	// entry alert rule, because entering such a zone is always of interest.
	CategoryRestricted = "restricted_zone"
)

// geofenceCategories lists every category a geofence may be given.
var geofenceCategories = []string{"delivery_zone", CategoryRestricted, "toll_zone", "customer_area"}

// IsGeofenceCategory reports whether category is one the API accepts.
func IsGeofenceCategory(category string) bool {
	return slices.Contains(geofenceCategories, category)
}

// IsAlertEventType reports whether eventType can be used in an alert rule.
// Only "entry", "exit" and "both" are allowed.
func IsAlertEventType(eventType string) bool {
	return eventType == EventEntry || eventType == EventExit || eventType == EventBoth
}

// Page selects a window of a list. A zero Limit means no limit.
// It is used for pagination: showing a long list a page at a time.
type Page struct {
	// Limit is the maximum number of items to return on this page.
	Limit int
	// Offset is how many items to skip before the page starts.
	Offset int
}

// IsZero reports whether the caller asked for the complete list.
func (p Page) IsZero() bool { return p.Limit == 0 && p.Offset == 0 }

// NewGeofence is the input for creating a geofence. Coordinates are
// [latitude, longitude] pairs forming a closed ring.
type NewGeofence struct {
	// UserID is the account that will own the geofence.
	UserID int64
	// Name is the label shown on the map and in alerts.
	Name string
	// Description is optional free text about the area.
	Description string
	// Coordinates are the corner points of the fence, ending where they began.
	Coordinates [][]float64
	// Category is one of the values accepted by IsGeofenceCategory.
	Category string
}

// Geofence is a fenced area on the map as it is stored and returned to clients.
type Geofence struct {
	// ID is the unique identifier, for example "geo_01HX...".
	ID string `json:"id"`
	// Name is the human-readable label.
	Name string `json:"name"`
	// Description is optional free text.
	Description string `json:"description"`
	// Coordinates are the [latitude, longitude] corner points of the fence.
	Coordinates [][]float64 `json:"coordinates"`
	// Category is the kind of zone (delivery, restricted, toll, customer).
	Category string `json:"category"`
	// Status is active or inactive; it is kept internal and not sent as JSON.
	Status string `json:"-"`
	// CreatedAt is when the geofence was created.
	CreatedAt time.Time `json:"created_at"`
}

// GeofenceRef identifies a geofence inside other payloads.
// It is the short "name tag" version used inside alerts and status reports.
type GeofenceRef struct {
	ID       string `json:"geofence_id"`
	Name     string `json:"geofence_name"`
	Category string `json:"category"`
}

// NewVehicle is the input for registering a vehicle and its driver.
type NewVehicle struct {
	// UserID is the account that will own the vehicle.
	UserID int64
	// VehicleNumber is the number plate or fleet number; unique per account.
	VehicleNumber string
	// DriverName is the person driving the vehicle.
	DriverName string
	// VehicleType describes the vehicle, for example "truck" or "van".
	VehicleType string
	// Phone is the driver's contact number.
	Phone string
}

// Vehicle is a registered vehicle as stored and returned to clients.
type Vehicle struct {
	ID            string    `json:"id"`
	VehicleNumber string    `json:"vehicle_number"`
	DriverName    string    `json:"driver_name"`
	VehicleType   string    `json:"vehicle_type"`
	Phone         string    `json:"phone"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

// User is an application account. PasswordHash is only used internally and is
// never included in an API response.
type User struct {
	// ID is the account's numeric identifier.
	ID int64
	// Email is the login name.
	Email string
	// PasswordHash is the scrambled password; the real password is never kept.
	PasswordHash string
}

// LocationUpdate is a validated position report from a vehicle.
// It is what the server works with after checking an incoming GPS report.
type LocationUpdate struct {
	// UserID is the account the vehicle belongs to.
	UserID int64
	// VehicleID identifies which vehicle reported.
	VehicleID string
	// Latitude and Longitude are the reported GPS position.
	Latitude  float64
	Longitude float64
	// Timestamp is when the position was recorded by the vehicle.
	Timestamp time.Time
}

// LocationResult is the outcome of processing a LocationUpdate.
type LocationResult struct {
	// Applied is false when the report was older than the vehicle's latest
	// position: it is kept in history but does not change current state.
	Applied bool
	// Geofences lists the geofences containing the vehicle's current position.
	Geofences []GeofenceRef
	// Alerts holds the notifications to send once the update has committed.
	Alerts []AlertMessage
}

// Position is a point in time and space.
type Position struct {
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
	Timestamp time.Time `json:"timestamp"`
}

// VehicleStatus is a vehicle's current position and containing geofences.
// Location is nil until the vehicle reports for the first time.
type VehicleStatus struct {
	VehicleID     string
	VehicleNumber string
	// Location is the latest known position, or nil if none has been reported.
	Location *Position
	// Geofences lists the zones the vehicle is currently inside.
	Geofences []GeofenceRef
}

// NewAlertRule is the input for creating an alert rule.
type NewAlertRule struct {
	// UserID is the account that owns the rule.
	UserID int64
	// GeofenceID is the zone being watched.
	GeofenceID string
	// VehicleID limits the rule to one vehicle; nil means every vehicle.
	VehicleID *string
	// EventType is "entry", "exit" or "both".
	EventType string
}

// AlertRule decides which geofence events produce notifications. A nil
// VehicleID means the rule applies to every vehicle.
// Example: "tell me when any vehicle enters the Restricted Depot zone".
type AlertRule struct {
	ID            string    `json:"alert_id"`
	GeofenceID    string    `json:"geofence_id"`
	GeofenceName  string    `json:"geofence_name"`
	VehicleID     *string   `json:"vehicle_id"`
	VehicleNumber *string   `json:"vehicle_number"`
	EventType     string    `json:"event_type"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

// AlertRuleFilter narrows a listing of alert rules. Empty fields mean
// "do not filter on this".
type AlertRuleFilter struct {
	UserID     int64
	GeofenceID string
	VehicleID  string
}

// Violation is a recorded geofence entry or exit.
// Each one is a line in the history log: which vehicle, which zone, entry or
// exit, where it happened and when.
type Violation struct {
	ID            string    `json:"id"`
	VehicleID     string    `json:"vehicle_id"`
	VehicleNumber string    `json:"vehicle_number"`
	GeofenceID    string    `json:"geofence_id"`
	GeofenceName  string    `json:"geofence_name"`
	EventType     string    `json:"event_type"`
	Latitude      float64   `json:"latitude"`
	Longitude     float64   `json:"longitude"`
	Timestamp     time.Time `json:"timestamp"`
}

// ViolationFilter narrows a listing of violations by vehicle, zone and time
// window, and selects which page of results to return.
type ViolationFilter struct {
	UserID     int64
	VehicleID  string
	GeofenceID string
	// Start and End bound the time window; nil means unbounded on that side.
	Start *time.Time
	End   *time.Time
	Page  Page
}

// AlertVehicle is the vehicle summary embedded in a live alert.
type AlertVehicle struct {
	ID         string `json:"vehicle_id"`
	Number     string `json:"vehicle_number"`
	DriverName string `json:"driver_name"`
}

// AlertLocation is the GPS point embedded in a live alert.
type AlertLocation struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// AlertMessage is the payload pushed to realtime clients.
// This is exactly what appears on screen when a vehicle crosses a fence.
type AlertMessage struct {
	// UserID says whose browsers should receive the alert; it is not sent.
	UserID int64 `json:"-"`
	// EventID uniquely identifies this alert.
	EventID string `json:"event_id"`
	// EventType is "entry" or "exit".
	EventType string `json:"event_type"`
	// Timestamp is when the crossing happened.
	Timestamp time.Time `json:"timestamp"`
	// Vehicle, Geofence and Location describe who, where and at what point.
	Vehicle  AlertVehicle  `json:"vehicle"`
	Geofence GeofenceRef   `json:"geofence"`
	Location AlertLocation `json:"location"`
}
