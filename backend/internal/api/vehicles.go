// FILE OVERVIEW
// This file handles everything about vehicles and where they are:
//   - POST /vehicles:                     register a new vehicle and its driver.
//   - GET  /vehicles:                     list the user's vehicles.
//   - POST /vehicles/location:            a vehicle reports its GPS position.
//     This is the busiest and most important route: the server saves the
//     position, works out which geofences the vehicle is now inside, notices
//     any entries or exits since the last report, and sends alerts for them.
//   - GET  /vehicles/location/{vehicle_id}: where is this vehicle right now?

package api

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/geo"
	"github.com/akhilesh/geofence-tracker/backend/internal/model"
)

// maxClockSkew bounds how far ahead of the server a report may be. Without it a
// single far-future timestamp would make every later report look out of date.
// Five minutes allows for a device clock that is slightly wrong.
const maxClockSkew = 5 * time.Minute

// phonePattern is a loose check for a phone number: an optional +, then digits
// with spaces, brackets or dashes allowed in the middle, 7 to 20 characters.
var phonePattern = regexp.MustCompile(`^\+?[0-9][0-9 ()-]{5,18}[0-9]$`)

// createVehicleRequest is the JSON body for registering a vehicle.
type createVehicleRequest struct {
	VehicleNumber string `json:"vehicle_number"` // the number plate
	DriverName    string `json:"driver_name"`
	VehicleType   string `json:"vehicle_type"` // for example truck, van, car
	Phone         string `json:"phone"`        // the driver's contact number
}

// createVehicleResponse confirms the new vehicle and its generated ID.
type createVehicleResponse struct {
	ID            string `json:"id"`
	VehicleNumber string `json:"vehicle_number"`
	Status        string `json:"status"`
	timing
}

// listVehiclesResponse carries the list; TotalCount appears only on paged requests.
type listVehiclesResponse struct {
	Vehicles   []model.Vehicle `json:"vehicles"`
	TotalCount *int            `json:"total_count,omitempty"`
	timing
}

// updateLocationRequest is the JSON body of a GPS report.
type updateLocationRequest struct {
	VehicleID string   `json:"vehicle_id"`
	Latitude  *float64 `json:"latitude"` // pointers tell a missing value from 0
	Longitude *float64 `json:"longitude"`
	Timestamp string   `json:"timestamp"` // when the reading was taken, ISO 8601
}

// insideGeofence names one geofence the vehicle is currently inside.
type insideGeofence struct {
	GeofenceID   string `json:"geofence_id"`
	GeofenceName string `json:"geofence_name"`
	Status       string `json:"status"` // always "inside"
}

// updateLocationResponse answers a GPS report.
type updateLocationResponse struct {
	VehicleID string `json:"vehicle_id"`
	// LocationUpdated is false when the report was older than the one already
	// stored; it is kept in the history but does not move the vehicle.
	LocationUpdated  bool             `json:"location_updated"`
	CurrentGeofences []insideGeofence `json:"current_geofences"`
	timing
}

// vehicleLocationResponse answers "where is this vehicle now?".
type vehicleLocationResponse struct {
	VehicleID        string              `json:"vehicle_id"`
	VehicleNumber    string              `json:"vehicle_number"`
	CurrentLocation  *model.Position     `json:"current_location"` // nil before any report
	CurrentGeofences []model.GeofenceRef `json:"current_geofences"`
	timing
}

// createVehicle handles POST /vehicles.
func (s *server) createVehicle(r *http.Request) (int, responseBody, error) {
	// Step 1: read the JSON body.
	var req createVehicleRequest
	if err := decodeJSON(r, &req); err != nil {
		return 0, nil, err
	}

	// Step 2: every field is required, and the phone must look like a number.
	var problems []string
	input := model.NewVehicle{
		VehicleNumber: required(&problems, "vehicle_number", req.VehicleNumber),
		DriverName:    required(&problems, "driver_name", req.DriverName),
		VehicleType:   required(&problems, "vehicle_type", req.VehicleType),
		Phone:         required(&problems, "phone", req.Phone),
	}
	if input.Phone != "" && !phonePattern.MatchString(input.Phone) {
		problems = append(problems, "phone must be a valid phone number, for example +1234567890")
	}
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 3: the vehicle belongs to whoever is logged in. Save and answer 201.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	input.UserID = userID
	created, err := s.store.CreateVehicle(r.Context(), input)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, &createVehicleResponse{ID: created.ID, VehicleNumber: created.VehicleNumber, Status: created.Status}, nil
}

