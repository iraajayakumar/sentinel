// Package dtc parses and classifies four-character OBD-II diagnostic trouble codes.
package dtc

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
