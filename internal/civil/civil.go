// Package civil parses and formats XML Schema dates/dateTimes with the simulator's
// local-time rules (spec 5.2): xs:date is a civil date, xs:dateTime keeps its offset,
// zone-less values are read in the provider time zone and ambiguous or non-existent
// local instants (DST changes) are rejected.
package civil

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	dtRe   = regexp.MustCompile(`^(-?\d{4,})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(\.\d+)?(Z|[+-]\d{2}:\d{2})?$`)
	dateRe = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})(Z|[+-]\d{2}:\d{2})?$`)

	ErrAmbiguous   = errors.New("moment local ambiguu la schimbarea orei")
	ErrNonexistent = errors.New("moment local inexistent la schimbarea orei")
)

// ParseDateTime parses an xs:dateTime. Zone-less values are interpreted in loc.
func ParseDateTime(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	m := dtRe.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, fmt.Errorf("xs:dateTime invalid: %q", s)
	}
	var y, mo, d, h, mi, sec int
	fmt.Sscanf(m[1], "%d", &y)
	fmt.Sscanf(m[2], "%d", &mo)
	fmt.Sscanf(m[3], "%d", &d)
	fmt.Sscanf(m[4], "%d", &h)
	fmt.Sscanf(m[5], "%d", &mi)
	fmt.Sscanf(m[6], "%d", &sec)
	ns := 0
	if m[7] != "" {
		frac := (m[7][1:] + "000000000")[:9]
		fmt.Sscanf(frac, "%d", &ns)
	}
	if h == 24 && mi == 0 && sec == 0 && ns == 0 {
		return time.Time{}, fmt.Errorf("xs:dateTime invalid: ora 24")
	}
	if mo < 1 || mo > 12 || d < 1 || h > 23 || mi > 59 || sec > 59 {
		return time.Time{}, fmt.Errorf("xs:dateTime in afara intervalului: %q", s)
	}
	if m[8] == "" {
		return localInstant(y, mo, d, h, mi, sec, ns, loc)
	}
	var zone *time.Location
	if m[8] == "Z" {
		zone = time.UTC
	} else {
		var sign, zh, zm int
		sign = 1
		if m[8][0] == '-' {
			sign = -1
		}
		fmt.Sscanf(m[8][1:], "%d:%d", &zh, &zm)
		if zh > 14 || zm > 59 {
			return time.Time{}, fmt.Errorf("offset invalid: %q", s)
		}
		zone = time.FixedZone(m[8], sign*(zh*3600+zm*60))
	}
	t := time.Date(y, time.Month(mo), d, h, mi, sec, ns, zone)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
		return time.Time{}, fmt.Errorf("data calendaristica inexistenta: %q", s)
	}
	return t, nil
}

func localInstant(y, mo, d, h, mi, sec, ns int, loc *time.Location) (time.Time, error) {
	t := time.Date(y, time.Month(mo), d, h, mi, sec, ns, loc)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
		return time.Time{}, fmt.Errorf("data calendaristica inexistenta")
	}
	if t.Hour() != h || t.Minute() != mi {
		return time.Time{}, ErrNonexistent
	}
	// Ambiguity: the same wall time exists under two different offsets.
	_, offBefore := t.Add(-4 * time.Hour).Zone()
	_, offAfter := t.Add(4 * time.Hour).Zone()
	if offBefore != offAfter {
		wall := func(off int) time.Time {
			return time.Date(y, time.Month(mo), d, h, mi, sec, ns, time.FixedZone("x", off))
		}
		matches := 0
		for _, off := range []int{offBefore, offAfter} {
			c := wall(off).In(loc)
			if c.Hour() == h && c.Minute() == mi && c.Day() == d {
				matches++
			}
		}
		if matches == 2 {
			return time.Time{}, ErrAmbiguous
		}
	}
	return t, nil
}

// ParseDate parses an xs:date (an optional zone suffix is accepted and ignored: the value
// stays a civil date).
func ParseDate(s string) (time.Time, error) {
	m := dateRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return time.Time{}, fmt.Errorf("xs:date invalid: %q", s)
	}
	t, err := time.Parse("2006-01-02", m[1]+"-"+m[2]+"-"+m[3])
	if err != nil {
		return time.Time{}, fmt.Errorf("xs:date invalid: %q", s)
	}
	return t, nil
}

func FormatDate(t time.Time) string { return t.Format("2006-01-02") }

// Offset formats an instant as xs:dateTime with its +hh:mm offset in loc.
func FormatDateTime(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("2006-01-02T15:04:05-07:00")
}

// NextDay returns the day after a civil date string.
func NextDay(d string) string {
	t, _ := time.Parse("2006-01-02", d)
	return t.AddDate(0, 0, 1).Format("2006-01-02")
}

func PrevDay(d string) string {
	t, _ := time.Parse("2006-01-02", d)
	return t.AddDate(0, 0, -1).Format("2006-01-02")
}
