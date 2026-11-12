// FILE OVERVIEW
// This file checks that the map coordinates sent by users make sense before
// they are saved. A geofence is drawn as a polygon: a closed loop of corner
// points on the map, like a fence drawn around a plot of land. Each corner is
// given as a latitude (north-south, between -90 and 90) and a longitude
// (east-west, between -180 and 180). This file makes sure every corner is a
// real place on Earth, the loop is properly closed, there are enough corners
// to form a shape, and the shape does not wrap around the far side of the
// world where longitude flips from +180 to -180.

// Package geo validates coordinates before they reach the database.
package geo

import (
	"fmt"
	"math"
)

const (
	// minRingPoints is the smallest number of points a closed polygon can have:
	// three unique corners plus the closing point, which repeats the first.
	minRingPoints = 4 // three unique corners plus the closing point

	// maxEdgeLongitudeSpan is the widest edge that unambiguously goes the way
	// its coordinates suggest. A wider one almost always means the shape was
	// meant to cross the antimeridian, but planar geometry would instead draw
	// that edge the long way around the world.
	maxEdgeLongitudeSpan = 180.0
)

// ValidLatitude reports whether latitude is within [-90, 90].
// -90 is the South Pole, 0 the equator and 90 the North Pole.
func ValidLatitude(latitude float64) bool { return latitude >= -90 && latitude <= 90 }

// ValidLongitude reports whether longitude is within [-180, 180].
// 0 runs through Greenwich; -180 and 180 meet on the far side of the globe.
func ValidLongitude(longitude float64) bool { return longitude >= -180 && longitude <= 180 }

// ValidateRing checks a polygon boundary of [latitude, longitude] pairs and
// returns every problem found. Self-intersection is checked by PostGIS when
// the polygon is stored.
// A "ring" is the ordered list of corner points that traces the fence line.
// An empty result means the ring is acceptable. Returning all problems at
// once lets the user fix everything in a single attempt.
func ValidateRing(ring [][]float64) []string {
	// With fewer than four points there cannot even be a closed triangle, so
	// stop early; the later checks would not make sense.
	if len(ring) < minRingPoints {
		return []string{fmt.Sprintf("coordinates must contain at least %d points (3 unique plus the closing point)", minRingPoints)}
	}

	// Check each point one by one, remembering the distinct locations seen.
	var problems []string
	unique := make(map[[2]float64]struct{}, len(ring))
	for i, point := range ring {
		// Every point must be exactly two numbers: latitude then longitude.
		if len(point) != 2 {
			problems = append(problems, fmt.Sprintf("coordinates[%d] must be a [latitude, longitude] pair", i))
			continue
		}
		if !ValidLatitude(point[0]) {
			problems = append(problems, fmt.Sprintf("coordinates[%d]: latitude must be between -90 and 90", i))
		}
		if !ValidLongitude(point[1]) {
			problems = append(problems, fmt.Sprintf("coordinates[%d]: longitude must be between -180 and 180", i))
		}
		unique[[2]float64{point[0], point[1]}] = struct{}{}
	}
	// If any individual point is broken, report that first; the shape-level
	// checks below assume every point is well formed.
	if len(problems) > 0 {
		return problems
	}

	// The fence line must end where it started, otherwise it is not closed.
	first, last := ring[0], ring[len(ring)-1]
	if first[0] != last[0] || first[1] != last[1] {
		problems = append(problems, "first and last coordinates must be identical (closed polygon)")
	}
	// Repeated points do not count; at least three different corners are needed.
	if len(unique) < minRingPoints-1 {
		problems = append(problems, "coordinates must contain at least 3 unique points")
	}
	// Shapes that wrap around the +180/-180 longitude line are not supported.
	if crossesAntimeridian(ring) {
		problems = append(problems, "polygons crossing the antimeridian (180° longitude) are not supported")
	}
	return problems
}

// crossesAntimeridian reports whether any edge of the ring jumps more than
// 180 degrees of longitude between two neighbouring points. Such a jump means
// the shape wraps around the back of the globe, which the flat-map maths used
// by the database would draw incorrectly.
func crossesAntimeridian(ring [][]float64) bool {
	for i := 1; i < len(ring); i++ {
		if math.Abs(ring[i][1]-ring[i-1][1]) > maxEdgeLongitudeSpan {
			return true
		}
	}
	return false
}
