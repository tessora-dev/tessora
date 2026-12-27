package store

import (
	"example.com/tessora/internal/kernel"
	"strconv"
	"strings"
	"time"
)

// UTC only. DOM and DOW cannot both be constrained. Search by day rather
// than minute, including the eight-year gap around non-leap centuries.
func cronAt(expr string, since time.Time) (time.Time, error) {
	fields := strings.Fields(expr)
	if len(expr) > 160 || len(fields) != 5 || (fields[2] != "*" && fields[4] != "*") {
		return time.Time{}, kernel.ErrInput
	}
	var match [5][60]bool
	for i, field := range fields {
		lo, hi := []int{0, 0, 1, 1, 0}[i], []int{59, 23, 31, 12, 6}[i]
		for _, part := range strings.Split(field, ",") {
			a, b, step := lo, hi, 1
			span, stride, has := strings.Cut(part, "/")
			if has {
				v, err := strconv.Atoi(stride)
				if err != nil || v < 1 || v > hi-lo+1 {
					return time.Time{}, kernel.ErrInput
				}
				step = v
			}
			if span != "*" {
				left, right, ranged := strings.Cut(span, "-")
				if !ranged {
					if has {
						return time.Time{}, kernel.ErrInput
					}
					right = left
				}
				x, err := strconv.Atoi(left)
				y, bad := strconv.Atoi(right)
				if err != nil || bad != nil || x < lo || y > hi || x > y {
					return time.Time{}, kernel.ErrInput
				}
				a, b = x, y
			}
			for j := a; j <= b; j += step {
				match[i][j] = true
			}
		}
	}
	for day := since.UTC().Truncate(24 * time.Hour); !day.After(since.AddDate(8, 0, 1)); day = day.AddDate(0, 0, 1) {
		if !match[3][day.Month()] || !match[2][day.Day()] || !match[4][day.Weekday()] {
			continue
		}
		for hour := 0; hour < 24; hour++ {
			if !match[1][hour] {
				continue
			}
			for minute := 0; minute < 60; minute++ {
				if match[0][minute] {
					t := day.Add(time.Duration(hour*60+minute) * time.Minute)
					if !t.Before(since) {
						return t, nil
					}
				}
			}
		}
	}
	return time.Time{}, kernel.ErrInput
}
