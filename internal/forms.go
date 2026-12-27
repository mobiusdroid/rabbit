package internal

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxNameLength        = 100
	maxDescriptionLength = 500
	maxFormBytes         = 64 << 10
	localMinute          = "2006-01-02T15:04"
	localSecond          = localMinute + ":05"
)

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
	// Go accepts fractional seconds even when the layout omits them.
	if strings.ContainsAny(value, ".,") {
		return "Use whole seconds, such as 12:34:07."
	}
	t, err := time.Parse(localMinute, value)
	if err != nil {
		// Browsers include seconds when the user's picker sets them.
		t, err = time.Parse(localSecond, value)
	}
	if err != nil {
		return "Enter a valid date and time."
	}
	if earliest, latest := dateRange(time.Now()); t.Before(earliest) || t.After(latest) {
		return fmt.Sprintf("Enter a date from %s to %s.", earliest.Format("January 2006"), latest.Format("January 2006"))
	}
	return ""
}
