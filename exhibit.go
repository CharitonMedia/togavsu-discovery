package discovery

import (
	"fmt"
	"strings"
)

// ExhibitSide is how exhibit numbers render for the matter's client position.
type ExhibitSide string

const (
	sideNumerals ExhibitSide = "numerals"
	sideLetters  ExhibitSide = "letters"
)

// sideFromClientPosition maps the matter's client_position to an exhibit side.
// Unknown or blank positions return ok=false so the caller asks and never guesses.
func sideFromClientPosition(cp string) (ExhibitSide, bool) {
	switch strings.ToLower(strings.TrimSpace(cp)) {
	case "petitioner", "plaintiff":
		return sideNumerals, true
	case "respondent", "defendant":
		return sideLetters, true
	default:
		return "", false
	}
}

// renderExhibitNumber renders a 1-based ordinal: numerals as decimal, letters as
// bijective base-26 (A..Z, AA..AZ, BA...).
func renderExhibitNumber(side ExhibitSide, ordinal int) (string, error) {
	if ordinal < one {
		return "", fmt.Errorf("exhibit ordinal must be >= 1")
	}
	if side == sideNumerals {
		return fmt.Sprintf("%d", ordinal), nil
	}
	n := ordinal
	var out []byte
	for n > zero {
		n--
		rem := n % alphabetLen
		out = append([]byte{byte('A' + rem)}, out...)
		n = n / alphabetLen
	}
	return string(out), nil
}
