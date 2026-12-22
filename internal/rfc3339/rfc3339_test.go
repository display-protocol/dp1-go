package rfc3339

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	t.Parallel()
	utc := func(y int, mo time.Month, d, h, mi, s, ns int) time.Time {
		return time.Date(y, mo, d, h, mi, s, ns, time.UTC)
	}
	ok := []struct {
		in   string
		want time.Time
	}{
		{"2026-12-22T12:00:00Z", utc(2026, 12, 22, 12, 0, 0, 0)},
		{"2026-12-22t12:00:00z", utc(2026, 12, 22, 12, 0, 0, 0)},
		{"2026-12-22T12:00:00.25Z", utc(2026, 12, 22, 12, 0, 0, 250000000)},
		{"2026-12-22T19:00:00+07:00", utc(2026, 12, 22, 12, 0, 0, 0)},
		// A leap second is the first instant of the next minute.
		{"2016-12-31T23:59:60Z", utc(2017, 1, 1, 0, 0, 0, 0)},
		{"2016-12-31T23:59:60.5Z", utc(2017, 1, 1, 0, 0, 0, 500000000)},
		{"2017-01-01T06:59:60+07:00", utc(2017, 1, 1, 0, 0, 0, 0)},
		{"2016-12-31t23:59:60z", utc(2017, 1, 1, 0, 0, 0, 0)},
	}
	for _, c := range ok {
		got, err := Parse(c.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if !got.Equal(c.want) {
			t.Errorf("Parse(%q) = %s, want %s", c.in, got.UTC(), c.want)
		}
	}
	for _, in := range []string{
		"", "2026-12-22", "2026-12-22T12:00:00", "2026-12-22 12:00:00Z", "1766404800", "yesterday",
		"2026-13-01T00:00:00Z", "2026-12-22T12:00:61Z", "2026-12-22T25:00:60Z",
		"2026-06-15T10:30:60Z",      // leap second not at 23:59 UTC
		"2016-12-31T23:59:60+07:00", // 23:59 local is 16:59 UTC
		"2026-12-22T12:00:00x",
	} {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %s, want an error", in, got)
		}
	}
}

// The caller's string is never modified: a timestamp may sit inside signed bytes.
func TestParse_doesNotRewriteInput(t *testing.T) {
	t.Parallel()
	in := "2016-12-31t23:59:60z"
	if _, err := Parse(in); err != nil {
		t.Fatal(err)
	}
	if in != "2016-12-31t23:59:60z" {
		t.Fatalf("input rewritten to %q", in)
	}
}