// listVehicles handles GET /vehicles with optional ?limit= and ?offset=.
func (s *server) listVehicles(r *http.Request) (int, responseBody, error) {
	page, problems := parsePage(r.URL.Query(), 0)
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Only the logged-in user's vehicles are returned.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	vehicles, total, err := s.store.ListVehicles(r.Context(), userID, page)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, &listVehiclesResponse{Vehicles: vehicles, TotalCount: totalIfPaged(page, total)}, nil
}

// updateLocation handles POST /vehicles/location, the GPS report.
func (s *server) updateLocation(r *http.Request) (int, responseBody, error) {
	// Step 1: read and validate the report (coordinates in range, sane timestamp).
	var req updateLocationRequest
	if err := decodeJSON(r, &req); err != nil {
		return 0, nil, err
	}
	update, problems := req.validate(s.now())
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 2: identify the caller and apply the per-vehicle rate limit, so one
	// device sending hundreds of reports a second cannot overload the server.
	// The answer for a throttled report is 429 Too Many Requests.
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	update.UserID = userID
	if !s.limiter.Allow(fmt.Sprintf("%d:%s", update.UserID, update.VehicleID)) {
		return 0, nil, &model.Error{Kind: model.KindRateLimited, Message: "too many location updates for this vehicle, please slow down"}
	}

	// Step 3: the store saves the position, compares it with the previous one,
	// and returns the geofences the vehicle is inside plus any alerts to send.
	result, err := s.store.ApplyLocation(r.Context(), update)
	if err != nil {
		return 0, nil, err
	}

	// Step 4: published only after the transaction commits, so clients are never told
	// about an event that was rolled back. (A transaction is an all-or-nothing
	// batch of database changes.)
	s.alerts.Publish(result.Alerts)

	// Step 5: shape the answer in the documented format.
	inside := make([]insideGeofence, len(result.Geofences))
	for i, geofence := range result.Geofences {
		inside[i] = insideGeofence{GeofenceID: geofence.ID, GeofenceName: geofence.Name, Status: "inside"}
	}
	return http.StatusOK, &updateLocationResponse{
		VehicleID:        update.VehicleID,
		LocationUpdated:  result.Applied,
		CurrentGeofences: inside,
	}, nil
}

// validate checks a GPS report and converts it into the store's input type.
// Latitude runs from -90 (south pole) to 90 (north pole); longitude from -180
// to 180. The timestamp must be ISO 8601 text and not in the future.
func (req updateLocationRequest) validate(now time.Time) (model.LocationUpdate, []string) {
	var problems []string
	update := model.LocationUpdate{VehicleID: required(&problems, "vehicle_id", req.VehicleID)}

	// A nil pointer means the field was absent from the JSON; 0 is a real value
	// (the equator or the prime meridian).
	if req.Latitude == nil {
		problems = append(problems, "latitude is required")
	} else if !geo.ValidLatitude(*req.Latitude) {
		problems = append(problems, "latitude must be between -90 and 90")
	} else {
		update.Latitude = *req.Latitude
	}

	if req.Longitude == nil {
		problems = append(problems, "longitude is required")
	} else if !geo.ValidLongitude(*req.Longitude) {
		problems = append(problems, "longitude must be between -180 and 180")
	} else {
		update.Longitude = *req.Longitude
	}

	if strings.TrimSpace(req.Timestamp) == "" {
		problems = append(problems, "timestamp is required")
		return update, problems
	}
	timestamp, err := time.Parse(time.RFC3339, req.Timestamp)
	switch {
	case err != nil:
		problems = append(problems, "timestamp must be an ISO 8601 timestamp, for example 2025-01-15T10:35:00Z")
	case timestamp.After(now.Add(maxClockSkew)):
		problems = append(problems, "timestamp cannot be in the future")
	default:
		update.Timestamp = timestamp
	}
	return update, problems
}

// vehicleLocation handles GET /vehicles/location/{vehicle_id}. The vehicle ID
// comes from the web address itself.
func (s *server) vehicleLocation(r *http.Request) (int, responseBody, error) {
	userID, err := authenticatedUserID(r)
	if err != nil {
		return 0, nil, err
	}
	// The store answers 404 Not Found if the vehicle is unknown or belongs to
	// someone else.
	status, err := s.store.VehicleStatus(r.Context(), userID, r.PathValue("vehicle_id"))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, &vehicleLocationResponse{
		VehicleID:        status.VehicleID,
		VehicleNumber:    status.VehicleNumber,
		CurrentLocation:  status.Location,
		CurrentGeofences: status.Geofences,
	}, nil
}
