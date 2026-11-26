package tools

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ShapeArgs control how much of Garmin's response a tool returns.
type ShapeArgs struct {
	Fields []string `json:"fields,omitempty" jsonschema:"Keep only these fields (dot paths, such as sleepScores.overall.value). Lists along a path are walked item by item"`
	Raw    bool     `json:"raw,omitempty" jsonschema:"Return Garmin's response exactly as it is: nothing left out and no time series thinned. Can be very large"`
}

// shapeHelp is the server instructions' explanation of the shaping arguments.
const shapeHelp = "Results are Garmin's own JSON with its field names, tidied to save space: empty fields and account identifiers are left out, and long time series (heart rate through the day, HRV readings) are thinned to evenly spaced points, noted under `thinned`. " +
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

// tidy drops null and empty fields and the noise fields. Items of a list are never
// dropped: lists such as [timestamp, value] are positional.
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
// When none of them exist, the hint names the fields that do.
func selectFields(v any, fields []string) (any, string) {
	var paths [][]string
	var names []string
	for _, f := range fields {
		f = strings.Trim(strings.TrimSpace(f), ".")
		if f == "" {
			continue
		}
		paths = append(paths, strings.Split(f, "."))
		names = append(names, f)
	}
	if len(paths) == 0 {
		return v, ""
	}
	picked, ok := pick(v, paths)
	if ok {
		return picked, ""
	}
	var first map[string]any
	switch x := v.(type) {
	case map[string]any:
		first = x
		picked = Obj{}
	case []any:
		picked = []any{}
		if len(x) > 0 {
			first, _ = x[0].(map[string]any)
		}
	}
	if first == nil {
		return picked, ""
	}
	avail := make([]string, 0, len(first))
	for k := range first {
		avail = append(avail, k)
	}
	sort.Strings(avail)
	return picked, fmt.Sprintf("None of the requested fields (%s) exist. Available fields: %s.", strings.Join(names, ", "), strings.Join(avail, ", "))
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
