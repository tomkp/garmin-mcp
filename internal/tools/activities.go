package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/garmin"
)

// Q is a query string.
type Q = garmin.Query

// activitySummary is what a listed activity keeps unless raw is asked for.
var activitySummary = []string{
	"activityId", "activityName", "startTimeLocal", "locationName", "distance", "duration", "movingDuration",
	"elevationGain", "elevationLoss", "averageSpeed", "maxSpeed", "averageHR", "maxHR", "calories",
	"avgPower", "normPower", "averageRunningCadenceInStepsPerMinute", "averageBikingCadenceInRevPerMinute",
	"steps", "aerobicTrainingEffect", "anaerobicTrainingEffect", "trainingEffectLabel", "activityTrainingLoad",
	"moderateIntensityMinutes", "vigorousIntensityMinutes", "differenceBodyBattery", "vO2MaxValue",
	"hrTimeInZone_1", "hrTimeInZone_2", "hrTimeInZone_3", "hrTimeInZone_4", "hrTimeInZone_5", "pr",
}

// summariseActivities keeps the fields that describe each activity, and its type as a plain key.
func summariseActivities(list []any) []any {
	out := make([]any, 0, len(list))
	for _, item := range list {
		a, ok := item.(map[string]any)
		if !ok {
			continue
		}
		s := Obj{}
		for _, k := range activitySummary {
			if v, ok := a[k]; ok && !isEmpty(v) && v != false {
				s[k] = v
			}
		}
		if t, ok := a["activityType"].(map[string]any); ok {
			s["activityType"] = t["typeKey"]
		}
		out = append(out, s)
	}
	return out
}

// groupTypes turns Garmin's flat list of activity types, each naming its parent, into
// top-level types with their sub-types: "yoga", or {"key": "running", "sub_types": [...]}.
// A sub-type whose parent isn't in the list (a search left it out) is shown with its parent.
func groupTypes(list []any) []any {
	key := func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case map[string]any:
			s, _ := x["key"].(string)
			return s
		}
		return ""
	}
	present := map[string]bool{}
	for _, item := range list {
		present[key(item)] = true
	}
	children := map[string][]any{}
	var order []string
	for _, item := range list {
		t, _ := item.(map[string]any)
		k, parent := key(item), key(t["parent"])
		if k == "" {
			continue
		}
		if parent == "" || parent == k {
			if _, seen := children[k]; !seen {
				children[k] = nil
				order = append(order, k)
			}
			continue
		}
		if _, seen := children[parent]; !seen {
			children[parent] = nil
			order = append(order, parent)
		}
		children[parent] = append(children[parent], k)
	}
	out := make([]any, 0, len(order))
	for _, k := range order {
		switch {
		case len(children[k]) == 0:
			out = append(out, k)
		case present[k]:
			out = append(out, Obj{"key": k, "sub_types": children[k]})
		default:
			out = append(out, Obj{"key": k, "sub_types": children[k], "note": "only the matching sub-types are shown"})
		}
	}
	return out
}

var fileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,119}$`)

func registerActivities(c *Context) {
	add(c, Def{
		Toolset: "activities", Name: "garmin_list_activities", Title: "List activities",
		Description: "The user's recorded activities (runs, rides, swims, walks, strength sessions and so on), newest first. Each item is a summary: ID, name, type, local start time, distance (metres), duration (seconds), elevation gain, average and maximum heart rate, speed (m/s), power, calories, training effect and time in each heart rate zone. " +
			"Without dates it returns the most recent activities. Filter by activity_type (and activity_sub_type) using keys from garmin_list_activity_types, such as running, cycling or swimming. " +
			"Results come a page at a time: when next_start is returned, pass it as start for the next page. search matches within the page that was fetched. raw: true returns every field Garmin has for each activity.",
	}, func(ctx context.Context, a struct {
		StartDate       string `json:"start_date,omitempty" jsonschema:"Only activities on or after this day (YYYY-MM-DD, today or yesterday)"`
		EndDate         string `json:"end_date,omitempty" jsonschema:"Only activities on or before this day (YYYY-MM-DD, today or yesterday)"`
		ActivityType    string `json:"activity_type,omitempty" jsonschema:"Only this type of activity: a key from garmin_list_activity_types, such as running"`
		ActivitySubType string `json:"activity_sub_type,omitempty" jsonschema:"Only this sub-type of activity_type, such as trail_running"`
		Start           int    `json:"start,omitempty" jsonschema:"How many activities to skip, for paging (default 0)"`
		Limit           *int   `json:"limit,omitempty" jsonschema:"How many activities to fetch (default 20, at most 100)"`
		Search          string `json:"search,omitempty" jsonschema:"Keep only activities with this text in any value, such as a name or place (case-insensitive)"`
		ShapeArgs
	}) (any, error) {
		limit := 20
		if a.Limit != nil {
			limit = *a.Limit
		}
		if limit < 1 || limit > 100 {
			return nil, fmt.Errorf("limit must be between 1 and 100, got %d", limit)
		}
		if a.Start < 0 {
			return nil, fmt.Errorf("start must not be negative, got %d", a.Start)
		}
		q := Q{"start": a.Start, "limit": limit, "activityType": a.ActivityType, "activitySubType": a.ActivitySubType}
		for arg, param := range map[string]string{"start_date": "startDate", "end_date": "endDate"} {
			v := a.StartDate
			if arg == "end_date" {
				v = a.EndDate
			}
			if strings.TrimSpace(v) == "" {
				continue
			}
			t, err := c.day(arg, v, c.today())
			if err != nil {
				return nil, err
			}
			q[param] = t.Format(isoDate)
		}
		var list []any
		if err := c.Client.Get(ctx, "/activitylist-service/activities/search/activities", q, &list); err != nil {
			return nil, err
		}
		out := Obj{"start": a.Start, "fetched": len(list)}
		if len(list) == limit {
			out["next_start"] = a.Start + limit
		}
		if query := strings.ToLower(strings.TrimSpace(a.Search)); query != "" {
			var kept []any
			for _, item := range list {
				if containsFold(item, query) {
					kept = append(kept, item)
				}
			}
			list = kept
		}
		items := list
		if !a.Raw {
			items = summariseActivities(list)
		}
		if items == nil {
			items = []any{}
		}
		out["returned"] = len(items)
		if len(a.Fields) > 0 {
			picked, hint := selectFields(items, a.Fields)
			if hint != "" {
				out["hint"] = hint
			}
			out["items"] = picked
			return out, nil
		}
		out["items"] = items
		return out, nil
	})

	add(c, Def{
		Toolset: "activities", Name: "garmin_get_activity", Title: "Get an activity",
		Description: "Everything Garmin summarises about one activity: its type, place and time zone, a summary (distance, durations, speeds, heart rate, power, cadence, elevation, temperature, training effect, calories, Body Battery change, intensity minutes) and split summaries. " +
			"Get the activity_id from garmin_list_activities. It doesn't include how the activity unfolded: garmin_get_activity_track samples it from start to finish" +
			c.ifTool("garmin_download_activity", ", and garmin_download_activity saves the original file with every reading") + ".",
	}, func(ctx context.Context, a struct {
		ActivityID int64 `json:"activity_id" jsonschema:"The activity's ID, from garmin_list_activities"`
		ShapeArgs
	}) (any, error) {
		if a.ActivityID <= 0 {
			return nil, errors.New("activity_id must be a positive number")
		}
		v, err := c.Client.GetAny(ctx, fmt.Sprintf("/activity-service/activity/%d", a.ActivityID), nil)
		if err != nil {
			return nil, err
		}
		return a.shape(Obj{"activity_id": a.ActivityID}, v, false), nil
	})

	registerTrack(c)

	add(c, Def{
		Toolset: "activities", Name: "garmin_get_activity_workouts", Title: "Get an activity's workouts",
		Description: "The structured workouts that were followed during an activity: each workout's name and sport, and its steps. Empty when the activity wasn't a planned workout. Get the activity_id from garmin_list_activities.",
		Empty:       "This activity didn't follow a structured workout.",
	}, func(ctx context.Context, a struct {
		ActivityID int64 `json:"activity_id" jsonschema:"The activity's ID, from garmin_list_activities"`
		ShapeArgs
	}) (any, error) {
		if a.ActivityID <= 0 {
			return nil, errors.New("activity_id must be a positive number")
		}
		v, err := c.Client.GetAny(ctx, fmt.Sprintf("/activity-service/activity/%d/workouts", a.ActivityID), nil)
		if err != nil {
			return nil, err
		}
		return a.shape(Obj{"activity_id": a.ActivityID}, v, false), nil
	})

	add(c, Def{
		Toolset: "activities", Name: "garmin_list_activity_types", Title: "List activity types",
		Description: "The keys Garmin uses for types of activity, grouped as each type with its sub-types: running with trail_running and treadmill_running, cycling with mountain_biking, and so on. Use a type as activity_type, and one of its sub-types as activity_sub_type, in garmin_list_activities. search narrows the list.",
	}, func(ctx context.Context, a struct {
		Search string `json:"search,omitempty" jsonschema:"Keep only types containing this text (case-insensitive)"`
		Raw    bool   `json:"raw,omitempty" jsonschema:"Return Garmin's flat list as it is, rather than grouping sub-types under their types"`
	}) (any, error) {
		var list []any
		if err := c.Client.Get(ctx, "/activity-service/activity/activityTypes/simple", nil, &list); err != nil {
			return nil, err
		}
		if query := strings.ToLower(strings.TrimSpace(a.Search)); query != "" {
			var kept []any
			for _, item := range list {
				if containsFold(item, query) {
					kept = append(kept, item)
				}
			}
			list = kept
		}
		if a.Raw {
			return Obj{"returned": len(list), "items": list}, nil
		}
		return Obj{"returned": len(list), "items": groupTypes(list)}, nil
	})

	add(c, Def{
		Toolset: "activities", Name: "garmin_download_activity", Title: "Download an activity's original file", SavesFiles: true,
		Description: "Saves the file the device recorded for an activity (usually a FIT file inside a ZIP, holding the full second-by-second track, heart rate and sensor data) into the server's files directory, and reports where it was saved and what the ZIP contains. " +
			"extract: true also unpacks the files from the ZIP. Existing files are never overwritten. The file's contents aren't returned: open it with a tool that reads FIT files.",
	}, func(ctx context.Context, a struct {
		ActivityID int64  `json:"activity_id" jsonschema:"The activity's ID, from garmin_list_activities"`
		SaveAs     string `json:"save_as,omitempty" jsonschema:"File name for the ZIP inside the files directory (default activity-<id>.zip). A name only, not a path"`
		Extract    bool   `json:"extract,omitempty" jsonschema:"Also unpack the files inside the ZIP into the files directory"`
	}) (any, error) {
		if a.ActivityID <= 0 {
			return nil, errors.New("activity_id must be a positive number")
		}
		name := strings.TrimSpace(a.SaveAs)
		if name == "" {
			name = fmt.Sprintf("activity-%d.zip", a.ActivityID)
		}
		target, err := c.filePath(name)
		if err != nil {
			return nil, err
		}
		if _, err := os.Lstat(target); err == nil {
			return nil, fmt.Errorf("%s already exists; choose another save_as", name)
		}
		f, err := c.Client.Download(ctx, fmt.Sprintf("/download-service/files/activity/%d", a.ActivityID))
		if err != nil {
			return nil, err
		}
		if err := writeNew(target, bytes.NewReader(f.Data)); err != nil {
			return nil, err
		}
		out := Obj{"activity_id": a.ActivityID, "saved_to": target, "bytes": len(f.Data)}
		zr, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
		if err != nil {
			out["note"] = "The file isn't a ZIP, so there is nothing to list or unpack."
			return out, nil
		}
		var contents []any
		for i, zf := range zr.File {
			entry := Obj{"name": zf.Name, "bytes": zf.UncompressedSize64}
			if a.Extract && !zf.FileInfo().IsDir() {
				if i >= maxZipEntries {
					entry["skipped"] = "too many files in the ZIP"
				} else if path, err := c.extract(zf, a.ActivityID); err != nil {
					entry["skipped"] = err.Error()
				} else {
					entry["saved_to"] = path
				}
			}
			contents = append(contents, entry)
		}
		out["contains"] = contents
		return out, nil
	})
}

const (
	maxZipEntries = 20
	maxExtract    = 256 << 20
)

// filePath turns a file name into a path inside GARMIN_FILES_DIR. Only a plain name is
// accepted, so nothing can be written outside the directory.
func (c *Context) filePath(name string) (string, error) {
	if c.FilesDir == "" {
		return "", errors.New("saving files is off: set GARMIN_FILES_DIR to a directory the server may write to")
	}
	if !fileNameRe.MatchString(name) || strings.Contains(name, "..") {
		return "", fmt.Errorf("%q isn't a usable file name: use letters, digits, spaces, dots, dashes and underscores, without a directory", name)
	}
	path := filepath.Join(c.FilesDir, name)
	if !config.Within(path, c.FilesDir) {
		return "", fmt.Errorf("%q is outside the files directory", name)
	}
	return path, nil
}

// writeNew writes a new file with mode 0600, refusing to replace an existing one (or to
// write through a symlink someone left in its place).
func writeNew(path string, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists", filepath.Base(path))
		}
		return fmt.Errorf("could not save %s: %w", filepath.Base(path), err)
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		os.Remove(path)
		return fmt.Errorf("could not save %s: %w", filepath.Base(path), err)
	}
	return f.Close()
}

// extract unpacks one file from an activity's ZIP. The name inside the ZIP isn't trusted:
// only its base name is used, and when that isn't a usable name the file is called
// activity-<id> with the original extension.
func (c *Context) extract(zf *zip.File, id int64) (string, error) {
	if zf.UncompressedSize64 > maxExtract {
		return "", errors.New("too large to unpack")
	}
	name := filepath.Base(strings.ReplaceAll(zf.Name, "\\", "/"))
	if !fileNameRe.MatchString(name) || strings.Contains(name, "..") {
		ext := filepath.Ext(name)
		if !regexp.MustCompile(`^\.[A-Za-z0-9]{1,8}$`).MatchString(ext) {
			ext = ""
		}
		name = fmt.Sprintf("activity-%d%s", id, ext)
	}
	path, err := c.filePath(name)
	if err != nil {
		return "", err
	}
	rc, err := zf.Open()
	if err != nil {
		return "", fmt.Errorf("could not read it from the ZIP: %w", err)
	}
	defer rc.Close()
	if err := writeNew(path, io.LimitReader(rc, maxExtract)); err != nil {
		return "", err
	}
	return path, nil
}
