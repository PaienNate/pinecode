package balance

import (
	"math/big"
	"regexp"
	"strings"
)

var decimalPattern = regexp.MustCompile(`^-?(?:[0-9]+)(?:\.[0-9]+)?$`)

// Amounts are rounded only after exact rational arithmetic, at 12 decimal
// places. This exceeds the providers' precision without using binary floats.
func amount(value, rate string) (string, error) {
	if len(value) > 256 || len(rate) > 256 || !decimalPattern.MatchString(value) || !decimalPattern.MatchString(rate) {
		return "", failure("invalid_response")
	}
	v, ok := new(big.Rat).SetString(value)
	if !ok {
		return "", failure("invalid_response")
	}
	r, ok := new(big.Rat).SetString(rate)
	if !ok || r.Sign() <= 0 {
		return "", failure("invalid_config")
	}
	text := new(big.Rat).Quo(v, r).FloatString(12)
	text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	if text == "-0" {
		text = "0"
	}
	return text, nil
}
