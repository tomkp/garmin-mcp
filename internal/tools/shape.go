package tools

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ShapeArgs control how much of Garmin's response a tool returns.
type ShapeArgs struct {
	Fields []string `json:"fields,omitempty" jsonschema:"Keep only these fields (dot paths, such as sleepScores.overall.value). Lists along a path are walked item by item"`
	Raw    bool     `json:"raw,omitempty" jsonschema:"Return Garmin's response exactly as it is: nothing left out and no time series thinned. Can be very large"`
}

// shapeHelp is the server instructions' explanation of the shaping arguments.
const shapeHelp = "Results are Garmin's own JSON with its field names, tidied to save space: empty fields and account identifiers are left out, single timestamps are written as clock times, and long time series (heart rate through the day, HRV readings) are thinned to evenly spaced points, noted under `thinned`. " +
	"Pass `fields` (dot paths such as sleepScores.overall.value) to keep only what you need, or `raw: true` for everything. "

// maxSeries is how many points of a time series are kept unless raw is asked for.
const maxSeries = 48

// noise holds fields that identify the account rather than describe the data. They are
// left out unless raw is asked for.
var noise = map[string]bool{
	"userProfilePK": true, "userProfilePk": true, "userProfileId": true, "userId": true,
	"ownerId": true, "ownerDisplayName": true, "ownerFullName": true,
	"ownerProfileImageUrlLarge": true, "ownerProfileImageUrlMedium": true, "ownerProfileImageUrlSmall": true,
	"userInfoDto": true, "uuid": true, "activityUUID": true, "deviceId": true,
}

// tidy drops null and empty fields and the noise fields, and writes single timestamps
// given in milliseconds as clock times. Items of a list are never dropped or changed:
// lists such as [timestamp, value] are positional.
func tidy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(Obj, len(x))
		for k, val := range x {
			if noise[k] {
				continue
			}
			val = tidy(val)
			if isEmpty(val) {
				continue
			}
			if isClockKey(k) {
				if s, ok := clockString(val); ok {
					val = s
				}
			}
			out[k] = val
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = tidy(val)
		}
		return out
	}
	return v
}

// isClockKey reports whether a field holds one moment in time, by Garmin's naming:
// sleepStartTimestampLocal, sleepEndTimestampGMT, timestampGMT and so on.
func isClockKey(k string) bool {
	k = strings.ToLower(k)
	return strings.HasSuffix(k, "timestamplocal") || strings.HasSuffix(k, "timestampgmt")
}

// clockString renders a count of milliseconds since 1970 the way Garmin writes its other
// timestamps (2026-03-10T22:51:48.0). A field ending Local already counts in the user's
// own time zone, so no zone is applied: the result is the time on their clock.
func clockString(v any) (string, bool) {
	var ms int64
	switch x := v.(type) {
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			return "", false
		}
		ms = n
	case float64:
		ms = int64(x)
	case int64:
		ms = x
	case int:
		ms = int64(x)
	default:
		return "", false
	}
	// Anything outside 1973 to 5138 isn't a millisecond timestamp.
	if ms < 1e11 || ms >= 1e14 {
		return "", false
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05") + ".0", true
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

// thin cuts lists longer than max down to evenly spaced items, always keeping the first
// and last, and records what it did in notes by dot path.
func thin(v any, max int, path string, notes map[string]string) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(Obj, len(x))
		for k, val := range x {
			p := k
			if path != "" {
				p = path + "." + k
			}
			out[k] = thin(val, max, p, notes)
		}
		return out
	case []any:
		kept := x
		if len(x) > max {
			step := (len(x) + max - 1) / max
			kept = make([]any, 0, max+1)
			for i := 0; i < len(x); i += step {
				kept = append(kept, x[i])
			}
			if (len(x)-1)%step != 0 {
				kept = append(kept, x[len(x)-1])
			}
			name := path
			if name == "" {
				name = "(the list)"
			}
			notes[name] = fmt.Sprintf("%d of %d points kept (every %s, and the last); pass raw: true for all of them", len(kept), len(x), ordinal(step))
		}
		out := make([]any, len(kept))
		for i, val := range kept {
			out[i] = thin(val, max, path, notes)
		}
		return out
	}
	return v
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

const noData = "Garmin has no data for this. The device may not record it, it may not be set up, or it hasn't synced yet."

// shape applies the shaping arguments to data and adds the result to out under "data":
// tidy and thin unless raw, then keep only the requested fields.
func (a ShapeArgs) shape(out Obj, data any, series bool) Obj {
	if isEmpty(data) || (!a.Raw && isEmpty(tidy(data))) {
		out["data"] = data
		out["note"] = noData
		return out
	}
	if !a.Raw {
		data = tidy(data)
		if series {
			notes := map[string]string{}
			data = thin(data, maxSeries, "", notes)
			if len(notes) > 0 {
				out["thinned"] = notes
			}
		}
	}
	if len(a.Fields) > 0 {
		picked, hint := selectFields(data, a.Fields)
		data = picked
		if hint != "" {
			out["hint"] = hint
		}
	}
	out["data"] = data
	return out
}

