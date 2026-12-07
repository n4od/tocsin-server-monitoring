package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ParseClockWindow parses a local-time window such as "22:00-07:00" and
// returns its start and end as durations since midnight. The window may wrap
// across midnight; a wrapping window therefore has end < start.
func ParseClockWindow(s string) (time.Duration, time.Duration, error) {
	start, end, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0, errors.New(`expected "HH:MM-HH:MM"`)
	}
	sd, err := parseClock(start)
	if err != nil {
		return 0, 0, fmt.Errorf("start: %w", err)
	}
	ed, err := parseClock(end)
	if err != nil {
		return 0, 0, fmt.Errorf("end: %w", err)
	}
	if sd == ed {
		return 0, 0, errors.New("start and end must differ")
	}
	return sd, ed, nil
}

func parseClock(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	hh, mm, ok := strings.Cut(s, ":")
	if !ok {
		return 0, fmt.Errorf("invalid time %q (want HH:MM)", s)
	}
	if len(hh) != 2 || len(mm) != 2 {
		return 0, fmt.Errorf("invalid time %q (want HH:MM)", s)
	}
	hour, err := strconv.Atoi(hh)
	if err != nil || hour < 0 || hour > 23 {
		return 0, fmt.Errorf("invalid hour in %q", s)
	}
	minute, err := strconv.Atoi(mm)
	if err != nil || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("invalid minute in %q", s)
	}
	return time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute, nil
}

// InWindow reports whether t (as a wall-clock time of day) falls inside the
// window. Wrapping windows such as 22:00-07:00 are supported.
func InWindow(t, start, end time.Duration) bool {
	day := 24 * time.Hour
	t = ((t % day) + day) % day
	if start <= end {
		return t >= start && t < end
	}
	return t >= start || t < end
}
