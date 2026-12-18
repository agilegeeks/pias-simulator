package civil

import (
	"testing"
	"time"
)

func TestParseDateTime(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Bucharest")
	if err != nil {
		t.Fatal(err)
	}
	ok := []struct{ in, utc string }{
		{"2026-12-10T12:00:00+02:00", "2026-12-10T10:00:00Z"},
		{"2026-12-10T12:00:00", "2026-12-10T10:00:00Z"}, // fara zona: ora locala (iarna +02)
		{"2026-07-10T12:00:00", "2026-07-10T09:00:00Z"}, // vara +03
		{"2026-12-10T12:00:00Z", "2026-12-10T12:00:00Z"},
		{"2026-12-10T12:00:00.5-05:00", "2026-12-10T17:00:00.5Z"},
	}
	for _, c := range ok {
		got, err := ParseDateTime(c.in, loc)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if got.UTC().Format("2006-01-02T15:04:05.9Z07:00") != c.utc {
			t.Errorf("%s -> %s, asteptat %s", c.in, got.UTC().Format(time.RFC3339Nano), c.utc)
		}
	}
	bad := []string{
		"", "2026-12-10", "2026-02-30T10:00:00", "2026-13-01T10:00:00", "2026-12-10T24:00:00", "2026-12-10T25:00:00",
		"2026-12-10T12:00:60", "2026-12-10T12:00:00+15:00",
		"2026-03-29T03:30:00", // inexistent: se sare de la 03:00 la 04:00 in Europe/Bucharest
		"2026-10-25T03:30:00", // ambiguu: 03:30 apare de doua ori
	}
	for _, in := range bad {
		if _, err := ParseDateTime(in, loc); err == nil {
			t.Errorf("%q ar fi trebuit respins", in)
		}
	}
}

func TestDayHelpers(t *testing.T) {
	if NextDay("2026-12-31") != "2027-01-01" || PrevDay("2026-03-01") != "2026-02-28" {
		t.Fatal("NextDay/PrevDay")
	}
}
