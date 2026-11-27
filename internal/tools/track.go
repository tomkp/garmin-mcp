package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// What the activity details endpoint does, measured against the live API:
//   - maxChartSize is a rough target: Garmin returned 118 rows for 100, 473 for 500 and
//     1980 for 2000, and every sample (one a second on most devices) once the target
//     passes their number. Without it, about 250 rows.
//   - maxPolylineSize 0 leaves the route's points out. The same positions are available
//     as the directLatitude and directLongitude metrics.
//   - Which metrics there are depends on the sport and the sensors, and metricDescriptors
//     isn't in column order: metricsIndex is the position in each row.
const (
	trackDefaultPoints = 100
	trackMaxPoints     = 2000
)

// trackFirst is the order of the columns that say where in the activity a row is, and
// the ones most often wanted. The rest follow alphabetically.
var trackFirst = []string{"directTimestamp", "sumDuration", "sumElapsedDuration", "sumMovingDuration", "sumDistance", "directSpeed", "directHeartRate", "directElevation"}

// trackLeftOut are the metrics a track leaves out unless they are asked for by name:
// positions, which say where the user was, and ones that repeat another column.
var trackLeftOut = map[string]bool{
	"directLatitude": true, "directLongitude": true,
	"directTimestamp": true, "sumElapsedDuration": true, "sumMovingDuration": true,
	"directDoubleCadence": true, "directFractionalCadence": true, "sumAccumulatedPower": true,
}

// trackExact are the metrics whose values aren't rounded.
var trackExact = map[string]bool{"directLatitude": true, "directLongitude": true, "directTimestamp": true}

type trackIn struct {
	ActivityID int64    `json:"activity_id" jsonschema:"The activity's ID, from garmin_list_activities"`
	Points     *int     `json:"points,omitempty" jsonschema:"The most evenly spaced rows to return, the first and last samples included (default 100, at most 2000). More rows cost more: name fewer metrics to afford them"`
	Metrics    []string `json:"metrics,omitempty" jsonschema:"Only these metrics, by Garmin's names, such as sumDistance, sumDuration and directHeartRate. Default: all that were recorded except positions and duplicates, which left_out lists"`
	Raw        bool     `json:"raw,omitempty" jsonschema:"Return Garmin's response as it is, with every metric in rows ordered by metricsIndex, rather than as a table"`
}

func registerTrack(c *Context) {
	add(c, Def{
		Toolset: "activities", Name: "garmin_get_activity_track", Title: "Get an activity's track",
		Description: "How an activity unfolded: evenly spaced samples from start to finish as a table, with a row for each sample and a column for each metric, named as Garmin names them. " +
			"sumDuration (seconds) and sumDistance (metres) count up from the start, so the pace of any stretch is the difference between two rows; the direct metrics are readings at that moment, such as directHeartRate, directSpeed (m/s), directElevation, directPower and directRunCadence. units gives each column's unit. " +
			"Which metrics exist depends on the sport and sensors. Use it for pacing, splits, heart rate drift and where the effort changed; garmin_get_activity has the totals. " +
			"Positions (directLatitude, directLongitude) are left out unless named in metrics. Get the activity_id from garmin_list_activities.",
		Smaller: "Ask for fewer points, or name fewer metrics",
	}, func(ctx context.Context, a trackIn) (any, error) {
		if a.ActivityID <= 0 {
			return nil, errors.New("activity_id must be a positive number")
		}
		points := trackDefaultPoints
		if a.Points != nil {
			points = *a.Points
		}
		if points < 2 || points > trackMaxPoints {
			return nil, fmt.Errorf("points must be between 2 and %d, got %d", trackMaxPoints, points)
		}
		v, err := c.Client.GetAny(ctx, fmt.Sprintf("/activity-service/activity/%d/details", a.ActivityID), Q{"maxChartSize": points, "maxPolylineSize": 0})
		if err != nil {
			return nil, err
		}
		out := Obj{"activity_id": a.ActivityID}
		if a.Raw {
			out["data"] = v
			return out, nil
		}
		return trackTable(out, v, points, a.Metrics)
	})
}

