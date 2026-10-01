// Package geohash provides allocation-conscious geohash encoding and grid helpers.
package geohash

import (
	"errors"
	"math"
)

const alphabet = "0123456789bcdefghjkmnpqrstuvwxyz"

var ErrPrecision = errors.New("geohash precision must be between 1 and 12")
var ErrCoordinates = errors.New("latitude or longitude outside valid range")

// Bounds is the rectangular area represented by a geohash.
type Bounds struct {
	South float64
	West  float64
	North float64
	East  float64
}

// Encode returns the geohash for a coordinate. It needs O(p) time and O(p) output
// space for precision p; use EncodeTo to reuse caller-owned storage without allocs.
func Encode(latitude, longitude float64, precision int) (string, error) {
	var buffer [12]byte
	length, err := EncodeTo(buffer[:], latitude, longitude, precision)
	if err != nil {
		return "", err
	}
	return string(buffer[:length]), nil
}

// EncodeTo writes a geohash into dst without allocation. It uses O(p) time and O(1)
// auxiliary space; dst must have at least precision bytes.
func EncodeTo(dst []byte, latitude, longitude float64, precision int) (int, error) {
	if precision < 1 || precision > 12 || len(dst) < precision {
		return 0, ErrPrecision
	}
	if math.IsNaN(latitude) || math.IsNaN(longitude) || latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180 {
		return 0, ErrCoordinates
	}
	south, north, west, east := -90.0, 90.0, -180.0, 180.0
	bit, characterIndex := uint(0), 0
	value := 0
	for outputIndex := 0; outputIndex < precision*5; outputIndex++ {
		value <<= 1
		if outputIndex%2 == 0 {
			middle := (west + east) / 2
			if longitude >= middle {
				value |= 1
				west = middle
			} else {
				east = middle
			}
		} else {
			middle := (south + north) / 2
			if latitude >= middle {
				value |= 1
				south = middle
			} else {
				north = middle
			}
		}
		bit++
		if bit == 5 {
			dst[characterIndex] = alphabet[value]
			characterIndex++
			bit, value = 0, 0
		}
	}
	return precision, nil
}

// Decode returns the bounds for hash. It scans p characters in O(p) time and O(1) space.
func Decode(hash string) (Bounds, error) {
	if len(hash) < 1 || len(hash) > 12 {
		return Bounds{}, ErrPrecision
	}
	south, north, west, east := -90.0, 90.0, -180.0, 180.0
	longitudeTurn := true
	for index := 0; index < len(hash); index++ {
		value := indexOf(hash[index])
		if value < 0 {
			return Bounds{}, errors.New("invalid geohash character")
		}
		for mask := 16; mask != 0; mask >>= 1 {
			if longitudeTurn {
				middle := (west + east) / 2
				if value&mask != 0 {
					west = middle
				} else {
					east = middle
				}
			} else {
				middle := (south + north) / 2
				if value&mask != 0 {
					south = middle
				} else {
					north = middle
				}
			}
			longitudeTurn = !longitudeTurn
		}
	}
	return Bounds{South: south, West: west, North: north, East: east}, nil
}

// Neighbors returns adjacent hashes clockwise from north in O(p) time and O(p) output space.
func Neighbors(hash string) ([]string, error) {
	box, err := Decode(hash)
	if err != nil {
		return nil, err
	}
	latitudeStep, longitudeStep := box.North-box.South, box.East-box.West
	centerLat, centerLon := (box.South+box.North)/2, (box.West+box.East)/2
	steps := [8][2]float64{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
	result := make([]string, 8)
	for index, step := range steps {
		latitude := math.Max(-90, math.Min(90, centerLat+step[0]*latitudeStep))
		longitude := math.Mod(centerLon+step[1]*longitudeStep+540, 360) - 180
		result[index], err = Encode(latitude, longitude, len(hash))
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

// CoverBBox returns geohashes for grid centers inside the bbox, in O(c*p) time and
// O(c) output space, where c is the number of covered grid cells. Date-line crossing is unsupported.
func CoverBBox(box Bounds, precision int) ([]string, error) {
	if precision < 1 || precision > 12 {
		return nil, ErrPrecision
	}
	if box.South < -90 || box.North > 90 || box.South > box.North || box.West < -180 || box.East > 180 || box.West > box.East {
		return nil, ErrCoordinates
	}
	centerHash, err := Encode((box.South+box.North)/2, (box.West+box.East)/2, precision)
	if err != nil {
		return nil, err
	}
	cell, err := Decode(centerHash)
	if err != nil {
		return nil, err
	}
	latStep, lonStep := cell.North-cell.South, cell.East-cell.West
	firstLat := math.Floor((box.South+90)/latStep)*latStep - 90 + latStep/2
	firstLon := math.Floor((box.West+180)/lonStep)*lonStep - 180 + lonStep/2
	result := make([]string, 0)
	for latitude := firstLat; latitude <= box.North; latitude += latStep {
		if latitude < box.South {
			continue
		}
		for longitude := firstLon; longitude <= box.East; longitude += lonStep {
			if longitude < box.West {
				continue
			}
			hash, encodeErr := Encode(latitude, longitude, precision)
			if encodeErr != nil {
				return nil, encodeErr
			}
			result = append(result, hash)
			if len(result) > 1_000_000 {
				return nil, errors.New("bbox cover exceeds one million cells")
			}
		}
	}
	return result, nil
}

func indexOf(character byte) int {
	for index := 0; index < len(alphabet); index++ {
		if alphabet[index] == character {
			return index
		}
	}
	return -1
}