// containsFold reports whether any text or number in v contains q (already lower-case).
func containsFold(v any, q string) bool {
	switch x := v.(type) {
	case map[string]any:
		for _, val := range x {
			if containsFold(val, q) {
				return true
			}
		}
	case []any:
		for _, val := range x {
			if containsFold(val, q) {
				return true
			}
		}
	case string:
		return strings.Contains(strings.ToLower(x), q)
	case json.Number:
		return strings.Contains(x.String(), q)
	case int, int64, float64:
		return strings.Contains(fmt.Sprint(x), q)
	}
	return false
}

// selectFields keeps only the requested fields of an object, or of each item of a list.
// The hint names each requested field that wasn't found anywhere, and the fields there are
// to choose from at the point where its path stopped matching.
func selectFields(v any, fields []string) (any, string) {
	var paths [][]string
	for _, f := range fields {
		f = strings.Trim(strings.TrimSpace(f), ".")
		if f == "" {
			continue
		}
		paths = append(paths, strings.Split(f, "."))
	}
	if len(paths) == 0 {
		return v, ""
	}
	picked, ok := pick(v, paths)
	if !ok {
		switch v.(type) {
		case map[string]any:
			picked = Obj{}
		case []any:
			picked = []any{}
		}
	}
	return picked, missingHint(v, paths)
}

// missingHint describes the paths that match nothing in v, grouped by where they stopped
// matching so the fields available there are listed once.
func missingHint(v any, paths [][]string) string {
	type group struct {
		names []string
		avail []string
	}
	groups := map[string]*group{}
	var order []string
	for _, p := range paths {
		depth, avail := resolve(v, p)
		if depth == len(p) {
			continue
		}
		at := strings.Join(p[:depth], ".")
		g := groups[at]
		if g == nil {
			g = &group{avail: avail}
			groups[at] = g
			order = append(order, at)
		}
		g.names = append(g.names, strings.Join(p, "."))
	}
	if len(order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(order))
	for _, at := range order {
		g := groups[at]
		where := "available fields: "
		if at != "" {
			where = at + " has: "
		}
		switch {
		case len(g.avail) > 0:
			parts = append(parts, fmt.Sprintf("%s (%s%s)", strings.Join(g.names, ", "), where, strings.Join(g.avail, ", ")))
		case at != "":
			parts = append(parts, fmt.Sprintf("%s (%s has no fields inside it)", strings.Join(g.names, ", "), at))
		default:
			parts = append(parts, strings.Join(g.names, ", "))
		}
	}
	return "These requested fields were not found, so they were left out: " + strings.Join(parts, "; ") + "."
}

// resolve follows path into v, through each item of any list on the way, and reports how
// many of its segments matched somewhere. When that is fewer than all of them, avail lists
// the fields at the point where the best attempt stopped.
func resolve(v any, path []string) (depth int, avail []string) {
	if len(path) == 0 {
		return 0, nil
	}
	switch x := v.(type) {
	case []any:
		keys := map[string]bool{}
		for _, e := range x {
			d, a := resolve(e, path)
			if d == len(path) {
				return d, nil
			}
			if d > depth {
				depth, keys = d, map[string]bool{}
			}
			if d == depth {
				for _, k := range a {
					keys[k] = true
				}
			}
		}
		return depth, sortedKeys(keys)
	case map[string]any:
		val, ok := x[path[0]]
		if !ok {
			keys := make(map[string]bool, len(x))
			for k := range x {
				keys[k] = true
			}
			return 0, sortedKeys(keys)
		}
		d, a := resolve(val, path[1:])
		return d + 1, a
	}
	return 0, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// pick copies the paths that exist in v, keeping their nesting. Lists along a path are
// walked item by item, so splitSummaries.distance keeps each split's distance.
func pick(v any, paths [][]string) (any, bool) {
	switch x := v.(type) {
	case []any:
		out := []any{}
		for _, e := range x {
			if p, ok := pick(e, paths); ok {
				out = append(out, p)
			}
		}
		return out, len(out) > 0
	case map[string]any:
		out := Obj{}
		tails := map[string][][]string{}
		var heads []string
		for _, p := range paths {
			if _, seen := tails[p[0]]; !seen {
				heads = append(heads, p[0])
			}
			tails[p[0]] = append(tails[p[0]], p[1:])
		}
		for _, h := range heads {
			val, ok := x[h]
			if !ok {
				continue
			}
			whole := false
			var sub [][]string
			for _, t := range tails[h] {
				if len(t) == 0 {
					whole = true
				} else {
					sub = append(sub, t)
				}
			}
			if whole {
				out[h] = val
			} else if p, ok := pick(val, sub); ok {
				out[h] = p
			}
		}
		return out, len(out) > 0
	}
	return nil, false
}
