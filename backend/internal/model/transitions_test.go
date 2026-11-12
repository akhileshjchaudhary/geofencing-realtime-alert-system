// FILE OVERVIEW
// These tests prove that fence-crossing detection (transitions.go) reports the
// right events. Each row of the table describes where a vehicle was, where it
// is now, and the list of entry/exit events we expect, written as a short
// story such as "moving between zones exits before entering".

package model

import (
	"reflect"
	"testing"
)

// TestDetectTransitions checks every common movement pattern: staying outside,
// first appearance inside a zone, staying inside, leaving, moving directly
// from one zone to another, and entering a second zone that overlaps the
// first. The expected events must match exactly, including their order.
func TestDetectTransitions(t *testing.T) {
	zoneA := GeofenceRef{ID: "geo_a"}
	zoneB := GeofenceRef{ID: "geo_b"}

	tests := []struct {
		name     string
		previous []GeofenceRef
		current  []GeofenceRef
		want     []Transition
	}{
		{name: "outside and staying outside"},
		{
			name:    "first report inside a zone is an entry",
			current: []GeofenceRef{zoneA},
			want:    []Transition{{Geofence: zoneA, EventType: EventEntry}},
		},
		{
			name:     "staying inside produces nothing",
			previous: []GeofenceRef{zoneA},
			current:  []GeofenceRef{zoneA},
		},
		{
			name:     "leaving a zone is an exit",
			previous: []GeofenceRef{zoneA},
			want:     []Transition{{Geofence: zoneA, EventType: EventExit}},
		},
		{
			name:     "moving between zones exits before entering",
			previous: []GeofenceRef{zoneA},
			current:  []GeofenceRef{zoneB},
			want: []Transition{
				{Geofence: zoneA, EventType: EventExit},
				{Geofence: zoneB, EventType: EventEntry},
			},
		},
		{
			name:     "entering an overlapping zone leaves the first untouched",
			previous: []GeofenceRef{zoneA},
			current:  []GeofenceRef{zoneA, zoneB},
			want:     []Transition{{Geofence: zoneB, EventType: EventEntry}},
		},
	}

	// Run each row as its own named sub-test and compare the full event list.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DetectTransitions(tt.previous, tt.current)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DetectTransitions() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
