package tools

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const isoDate = "2006-01-02"

// DayArgs pick the day a tool reports on.
type DayArgs struct {
	Date string `json:"date,omitempty" jsonschema:"The day as YYYY-MM-DD, or today or yesterday (default: today)"`
}

// RangeArgs pick the days a tool reports on.
type RangeArgs struct {
	StartDate string `json:"start_date,omitempty" jsonschema:"First day as YYYY-MM-DD (default: set by days)"`
	EndDate   string `json:"end_date,omitempty" jsonschema:"Last day as YYYY-MM-DD, or today or yesterday (default: today)"`
	Days      *int   `json:"days,omitempty" jsonschema:"Instead of start_date: how many days to cover, ending on end_date (default 7)"`
}

// MonthArgs are RangeArgs for the tools that cover the last 30 days by default: what
// they report changes too slowly for a week to show much.
type MonthArgs struct {
	StartDate string `json:"start_date,omitempty" jsonschema:"First day as YYYY-MM-DD (default: set by days)"`
	EndDate   string `json:"end_date,omitempty" jsonschema:"Last day as YYYY-MM-DD, or today or yesterday (default: today)"`
	Days      *int   `json:"days,omitempty" jsonschema:"Instead of start_date: how many days to cover, ending on end_date (default 30)"`
}

// rangeArgs applies the 30-day default.
func (a MonthArgs) rangeArgs() RangeArgs {
	r := RangeArgs(a)
	if r.Days == nil && strings.TrimSpace(r.StartDate) == "" {
		days := 30
		r.Days = &days
	}
	return r
}

// dateHelp is the server instructions' explanation of the date arguments.
const dateHelp = "Dates are YYYY-MM-DD in the user's own time zone; `today` and `yesterday` work too, and every result says which dates it covers, so you don't need to know today's date. " +
	"Tools for one day take `date` (default today). Tools for several days take `end_date` (default today) with either `start_date` or `days` (default 7, so the last week, or 30 where the tool says so); long ranges are fetched in pieces for you. " +
	"A night's sleep and its HRV belong to the day you woke up. "

// now is the clock that "today" comes from; tests replace it.
var now = time.Now

// today is the current day in the server's time zone (set TZ to change it).
func (c *Context) today() time.Time {
	y, m, d := now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// day parses a date argument: YYYY-MM-DD, today or yesterday; empty means fallback.
func (c *Context) day(name, v string, fallback time.Time) (time.Time, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return fallback, nil
	case "today":
		return c.today(), nil
	case "yesterday":
		return c.today().AddDate(0, 0, -1), nil
	}
	t, err := time.Parse(isoDate, strings.TrimSpace(v))
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be a date as YYYY-MM-DD (or today or yesterday), got %q", name, v)
	}
	return t, nil
}

// one resolves a DayArgs to a date string.
func (c *Context) one(a DayArgs) (string, error) {
	t, err := c.day("date", a.Date, c.today())
	if err != nil {
		return "", err
	}
	return t.Format(isoDate), nil
}

// span resolves RangeArgs to an inclusive range of at most maxDays days.
func (c *Context) span(a RangeArgs, maxDays int) (start, end time.Time, err error) {
	if end, err = c.day("end_date", a.EndDate, c.today()); err != nil {
		return
	}
	switch {
	case strings.TrimSpace(a.StartDate) != "" && a.Days != nil:
		err = fmt.Errorf("give start_date or days, not both")
		return
	case strings.TrimSpace(a.StartDate) != "":
		if start, err = c.day("start_date", a.StartDate, end); err != nil {
			return
		}
	default:
		days := 7
		if a.Days != nil {
			days = *a.Days
		}
		if days < 1 {
			err = fmt.Errorf("days must be at least 1, got %d", days)
			return
		}
		start = end.AddDate(0, 0, -(days - 1))
	}
	if start.After(end) {
		err = fmt.Errorf("start_date (%s) is after end_date (%s)", start.Format(isoDate), end.Format(isoDate))
		return
	}
	if n := daysBetween(start, end); n > maxDays {
		err = fmt.Errorf("that is %d days; this tool covers at most %d days in one call. Ask for a shorter range, or make several calls", n, maxDays)
	}
	return
}

// daysBetween counts the days in an inclusive range.
func daysBetween(start, end time.Time) int {
	return int(end.Sub(start).Hours()/24) + 1
}

// limits describe how many days an endpoint accepts in one request and how many days a
// tool will fetch in one call by making several requests.
type limits struct {
	// chunk is the most days Garmin accepts in one request (found with cmd/live-check -ranges).
	chunk int
	// total is the most days one tool call covers.
	total int
}

// fetchRange calls fetch for the range, in pieces of at most chunk days, oldest first.
// Pieces that are lists are joined into one list. Garmin returns some ranges as an object
// holding a list (such as {"data": [...]}): the lists under each such key are joined too.
func fetchRange(ctx context.Context, start, end time.Time, chunk int, fetch func(ctx context.Context, start, end string) (any, error)) (any, error) {
	var merged any
	first := true
	for from := start; !from.After(end); from = from.AddDate(0, 0, chunk) {
		to := from.AddDate(0, 0, chunk-1)
		if to.After(end) {
			to = end
		}
		piece, err := fetch(ctx, from.Format(isoDate), to.Format(isoDate))
		if err != nil {
			return nil, err
		}
		if first {
			merged, first = piece, false
			continue
		}
		merged = join(merged, piece)
	}
	return merged, nil
}

// join appends piece to merged: lists are concatenated, and so are the lists inside two objects.
func join(merged, piece any) any {
	switch m := merged.(type) {
	case nil:
		return piece
	case []any:
		if p, ok := piece.([]any); ok {
			return append(m, p...)
		}
	case map[string]any:
		if p, ok := piece.(map[string]any); ok {
			for k, pv := range p {
				pl, isList := pv.([]any)
				if !isList {
					if _, has := m[k]; !has {
						m[k] = pv
					}
					continue
				}
				ml, _ := m[k].([]any)
				m[k] = append(ml, pl...)
			}
		}
	}
	return merged
}
