// FILE OVERVIEW
// This file answers one question: "Given the zones a vehicle was in a moment
// ago, and the zones it is in now, which fences did it just cross?" Comparing
// the two lists tells us about exits (zones in the old list but not the new)
// and entries (zones in the new list but not the old). Zones present in both
// lists mean the vehicle stayed put, so nothing is reported for them.

package model

// Transition is a vehicle crossing a single geofence boundary.
type Transition struct {
	// Geofence is the zone whose boundary was crossed.
	Geofence GeofenceRef
	// EventType is EventEntry or EventExit.
	EventType string
}

// DetectTransitions compares the geofences a vehicle was in with those it is
// in now. Exits are listed before entries, matching the order they happen when
// a vehicle moves directly from one zone to another.
func DetectTransitions(previous, current []GeofenceRef) []Transition {
	var transitions []Transition
	// Any zone from before that is missing now has been exited.
	for _, geofence := range previous {
		if !containsGeofence(current, geofence.ID) {
			transitions = append(transitions, Transition{Geofence: geofence, EventType: EventExit})
		}
	}
	// Any zone present now that was not there before has been entered.
	for _, geofence := range current {
		if !containsGeofence(previous, geofence.ID) {
			transitions = append(transitions, Transition{Geofence: geofence, EventType: EventEntry})
		}
	}
	return transitions
}

// containsGeofence reports whether the list includes a geofence with the given ID.
func containsGeofence(geofences []GeofenceRef, id string) bool {
	for _, geofence := range geofences {
		if geofence.ID == id {
			return true
		}
	}
	return false
}
