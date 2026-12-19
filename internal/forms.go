package internal

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"
)

const (
	maxNameLength        = 100
	maxDescriptionLength = 500
	// Matches the DECIMAL(10, 2) column, whose precision SQLite does not enforce.
	maxAmount    = 99999999.99
	maxFormBytes = 64 << 10
)

// strconv.ParseFloat alone would also accept NaN, Inf, hex and exponents.
var amountPattern = regexp.MustCompile(`^(\d+(\.\d{1,2})?|\.\d{1,2})$`)

// FormErrors maps a form field name to the message shown beside that field.
type FormErrors map[string]string

// parsePostForm reads the size-limited form body of r and returns true on
// success. If the body is malformed or too large, it writes an error response
// to w and returns false.
func parsePostForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	err := r.ParseForm()
	if err == nil {
		return true
	}

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "Form submission is too large", http.StatusRequestEntityTooLarge)
	} else {
		http.Error(w, "Invalid form submission", http.StatusBadRequest)
	}
	return false
}

// validateText records an error in errs under field if value is not valid
// UTF-8, is longer than maxLength characters, or is empty while required.
func validateText(errs FormErrors, field, value string, maxLength int, required bool) {
	switch {
	case required && value == "":
		errs[field] = "This field is required."
	case !utf8.ValidString(value):
		errs[field] = "This contains invalid characters."
	case utf8.RuneCountInString(value) > maxLength:
		errs[field] = fmt.Sprintf("Use %d characters or fewer.", maxLength)
	}
}

// validateTimestamp returns an error message if value is not a datetime-local
// date within the months that can be viewed, or "" if it is valid.
func validateTimestamp(value string) string {
	if value == "" {
		return "This field is required."
	}
	t, err := time.Parse("2006-01-02T15:04", value)
	if err != nil {
		// Browsers include seconds when the user's picker sets them.
		t, err = time.Parse("2006-01-02T15:04:05", value)
	}
	if err != nil {
		return "Enter a valid date and time."
	}
	if earliest, latest := dateRange(time.Now()); t.Before(earliest) || t.After(latest) {
		return fmt.Sprintf("Enter a date from %s to %s.", earliest.Format("January 2006"), latest.Format("January 2006"))
	}
	return ""
}

// validateAmount returns an error message if value is not a non-negative amount
// of at most maxAmount with up to two decimals, or "" if it is valid.
func validateAmount(value string) string {
	if value == "" {
		return "This field is required."
	}
	if !amountPattern.MatchString(value) {
		return "Enter an amount of 0 or more with up to two decimals, such as 12.50."
	}
	if amount, err := strconv.ParseFloat(value, 64); err != nil || amount > maxAmount {
		return fmt.Sprintf("Enter an amount no greater than %.2f.", maxAmount)
	}
	return ""
}
