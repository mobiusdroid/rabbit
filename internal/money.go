package internal

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Money represents an exact number of cents, including negative budget balances.
type Money int64

const maxAmount Money = 9_999_999_999

var amountPattern = regexp.MustCompile(`^(\d+(\.\d{1,2})?|\.\d{1,2})$`)

// parseAmount converts the submitted dollar value to cents and returns a field
// error message for invalid input. The maximum applies to individual entries only.
func parseAmount(value string) (Money, string) {
	if value == "" {
		return 0, "This field is required."
	}
	if !amountPattern.MatchString(value) {
		return 0, "Enter an amount of 0 or more with up to two decimals, such as 12.50."
	}
	whole, fraction, _ := strings.Cut(value, ".")
	cents, err := strconv.ParseInt(whole+(fraction + "00")[:2], 10, 64)
	if err != nil || Money(cents) > maxAmount {
		return 0, "Enter an amount no greater than " + formatAmount(maxAmount) + "."
	}
	return Money(cents), ""
}

// formatAmount returns the magnitude of cents in dollars with two decimal places.
// The summary conveys a negative balance with the words "over budget".
func formatAmount(cents Money) string {
	whole, fraction := cents/100, cents%100
	if cents < 0 {
		whole, fraction = -whole, -fraction
	}
	return fmt.Sprintf("%d.%02d", whole, fraction)
}
