// Package settingsview reads settings as libraries, roots, schedules and recycling rules.
package settingsview

// Instant reads a unix-seconds clock; a reader built without one asks for nothing time-dependent.
func Instant(now func() int64) int64 {
	if now == nil {
		return 0
	}
	return now()
}

// SetString leaves an optional field unset for an empty value.
func SetString(into **string, value string) {
	if value != "" {
		*into = &value
	}
}
