// Package rfc3339 parses an RFC 3339 date-time the way JSON Schema's "date-time" format admits
// it. Every DP-1 timestamp the SDK compares against a clock is typed that way in the schemas
// (a profile's updated, a signature entry's ts), so they are all read by this one parser: two
// parsers for one format would sooner or later disagree on the same value.
package rfc3339

import (
	"fmt"
	"time"
)

// Parse reads s as an RFC 3339 date-time.
//
// time.Parse(time.RFC3339) alone is narrower than the format in two ways a producer may
// legitimately use, and refusing them would make a schema-valid value look invalid:
//
//   - RFC 3339 §5.6 allows a lowercase "t" separator and "z" zone; Go wants them uppercase.
//   - RFC 3339 allows a leap second, seconds == 60. Go's time has none, so it is read as the
//     first instant of the next minute (23:59:60Z → 00:00:00Z the next day). It is accepted only
//     where a leap second can occur, at 23:59 UTC; anywhere else it is not a time.
//
// Fractional seconds and numeric offsets are accepted by time.Parse as they are. s itself is
// never rewritten; only the copy handed to time.Parse is normalised.
func Parse(s string) (time.Time, error) {
	b := []byte(s)
	// "YYYY-MM-DDTHH:MM:SS" is fixed-width in RFC 3339, so the separator is byte 10 and the
	// seconds are bytes 17–18; anything shorter is left for time.Parse to refuse.
	if len(b) > 10 && b[10] == 't' {
		b[10] = 'T'
	}
	if n := len(b); n > 0 && b[n-1] == 'z' {
		b[n-1] = 'Z'
	}
	leap := len(b) >= 19 && string(b[17:19]) == "60"
	if leap {
		b[17], b[18] = '5', '9'
	}
	t, err := time.Parse(time.RFC3339, string(b))
	if err != nil {
		return time.Time{}, err
	}
	if leap {
		if u := t.UTC(); u.Hour() != 23 || u.Minute() != 59 {
			return time.Time{}, fmt.Errorf("parsing time %q: leap second not at 23:59 UTC", s)
		}
		t = t.Add(time.Second)
	}
	return t, nil
}
