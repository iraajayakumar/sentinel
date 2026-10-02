// Package dtc parses and classifies four-character OBD-II diagnostic trouble codes.
package dtc

import (
	"encoding/binary"
	"errors"
)

var ErrMalformedPacked = errors.New("malformed packed DTC payload")

// Code is a validated OBD-II code and its coarse SAE classification.
type Code struct {
	Value                string
	System               string
	ManufacturerSpecific bool
}

// Parse validates and classifies one DTC. It scans exactly four bytes (O(1) time,
// O(1) space) and rejects malformed or non-uppercase codes.
func Parse(value string) (Code, bool) {
	if len(value) != 5 || value[0] < 'A' || value[0] > 'Z' {
		return Code{}, false
	}
	system := ""
	switch value[0] {
	case 'P':
		system = "powertrain"
	case 'C':
		system = "chassis"
	case 'B':
		system = "body"
	case 'U':
		system = "network"
	default:
		return Code{}, false
	}
	if value[1] < '0' || value[1] > '3' {
		return Code{}, false
	}
	for index := 2; index < 5; index++ {
		character := value[index]
		if !((character >= '0' && character <= '9') || (character >= 'A' && character <= 'F')) {
			return Code{}, false
		}
	}
	return Code{Value: value, System: system, ManufacturerSpecific: value[1] == '1' || value[1] == '3'}, true
}

// Pack encodes validated SAE DTC codes into network-order 16-bit values in
// O(n) time and O(n) output space, using the standard 2-bit system, 2-bit
// category, and 12-bit suffix layout.
func Pack(codes []string) ([]byte, error) {
	packed := make([]byte, len(codes)*2)
	for index, value := range codes {
		if _, ok := Parse(value); !ok {
			return nil, ErrMalformedPacked
		}
		system := uint16(0)
		switch value[0] {
		case 'C':
			system = 1
		case 'B':
			system = 2
		case 'U':
			system = 3
		}
		category := uint16(value[1] - '0')
		var suffix uint16
		for position := 2; position < len(value); position++ {
			character := value[position]
			digit := uint16(0)
			if character >= '0' && character <= '9' {
				digit = uint16(character - '0')
			} else {
				digit = uint16(character-'A') + 10
			}
			suffix = suffix<<4 | digit
		}
		binary.BigEndian.PutUint16(packed[index*2:], system<<14|category<<12|suffix)
	}
	return packed, nil
}

// Unpack decodes network-order 16-bit DTC values and validates each resulting
// code in O(n) time and O(n) output space.
func Unpack(packed []byte) ([]string, error) {
	if len(packed)%2 != 0 {
		return nil, ErrMalformedPacked
	}
	result := make([]string, len(packed)/2)
	for index := range result {
		value := binary.BigEndian.Uint16(packed[index*2:])
		system := [...]byte{'P', 'C', 'B', 'U'}[value>>14]
		category := byte((value >> 12) & 0x03)
		suffix := value & 0x0fff
		result[index] = string([]byte{system, '0' + category, hexDigit(byte(suffix >> 8)), hexDigit(byte(suffix >> 4)), hexDigit(byte(suffix))})
		if _, ok := Parse(result[index]); !ok {
			return nil, ErrMalformedPacked
		}
	}
	return result, nil
}

func hexDigit(value byte) byte {
	value &= 0x0f
	if value < 10 {
		return '0' + value
	}
	return 'A' + value - 10
}
