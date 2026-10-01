// Package geo contains small dependency-free spherical and polygon geometry helpers.
package geo

import "math"

const earthRadiusMeters = 6371008.8

// Point represents a WGS-84 latitude/longitude coordinate in degrees.
type Point struct {
	Lat float64
	Lon float64
}

// HaversineMeters computes great-circle distance using the haversine formula.
// It runs in O(1) time and O(1) space.
func HaversineMeters(first, second Point) float64 {
	lat1, lat2 := radians(first.Lat), radians(second.Lat)
	deltaLat := lat2 - lat1
	deltaLon := radians(second.Lon - first.Lon)
	a := math.Sin(deltaLat/2)*math.Sin(deltaLat/2) + math.Cos(lat1)*math.Cos(lat2)*math.Sin(deltaLon/2)*math.Sin(deltaLon/2)
	a = math.Max(0, math.Min(1, a))
	return 2 * earthRadiusMeters * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// PointInPolygon applies ray casting and treats points on polygon edges as inside.
// It scans n edges in O(n) time and uses O(1) auxiliary space.
func PointInPolygon(point Point, polygon []Point) bool {
	if len(polygon) < 3 {
		return false
	}
	inside := false
	previous := polygon[len(polygon)-1]
	for _, current := range polygon {
		if onSegment(point, previous, current) {
			return true
		}
		crosses := (current.Lat > point.Lat) != (previous.Lat > point.Lat)
		if crosses {
			intersectionLon := (previous.Lon-current.Lon)*(point.Lat-current.Lat)/(previous.Lat-current.Lat) + current.Lon
			if point.Lon < intersectionLon {
				inside = !inside
			}
		}
		previous = current
	}
	return inside
}

func onSegment(point, first, second Point) bool {
	cross := (point.Lon-first.Lon)*(second.Lat-first.Lat) - (point.Lat-first.Lat)*(second.Lon-first.Lon)
	if math.Abs(cross) > 1e-12 {
		return false
	}
	return point.Lat >= math.Min(first.Lat, second.Lat) && point.Lat <= math.Max(first.Lat, second.Lat) &&
		point.Lon >= math.Min(first.Lon, second.Lon) && point.Lon <= math.Max(first.Lon, second.Lon)
}

func radians(degrees float64) float64 { return degrees * math.Pi / 180 }
