// Package vin validates and deterministically generates ISO 3779 vehicle identifiers.
package vin

const alphabet = "0123456789ABCDEFGHJKLMNPRSTUVWXYZ"

var weights = [17]int{8, 7, 6, 5, 4, 3, 2, 10, 0, 9, 8, 7, 6, 5, 4, 3, 2}

// Validate checks VIN shape, legal characters, and the ISO 3779 check digit.
// It runs in O(1) time and O(1) space.
func Validate(value string) bool {
	if len(value) != 17 {
		return false
	}
	var sum int
	for index := 0; index < len(value); index++ {
		transliterated, ok := transliterate(value[index])
		if !ok {
			return false
		}
		sum += transliterated * weights[index]
	}
	checkDigit := byte('0' + sum%11)
	if sum%11 == 10 {
		checkDigit = 'X'
	}
	return value[8] == checkDigit
}

// Generate deterministically maps a seed to a syntactically valid ISO 3779 VIN.
// It uses O(1) time and O(1) space; it is intended for synthetic test data only.
func Generate(seed uint64) string {
	var result [17]byte
	state := seed + 0x9e3779b97f4a7c15
	for index := range result {
		state ^= state >> 12
		state ^= state << 25
		state ^= state >> 27
		result[index] = alphabet[(state*0x2545f4914f6cdd1d)%uint64(len(alphabet))]
	}
	sum := 0
	for index := range result {
		if index == 8 {
			continue
		}
		transliterated, _ := transliterate(result[index])
		sum += transliterated * weights[index]
	}
	if sum%11 == 10 {
		result[8] = 'X'
	} else {
		result[8] = byte('0' + sum%11)
	}
	return string(result[:])
}

func transliterate(character byte) (int, bool) {
	switch {
	case character >= '0' && character <= '9':
		return int(character - '0'), true
	case character >= 'A' && character <= 'Z':
		switch character {
		case 'A', 'J', 'S':
			return 1, true
		case 'B', 'K', 'T':
			return 2, true
		case 'C', 'L', 'U':
			return 3, true
		case 'D', 'M', 'V':
			return 4, true
		case 'E', 'N', 'W':
			return 5, true
		case 'F', 'X':
			return 6, true
		case 'G', 'P', 'Y':
			return 7, true
		case 'H', 'Z':
			return 8, true
		case 'R':
			return 9, true
		default:
			return 0, false
		}
	default:
		return 0, false
	}
}
