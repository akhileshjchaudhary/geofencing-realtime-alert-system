// FILE OVERVIEW
// These tests prove that the coordinate checker (validate.go) accepts good
// polygons and explains clearly what is wrong with bad ones. The test is a
// table: each row is a named example shape plus the word we expect to appear
// in the error message (or nothing, meaning the shape must be accepted).

package geo

import (
	"strings"
	"testing"
)

// TestValidateRing checks that a well-formed square and triangle pass, that
// shapes at the extreme edges of the map still pass, and that each kind of
// mistake (wrapping around the globe, too few points, not closed, duplicate
// points, out-of-range numbers, a malformed point) produces an error that
// names the problem.
func TestValidateRing(t *testing.T) {
	tests := []struct {
		name        string
		ring        [][]float64
		wantProblem string // empty means the ring must be accepted
	}{
		{
			name: "valid square",
			ring: [][]float64{{37.77, -122.42}, {37.78, -122.42}, {37.78, -122.41}, {37.77, -122.41}, {37.77, -122.42}},
		},
		{
			name: "smallest valid triangle",
			ring: [][]float64{{0, 0}, {1, 0}, {1, 1}, {0, 0}},
		},
		{
			name: "extreme but legal values",
			ring: [][]float64{{-90, -180}, {90, -180}, {90, 0}, {-90, -180}},
		},
		{
			name:        "crosses the antimeridian",
			ring:        [][]float64{{0, 179}, {1, 179}, {1, -179}, {0, -179}, {0, 179}},
			wantProblem: "antimeridian",
		},
		{
			name:        "too few points",
			ring:        [][]float64{{0, 0}, {1, 1}, {0, 0}},
			wantProblem: "at least 4 points",
		},
		{
			name:        "not closed",
			ring:        [][]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
			wantProblem: "closed polygon",
		},
		{
			name:        "enough points but only two unique",
			ring:        [][]float64{{0, 0}, {1, 1}, {1, 1}, {0, 0}},
			wantProblem: "3 unique",
		},
		{
			name:        "latitude out of range",
			ring:        [][]float64{{91, 0}, {1, 0}, {1, 1}, {91, 0}},
			wantProblem: "latitude",
		},
		{
			name:        "longitude out of range",
			ring:        [][]float64{{0, 181}, {1, 0}, {1, 1}, {0, 181}},
			wantProblem: "longitude",
		},
		{
			name:        "malformed pair",
			ring:        [][]float64{{0, 0}, {1}, {1, 1}, {0, 0}},
			wantProblem: "pair",
		},
	}

	// Run every row of the table as its own named sub-test.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := ValidateRing(tt.ring)
			// Rows with no expected problem must come back completely clean.
			if tt.wantProblem == "" {
				if len(problems) != 0 {
					t.Fatalf("expected no problems, got %v", problems)
				}
				return
			}
			// Otherwise the combined error text must mention the expected keyword.
			if !strings.Contains(strings.Join(problems, "; "), tt.wantProblem) {
				t.Fatalf("problems %v do not mention %q", problems, tt.wantProblem)
			}
		})
	}
}