// trackTable turns Garmin's rows and descriptors into columns, units and rows.
func trackTable(out Obj, v any, points int, want []string) (any, error) {
	res, _ := v.(map[string]any)
	samples, _ := res["activityDetailMetrics"].([]any)
	index, units := map[string]int{}, map[string]string{}
	for _, d := range asList(res["metricDescriptors"]) {
		desc, _ := d.(map[string]any)
		key, _ := desc["key"].(string)
		i, ok := asInt(desc["metricsIndex"])
		if key == "" || !ok {
			continue
		}
		index[key] = i
		if unit, _ := desc["unit"].(map[string]any); unit != nil {
			if name, _ := unit["key"].(string); name != "" {
				units[key] = name
			}
		}
	}
	if len(samples) == 0 || len(index) == 0 {
		out["note"] = "Garmin has no track for this activity. It may have been entered by hand, or recorded without samples."
		return out, nil
	}

	// When Garmin returns more rows than asked for, pick exactly that many, evenly spaced
	// and including the first and last.
	if len(samples) > points {
		kept := make([]any, points)
		for i := range kept {
			kept[i] = samples[(i*(len(samples)-1)+(points-1)/2)/(points-1)]
		}
		samples = kept
	}
	rows := make([][]any, len(samples))
	for i, s := range samples {
		sample, _ := s.(map[string]any)
		rows[i], _ = sample["metrics"].([]any)
	}

	columns, unknown := trackColumns(index, rows, want)
	if len(columns) == 0 {
		return nil, fmt.Errorf("none of the requested metrics (%s) were recorded for this activity. It has: %s", strings.Join(want, ", "), strings.Join(orderMetrics(index), ", "))
	}
	if len(unknown) > 0 {
		out["hint"] = fmt.Sprintf("These metrics were not recorded for this activity, so they were left out: %s. It has: %s.", strings.Join(unknown, ", "), strings.Join(orderMetrics(index), ", "))
	}

	table := make([][]any, len(rows))
	for r, row := range rows {
		table[r] = make([]any, len(columns))
		for i, col := range columns {
			if at := index[col]; at < len(row) {
				table[r][i] = trackValue(row[at], trackExact[col])
			}
		}
	}
	kept := map[string]bool{}
	shown := Obj{}
	for _, col := range columns {
		kept[col] = true
		if u := units[col]; u != "" {
			shown[col] = u
		}
	}
	var leftOut []string
	for _, key := range orderMetrics(index) {
		if !kept[key] && (len(want) > 0 || trackLeftOut[key]) {
			leftOut = append(leftOut, key)
		}
	}
	out["points"] = len(table)
	if total, ok := asInt(res["totalMetricsCount"]); ok {
		out["recorded_points"] = total
	}
	out["columns"] = columns
	out["units"] = shown
	if len(leftOut) > 0 {
		out["left_out"] = leftOut
	}
	out["rows"] = table
	return out, nil
}

// trackColumns picks the columns: the ones asked for that exist, or by default every
// metric that has a reading, apart from positions and duplicates.
func trackColumns(index map[string]int, rows [][]any, want []string) (columns, unknown []string) {
	if len(want) > 0 {
		seen := map[string]bool{}
		for _, w := range want {
			w = strings.TrimSpace(w)
			if _, ok := index[w]; !ok {
				if w != "" {
					unknown = append(unknown, w)
				}
				continue
			}
			if !seen[w] {
				seen[w] = true
				columns = append(columns, w)
			}
		}
		return columns, unknown
	}
	for _, key := range orderMetrics(index) {
		if trackLeftOut[key] {
			continue
		}
		at := index[key]
		for _, row := range rows {
			if at < len(row) && row[at] != nil {
				columns = append(columns, key)
				break
			}
		}
	}
	return columns, nil
}

// orderMetrics lists the metric names: the columns that place a row first, then the rest.
func orderMetrics(index map[string]int) []string {
	first := make([]string, 0, len(index))
	placed := map[string]bool{}
	for _, key := range trackFirst {
		if _, ok := index[key]; ok {
			first = append(first, key)
			placed[key] = true
		}
	}
	var rest []string
	for key := range index {
		if !placed[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	return append(first, rest...)
}

// trackValue rounds a reading to two decimal places, which is finer than any of these
// sensors measure, and saves two thirds of the size. Positions and timestamps are kept
// as they are.
func trackValue(v any, exact bool) any {
	var f float64
	switch x := v.(type) {
	case json.Number:
		n, err := x.Float64()
		if err != nil {
			return v
		}
		f = n
	case float64:
		f = x
	default:
		return v
	}
	if exact {
		// A whole number (a timestamp) is written without an exponent.
		if f == math.Trunc(f) && math.Abs(f) < 1e15 {
			return json.Number(strconv.FormatFloat(f, 'f', 0, 64))
		}
		return v
	}
	return json.Number(strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64))
}

func asList(v any) []any {
	list, _ := v.([]any)
	return list
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case json.Number:
		n, err := x.Int64()
		return int(n), err == nil
	case float64:
		return int(x), true
	case int:
		return x, true
	}
	return 0, false
}
