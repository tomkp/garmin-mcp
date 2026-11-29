package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/garmin"
	"github.com/tomkp/garmin-mcp/internal/garmin/garmintest"
)

type env struct {
	t       *testing.T
	mock    *garmintest.Mock
	session *mcp.ClientSession
	files   string
}

// today is the day the tests run on: a Wednesday.
var today = time.Date(2026, 3, 11, 9, 30, 0, 0, time.UTC)

func newEnv(t *testing.T, opts ...config.Tools) *env {
	t.Helper()
	m := garmintest.New()
	t.Cleanup(m.Close)
	client, err := garmin.New(m.Config(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	o := config.AllTools()
	if len(opts) > 0 {
		o = opts[0]
	} else {
		o.FilesDir, _ = filepath.EvalSymlinks(t.TempDir())
	}
	now = func() time.Time { return today }
	t.Cleanup(func() { now = time.Now })
	server := NewServer(client, o, nil)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return &env{t: t, mock: m, session: session, files: o.FilesDir}
}

// call runs a tool and decodes its JSON result; a tool error is returned as text.
func (e *env) call(name string, args map[string]any) (map[string]any, string) {
	e.t.Helper()
	res, err := e.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		e.t.Fatalf("%s: %v", name, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return nil, text
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		e.t.Fatalf("%s returned %q: %v", name, text, err)
	}
	return out, ""
}

func (e *env) ok(name string, args map[string]any) map[string]any {
	e.t.Helper()
	out, errText := e.call(name, args)
	if errText != "" {
		e.t.Fatalf("%s: %s", name, errText)
	}
	return out
}

func (e *env) tools() map[string]*mcp.Tool {
	e.t.Helper()
	out := map[string]*mcp.Tool{}
	for tool, err := range e.session.Tools(context.Background(), nil) {
		if err != nil {
			e.t.Fatal(err)
		}
		out[tool.Name] = tool
	}
	return out
}

func TestToolsetsAndAnnotations(t *testing.T) {
	all := newEnv(t).tools()
	if len(all) != 30 {
		t.Errorf("%d tools with everything on, want 30", len(all))
	}
	for name, tool := range all {
		saves := name == "garmin_download_activity"
		if tool.Annotations.ReadOnlyHint == saves {
			t.Errorf("%s: readOnlyHint %t", name, tool.Annotations.ReadOnlyHint)
		}
		if tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Errorf("%s is marked open world", name)
		}
		if !strings.HasPrefix(name, "garmin_") || tool.Title == "" || len(tool.Description) < 40 {
			t.Errorf("%s: missing prefix, title or description", name)
		}
	}

	// Without a files directory nothing can save files; raw is opt-in.
	cfg, err := config.Load(config.MapEnv(map[string]string{"HOME": t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	def := newEnv(t, cfg.Tools).tools()
	for _, name := range []string{"garmin_download_activity", "garmin_api_get"} {
		if _, ok := def[name]; ok {
			t.Errorf("%s is registered by default", name)
		}
	}
	if _, ok := def["garmin_get_menstrual_cycle_summary"]; !ok {
		t.Error("women's health is missing by default")
	}

	only := config.Tools{Toolsets: map[string]bool{"sleep": true}}
	e := newEnv(t, only)
	if got := e.tools(); len(got) != 2 || got["garmin_get_sleep"] == nil {
		t.Errorf("only sleep: %d tools", len(got))
	}
	for p, err := range e.session.Prompts(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		t.Errorf("prompt %s is registered without its tools", p.Name)
	}
}

var toolName = regexp.MustCompile(`garmin_[a-z0-9_]+`)

// Descriptions and prompts must only point at tools that exist under the same settings.
func TestDescriptionsMentionOnlyRealTools(t *testing.T) {
	for _, opts := range []config.Tools{
		config.AllTools(),
		{Toolsets: map[string]bool{"account": true}},
		{Toolsets: map[string]bool{"activities": true}},
		{Toolsets: map[string]bool{"health": true, "sleep": true}},
	} {
		e := newEnv(t, opts)
		tools := e.tools()
		check := func(where, text string) {
			for _, name := range toolName.FindAllString(text, -1) {
				if tools[name] == nil {
					t.Errorf("%s mentions %s, which isn't registered with toolsets %v", where, name, opts.Toolsets)
				}
			}
		}
		for name, tool := range tools {
			check(name, tool.Description)
			b, _ := json.Marshal(tool.InputSchema)
			check(name+" schema", string(b))
		}
		for p, err := range e.session.Prompts(context.Background(), nil) {
			if err != nil {
				t.Fatal(err)
			}
			res, err := e.session.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: p.Name})
			if err != nil {
				t.Fatal(err)
			}
			text := res.Messages[0].Content.(*mcp.TextContent).Text
			// garmin_get_vo2_max is asked for "if it is available".
			check("prompt "+p.Name, strings.ReplaceAll(text, "garmin_get_vo2_max", ""))
		}
	}
}

func TestDayToolDefaultsToTodayAndTidies(t *testing.T) {
	e := newEnv(t)
	e.mock.Handle("/sleep-service/sleep/dailySleep", func(r garmintest.Request) (int, any) {
		return 200, map[string]any{
			"calendarDate": r.Query.Get("date"), "sleepTimeSeconds": 27000, "userProfilePK": 42,
			"autoSleepStartTimestampGMT": nil, "sleepScores": map[string]any{"overall": map[string]any{"value": 81, "qualifierKey": "GOOD"}, "empty": map[string]any{}},
		}
	})
	out := e.ok("garmin_get_sleep", nil)
	data := out["data"].(map[string]any)
	if out["date"] != "2026-03-11" || data["calendarDate"] != "2026-03-11" {
		t.Errorf("default date: %v", out)
	}
	if _, ok := data["userProfilePK"]; ok {
		t.Error("the account identifier was kept")
	}
	if _, ok := data["autoSleepStartTimestampGMT"]; ok {
		t.Error("a null field was kept")
	}
	if _, ok := data["sleepScores"].(map[string]any)["empty"]; ok {
		t.Error("an empty object was kept")
	}

	out = e.ok("garmin_get_sleep", map[string]any{"date": "yesterday", "raw": true})
	data = out["data"].(map[string]any)
	if out["date"] != "2026-03-10" || data["userProfilePK"] == nil {
		t.Errorf("raw yesterday: %v", out)
	}
	if _, ok := data["autoSleepStartTimestampGMT"]; !ok {
		t.Error("raw dropped a null field")
	}

	out = e.ok("garmin_get_sleep", map[string]any{"date": "2026-02-01", "fields": []string{"sleepScores.overall.value", "sleepTimeSeconds"}})
	b, _ := json.Marshal(out["data"])
	if string(b) != `{"sleepScores":{"overall":{"value":81}},"sleepTimeSeconds":27000}` {
		t.Errorf("fields: %s", b)
	}
	out = e.ok("garmin_get_sleep", map[string]any{"fields": []string{"nope"}})
	if hint, _ := out["hint"].(string); !strings.Contains(hint, "calendarDate") {
		t.Errorf("hint: %v", out)
	}

	if _, errText := e.call("garmin_get_sleep", map[string]any{"date": "11/03/2026"}); !strings.Contains(errText, "YYYY-MM-DD") {
		t.Errorf("bad date: %q", errText)
	}
}

func TestNoDataIsExplained(t *testing.T) {
	e := newEnv(t)
	e.mock.Handle("/periodichealth-service/menstrualcycle/summary/2026-03-11", func(garmintest.Request) (int, any) { return 200, nil })
	e.mock.JSON("/usersummary-service/stats/hydration/daily/2026-03-05/2026-03-11", []any{})
	e.mock.JSON("/sleep-service/sleep/dailySleep", map[string]any{"deviceRemCapable": true, "retro": false})
	e.mock.JSON("/goal-service/goal/user/effective/weightgoal/2026-02-10/2026-03-11", map[string]any{"userGoals": []any{}, "userGoalRanges": nil})
	e.mock.JSON("/activity-service/activity/7/workouts", []any{})
	for _, c := range []struct {
		name string
		out  map[string]any
		want string
	}{
		{"summary", e.ok("garmin_get_menstrual_cycle_summary", nil), "no data"},
		{"sleep", e.ok("garmin_get_sleep", map[string]any{"date": "2026-01-01"}), "no data"},
		// Where nothing recorded has a likelier reason than the device, the note gives it.
		{"hydration", e.ok("garmin_get_hydration", nil), "No hydration was logged"},
		{"goals", e.ok("garmin_get_weight_goals", nil), "No weight goal"},
		{"workouts", e.ok("garmin_get_activity_workouts", map[string]any{"activity_id": 7}), "didn't follow a structured workout"},
	} {
		if note, _ := c.out["note"].(string); !strings.Contains(note, c.want) {
			t.Errorf("%s: %v", c.name, c.out)
		}
	}
}

func TestTimeSeriesAreThinned(t *testing.T) {
	e := newEnv(t)
	values := make([]any, 711)
	for i := range values {
		values[i] = []any{1770000000000 + i*120000, 50 + i%40}
	}
	e.mock.JSON("/wellness-service/wellness/dailyHeartRate", map[string]any{"restingHeartRate": 48, "heartRateValues": values})
	out := e.ok("garmin_get_heart_rate", nil)
	got := out["data"].(map[string]any)["heartRateValues"].([]any)
	if len(got) > maxSeries+1 || len(got) < maxSeries/2 {
		t.Errorf("%d points kept", len(got))
	}
	first, last := got[0].([]any), got[len(got)-1].([]any)
	if first[0].(float64) != 1770000000000 || last[0].(float64) != float64(1770000000000+710*120000) {
		t.Errorf("first and last points weren't kept: %v %v", first, last)
	}
	if note := fmt.Sprint(out["thinned"]); !strings.Contains(note, "heartRateValues") || !strings.Contains(note, "of 711") {
		t.Errorf("thinned note: %v", out["thinned"])
	}
	out = e.ok("garmin_get_heart_rate", map[string]any{"raw": true})
	if n := len(out["data"].(map[string]any)["heartRateValues"].([]any)); n != 711 || out["thinned"] != nil {
		t.Errorf("raw kept %d points, thinned %v", n, out["thinned"])
	}
}

func TestLongRangesAreFetchedInPieces(t *testing.T) {
	e := newEnv(t)
	var asked []string
	re := regexp.MustCompile(`^/usersummary-service/stats/steps/daily/(\d{4}-\d{2}-\d{2})/(\d{4}-\d{2}-\d{2})$`)
	for _, r := range [][2]string{{"2026-01-01", "2026-01-28"}, {"2026-01-29", "2026-02-25"}, {"2026-02-26", "2026-03-11"}, {"2026-03-05", "2026-03-11"}} {
		e.mock.Handle("/usersummary-service/stats/steps/daily/"+r[0]+"/"+r[1], func(req garmintest.Request) (int, any) {
			m := re.FindStringSubmatch(req.Path)
			asked = append(asked, m[1]+".."+m[2])
			start, _ := time.Parse(isoDate, m[1])
			end, _ := time.Parse(isoDate, m[2])
			var days []any
			for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
				days = append(days, map[string]any{"calendarDate": d.Format(isoDate), "totalSteps": 1000})
			}
			return 200, days
		})
	}
	out := e.ok("garmin_get_steps", map[string]any{"start_date": "2026-01-01"})
	items := out["data"].([]any)
	if out["days"].(float64) != 70 || out["count"].(float64) != 70 || len(items) != 70 {
		t.Errorf("70 days: days %v, count %v, items %d", out["days"], out["count"], len(items))
	}
	if strings.Join(asked, " ") != "2026-01-01..2026-01-28 2026-01-29..2026-02-25 2026-02-26..2026-03-11" {
		t.Errorf("pieces: %v", asked)
	}
	if items[0].(map[string]any)["calendarDate"] != "2026-01-01" || items[69].(map[string]any)["calendarDate"] != "2026-03-11" {
		t.Error("the pieces weren't joined in order")
	}

	// The default is the last seven days, in one request.
	asked = nil
	out = e.ok("garmin_get_steps", nil)
	if out["start_date"] != "2026-03-05" || out["end_date"] != "2026-03-11" || len(asked) != 1 {
		t.Errorf("default range: %v, asked %v", out, asked)
	}

	for args, want := range map[string]string{
		`{"days": 400}`:                           "at most 366 days",
		`{"days": 0}`:                             "at least 1",
		`{"start_date": "2026-03-12"}`:            "after end_date",
		`{"start_date": "2026-03-01", "days": 3}`: "not both",
		`{"end_date": "soon"}`:                    "YYYY-MM-DD",
	} {
		var a map[string]any
		_ = json.Unmarshal([]byte(args), &a)
		if _, errText := e.call("garmin_get_steps", a); !strings.Contains(errText, want) {
			t.Errorf("%s: %q, want %q", args, errText, want)
		}
	}
}

func TestWrappedRangesAreUnwrapped(t *testing.T) {
	e := newEnv(t)
	e.mock.Handle("/usersummary-service/v2/dailysummaries", func(r garmintest.Request) (int, any) {
		return 200, map[string]any{"data": []any{map[string]any{"calendarDate": r.Query.Get("startDate"), "uuid": "x", "movement": map[string]any{"steps": 9000}}}}
	})
	e.mock.JSON("/hrv-service/hrv/daily/2026-03-05/2026-03-11", map[string]any{"hrvSummaries": []any{map[string]any{"calendarDate": "2026-03-11", "lastNightAvg": 55}}, "userProfilePk": 1})
	out := e.ok("garmin_get_daily_summaries", map[string]any{"days": 1, "fields": []string{"movement.steps"}})
	if b, _ := json.Marshal(out["data"]); string(b) != `[{"movement":{"steps":9000}}]` || out["count"].(float64) != 1 {
		t.Errorf("daily summaries: %v", out)
	}
	out = e.ok("garmin_get_hrv_summaries", nil)
	if b, _ := json.Marshal(out["data"]); string(b) != `[{"calendarDate":"2026-03-11","lastNightAvg":55}]` {
		t.Errorf("hrv summaries: %s", b)
	}
}

func activity(id int64, name, typ string) map[string]any {
	return map[string]any{
		"activityId": id, "activityName": name, "activityType": map[string]any{"typeId": 1, "typeKey": typ, "parentTypeId": 17},
		"startTimeLocal": "2026-03-10 07:01:00", "distance": 10012.5, "duration": 3001.2, "averageHR": 148, "ownerFullName": "Someone",
		"ownerProfileImageUrlLarge": "https://example.invalid/a.png", "hasVideo": false, "pr": false, "lapCount": 10,
	}
}

func TestListActivities(t *testing.T) {
	e := newEnv(t)
	e.mock.Handle("/activitylist-service/activities/search/activities", func(r garmintest.Request) (int, any) {
		return 200, []any{activity(21000000001, "Morning Run", "running"), activity(21000000002, "Lunch Ride", "cycling")}
	})
	out := e.ok("garmin_list_activities", map[string]any{"start_date": "2026-03-01", "end_date": "today", "activity_type": "running", "limit": 2})
	q := e.mock.Requests()[0].Query
	if q.Get("startDate") != "2026-03-01" || q.Get("endDate") != "2026-03-11" || q.Get("activityType") != "running" || q.Get("limit") != "2" || q.Get("start") != "0" || q.Has("activitySubType") {
		t.Errorf("query: %v", q)
	}
	items := out["items"].([]any)
	first := items[0].(map[string]any)
	if b, _ := json.Marshal(first["activityId"]); string(b) != "21000000001" {
		t.Errorf("activityId: %s", b)
	}
	if first["activityType"] != "running" || first["activityName"] != "Morning Run" || first["distance"].(float64) != 10012.5 {
		t.Errorf("summary: %v", first)
	}
	for _, gone := range []string{"ownerFullName", "ownerProfileImageUrlLarge", "lapCount", "pr"} {
		if _, ok := first[gone]; ok {
			t.Errorf("summary kept %s", gone)
		}
	}
	if out["next_start"].(float64) != 2 || out["returned"].(float64) != 2 {
		t.Errorf("paging: %v", out)
	}

	out = e.ok("garmin_list_activities", map[string]any{"search": "RIDE", "raw": true})
	items = out["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["lapCount"] == nil || out["next_start"] != nil {
		t.Errorf("search with raw: %v", out)
	}
	if q := e.mock.Requests()[1].Query; q.Has("startDate") || q.Get("limit") != "20" {
		t.Errorf("default query: %v", q)
	}
	out = e.ok("garmin_list_activities", map[string]any{"fields": []string{"activityName"}})
	if b, _ := json.Marshal(out["items"]); string(b) != `[{"activityName":"Morning Run"},{"activityName":"Lunch Ride"}]` {
		t.Errorf("fields: %s", b)
	}
	if _, errText := e.call("garmin_list_activities", map[string]any{"limit": 500}); !strings.Contains(errText, "between 1 and 100") {
		t.Errorf("limit: %q", errText)
	}
}

func TestOverviewToleratesMissingParts(t *testing.T) {
	e := newEnv(t)
	e.mock.JSON("/usersummary-service/v2/dailysummaries", map[string]any{"data": []any{map[string]any{"calendarDate": "2026-03-11", "movement": map[string]any{"steps": 4321}, "userProfilePk": 9}}})
	e.mock.JSON("/sleep-service/sleep/dailySleep", map[string]any{"calendarDate": "2026-03-11", "sleepTimeSeconds": 25200, "sleepScores": map[string]any{"overall": map[string]any{"value": 77}, "stress": map[string]any{"qualifierKey": "FAIR"}}, "retro": false})
	e.mock.Handle("/hrv-service/hrv/2026-03-11", func(garmintest.Request) (int, any) { return 500, map[string]any{"message": "boom"} })
	e.mock.JSON("/activitylist-service/activities/search/activities", []any{activity(1, "Run", "running")})
	out := e.ok("garmin_get_overview", nil)
	if out["date"] != "2026-03-11" || out["daily_summary"].(map[string]any)["movement"].(map[string]any)["steps"].(float64) != 4321 {
		t.Errorf("daily summary: %v", out)
	}
	sleep := out["sleep"].(map[string]any)
	if b, _ := json.Marshal(sleep); string(b) != `{"calendarDate":"2026-03-11","sleepScores":{"overall":{"value":77}},"sleepTimeSeconds":25200}` {
		t.Errorf("sleep: %s", b)
	}
	if out["hrv"] != nil || !strings.Contains(fmt.Sprint(out["errors"]), "500") {
		t.Errorf("hrv error: %v", out)
	}
	if acts := out["recent_activities"].([]any); len(acts) != 1 || acts[0].(map[string]any)["activityType"] != "running" {
		t.Errorf("activities: %v", out["recent_activities"])
	}
	var week garmintest.Request
	for _, r := range e.mock.Requests() {
		if strings.HasPrefix(r.Path, "/activitylist-service") {
			week = r
		}
	}
	if week.Query.Get("startDate") != "2026-03-05" || week.Query.Get("endDate") != "2026-03-11" {
		t.Errorf("activities range: %v", week.Query)
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestDownloadActivity(t *testing.T) {
	e := newEnv(t)
	data := zipOf(t, map[string]string{"21000000001_ACTIVITY.fit": "fit-bytes", "../../escape.fit": "nope"})
	e.mock.Handle("/download-service/files/activity/21000000001", func(garmintest.Request) (int, any) { return 200, data })

	out := e.ok("garmin_download_activity", map[string]any{"activity_id": 21000000001, "extract": true})
	zipPath := filepath.Join(e.files, "activity-21000000001.zip")
	if out["saved_to"] != zipPath {
		t.Errorf("saved_to: %v", out["saved_to"])
	}
	if got, err := os.ReadFile(zipPath); err != nil || !bytes.Equal(got, data) {
		t.Errorf("zip on disk: %v", err)
	}
	if st, _ := os.Stat(zipPath); st.Mode().Perm() != 0o600 {
		t.Errorf("zip mode: %v", st.Mode())
	}
	if got, _ := os.ReadFile(filepath.Join(e.files, "21000000001_ACTIVITY.fit")); string(got) != "fit-bytes" {
		t.Errorf("extracted fit: %q", got)
	}
	// A name that tries to leave the directory is reduced to its base name.
	if got, _ := os.ReadFile(filepath.Join(e.files, "escape.fit")); string(got) != "nope" {
		t.Errorf("escape.fit: %q", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(e.files))
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "escape") {
			t.Errorf("a file escaped the files directory: %s", entry.Name())
		}
	}

	if _, errText := e.call("garmin_download_activity", map[string]any{"activity_id": 21000000001}); !strings.Contains(errText, "already exists") {
		t.Errorf("overwrite: %q", errText)
	}
	for _, name := range []string{"../x.zip", "/etc/x.zip", "a/b.zip", ".hidden", ""} {
		if name == "" {
			continue
		}
		if _, errText := e.call("garmin_download_activity", map[string]any{"activity_id": 21000000001, "save_as": name}); !strings.Contains(errText, "usable file name") {
			t.Errorf("save_as %q: %q", name, errText)
		}
	}
	out = e.ok("garmin_download_activity", map[string]any{"activity_id": 21000000001, "save_as": "run.zip", "extract": true})
	if b, _ := json.Marshal(out["contains"]); !strings.Contains(string(b), "already exists") {
		t.Errorf("extracting over existing files: %s", b)
	}
	if _, errText := e.call("garmin_download_activity", map[string]any{"activity_id": -1}); !strings.Contains(errText, "positive") {
		t.Errorf("bad id: %q", errText)
	}
}

func TestRawTool(t *testing.T) {
	opts := config.AllTools()
	opts.RawAllow = []string{"/sleep-service"}
	e := newEnv(t, opts)
	e.mock.Handle("/sleep-service/sleep/new", func(r garmintest.Request) (int, any) {
		return 200, map[string]any{"date": r.Query.Get("date"), "userProfilePK": 1}
	})
	out := e.ok("garmin_api_get", map[string]any{"path": "/sleep-service/sleep/new", "query": map[string]any{"date": "2026-03-01"}})
	if b, _ := json.Marshal(out["data"]); string(b) != `{"date":"2026-03-01"}` {
		t.Errorf("raw: %s", b)
	}
	for path, want := range map[string]string{
		"/hrv-service/hrv/2026-03-01":    "isn't allowed",
		"/sleep-service/../hrv-service":  "..",
		"https://evil.example.com/sleep": "single /",
		"/sleep-service/x?date=1":        "query",
	} {
		if _, errText := e.call("garmin_api_get", map[string]any{"path": path}); !strings.Contains(errText, want) {
			t.Errorf("%s: %q, want %q", path, errText, want)
		}
	}
}

func TestActivityTypesAndStatus(t *testing.T) {
	e := newEnv(t)
	e.mock.JSON("/activity-service/activity/activityTypes/simple", []any{
		map[string]any{"key": "running", "parent": nil},
		map[string]any{"key": "yoga"},
		map[string]any{"key": "trail_running", "parent": "running"},
		map[string]any{"key": "treadmill_running", "parent": map[string]any{"key": "running"}},
	})
	out := e.ok("garmin_list_activity_types", nil)
	if b, _ := json.Marshal(out["items"]); string(b) != `[{"key":"running","sub_types":["trail_running","treadmill_running"]},"yoga"]` {
		t.Errorf("types: %s", b)
	}
	out = e.ok("garmin_list_activity_types", map[string]any{"search": "trail"})
	if b, _ := json.Marshal(out["items"]); out["returned"].(float64) != 1 || !strings.HasPrefix(string(b), `[{"key":"running","note":`) || !strings.Contains(string(b), `"sub_types":["trail_running"]`) {
		t.Errorf("search: %s", b)
	}
	status := e.ok("garmin_get_auth_status", nil)
	if status["has_api_key"] != true || status["api_key_source"] != "GARMIN_PERSONAL_API_KEY" {
		t.Errorf("status: %v", status)
	}
	if b, _ := json.Marshal(status); strings.Contains(string(b), garmintest.APIKey) {
		t.Errorf("status reveals the key: %s", b)
	}
}

func TestOversizedResultsAreRefusedWithAdvice(t *testing.T) {
	opts := config.AllTools()
	opts.MaxResultChars = 300
	e := newEnv(t, opts)
	e.mock.Handle("/usersummary-service/stats/steps/daily/2026-02-12/2026-03-11", func(garmintest.Request) (int, any) {
		var days []any
		for i := range 28 {
			days = append(days, map[string]any{"calendarDate": fmt.Sprintf("2026-02-%02d", i+1), "totalSteps": 1000, "stepGoal": 8000})
		}
		return 200, days
	})
	_, errText := e.call("garmin_get_steps", map[string]any{"days": 28})
	for _, want := range []string{"over this server's limit of 300", "fewer days", "calendarDate, stepGoal, totalSteps"} {
		if !strings.Contains(errText, want) {
			t.Errorf("oversized: %q, want %q", errText, want)
		}
	}
	e.mock.JSON("/usersummary-service/stats/steps/daily/2026-03-10/2026-03-11", []any{map[string]any{"calendarDate": "2026-03-10", "totalSteps": 1}})
	if out := e.ok("garmin_get_steps", map[string]any{"days": 2}); out["count"].(float64) != 1 {
		t.Errorf("small result: %v", out)
	}
}

func TestThin(t *testing.T) {
	for _, n := range []int{1, 48, 49, 96, 97, 711, 5000} {
		list := make([]any, n)
		for i := range list {
			list[i] = i
		}
		notes := map[string]string{}
		got := thin(list, 48, "", notes).([]any)
		if n <= 48 {
			if len(got) != n || len(notes) != 0 {
				t.Errorf("%d items: kept %d, notes %v", n, len(got), notes)
			}
			continue
		}
		if len(got) > 49 || got[0] != 0 || got[len(got)-1] != n-1 || len(notes) != 1 {
			t.Errorf("%d items: kept %d (%v..%v), notes %v", n, len(got), got[0], got[len(got)-1], notes)
		}
	}
}

func TestJoin(t *testing.T) {
	if got := join([]any{1}, []any{2, 3}).([]any); len(got) != 3 {
		t.Errorf("lists: %v", got)
	}
	got := join(map[string]any{"data": []any{1}, "total": 1}, map[string]any{"data": []any{2}, "total": 9, "extra": true}).(map[string]any)
	if len(got["data"].([]any)) != 2 || got["total"] != 1 || got["extra"] != true {
		t.Errorf("objects: %v", got)
	}
	if got := join(nil, []any{1}).([]any); len(got) != 1 {
		t.Errorf("nil: %v", got)
	}
}

func TestVersionComesFromTheLinkerThenTheModule(t *testing.T) {
	for _, c := range []struct{ linked, module, want string }{
		{"1.2.3", "v9.9.9", "1.2.3"},
		{devVersion, "v1.2.3", "1.2.3"},
		{devVersion, "", devVersion},
		{devVersion, "(devel)", devVersion},
	} {
		if got := resolveVersion(c.linked, c.module); got != c.want {
			t.Errorf("resolveVersion(%q, %q) = %q, want %q", c.linked, c.module, got, c.want)
		}
	}
}

func TestFieldsThatMatchNothingAreNamedWithWhatThereIs(t *testing.T) {
	days := []any{
		map[string]any{"calendarDate": "2026-03-01", "heartRate": map[string]any{"restingValue": 50, "maxValue": 120}},
		map[string]any{"calendarDate": "2026-03-02", "heartRate": map[string]any{"restingValue": 51, "minValue": 44}, "steps": 9000},
	}
	picked, hint := selectFields(days, []string{"calendarDate", "heartRate.restingHeartRate", "heartRate.avg", "nope", "calendarDate.year"})
	if b, _ := json.Marshal(picked); string(b) != `[{"calendarDate":"2026-03-01"},{"calendarDate":"2026-03-02"}]` {
		t.Errorf("picked: %s", b)
	}
	for _, want := range []string{
		"heartRate.restingHeartRate, heartRate.avg (heartRate has: maxValue, minValue, restingValue)",
		"nope (available fields: calendarDate, heartRate, steps)",
		"calendarDate.year (calendarDate has no fields inside it)",
	} {
		if !strings.Contains(hint, want) {
			t.Errorf("hint lacks %q: %s", want, hint)
		}
	}

	// A field that only some items have was found, and so was everything here.
	if _, hint := selectFields(days, []string{"steps", "heartRate.minValue", "heartRate"}); hint != "" {
		t.Errorf("unexpected hint: %s", hint)
	}
	// Nothing matched at all: an empty result of the same kind, and a hint.
	picked, hint = selectFields(days, []string{"nope"})
	if b, _ := json.Marshal(picked); string(b) != `[]` || !strings.Contains(hint, "available fields: calendarDate") {
		t.Errorf("none matched: %s, %s", b, hint)
	}
}

func TestARangeWithoutWeighInsSaysSo(t *testing.T) {
	e := newEnv(t)
	// The default range is the last 30 days.
	e.mock.JSON("/weight-service/weight/range/2026-02-10/2026-03-11", map[string]any{
		"dailyWeightSummaries": []any{},
		"previousDateWeight":   map[string]any{"calendarDate": "2026-01-02", "weight": 70000.0},
		"totalAverage":         map[string]any{"from": 1, "until": 2},
	})
	out := e.ok("garmin_get_weight", nil)
	if note, _ := out["note"].(string); out["days"] != float64(30) || !strings.Contains(note, "no weigh-ins") || !strings.Contains(note, "previousDateWeight") {
		t.Errorf("no weigh-ins: %v", out)
	}

	e.mock.JSON("/weight-service/weight/range/2026-03-01/2026-03-11", map[string]any{
		"dailyWeightSummaries": []any{map[string]any{"summaryDate": "2026-03-04", "maxWeight": 70000.0}},
	})
	if out := e.ok("garmin_get_weight", map[string]any{"start_date": "2026-03-01"}); out["note"] != nil {
		t.Errorf("weigh-ins: %v", out)
	}
}

func TestSingleTimestampsBecomeClockTimes(t *testing.T) {
	night := map[string]any{
		// Garmin's Local timestamps already count in the user's zone: this is 00:04:13 on their clock, an hour ahead of GMT.
		"sleepStartTimestampLocal": json.Number("1784505853000"),
		"sleepStartTimestampGMT":   json.Number("1784502253000"),
		"startTimestampGMT":        "2026-07-20T00:00:00.0",
		"id":                       json.Number("1784505853000"),
		"awakeCount":               json.Number("2"),
		"readings":                 []any{[]any{json.Number("1784505853000"), json.Number("55")}},
	}
	b, _ := json.Marshal(tidy(night))
	want := `{"awakeCount":2,"id":1784505853000,"readings":[[1784505853000,55]],"sleepStartTimestampGMT":"2026-07-19T23:04:13.0","sleepStartTimestampLocal":"2026-07-20T00:04:13.0","startTimestampGMT":"2026-07-20T00:00:00.0"}`
	if string(b) != want {
		t.Errorf("tidy:\n got %s\nwant %s", b, want)
	}
}

func TestActivityTrackIsATableOfTheMetricsAskedFor(t *testing.T) {
	e := newEnv(t)
	// Descriptors come in no particular order: metricsIndex is the position in each row.
	descriptors := []any{
		map[string]any{"metricsIndex": 2, "key": "directHeartRate", "unit": map[string]any{"key": "bpm"}},
		map[string]any{"metricsIndex": 0, "key": "directLatitude", "unit": map[string]any{"key": "dd"}},
		map[string]any{"metricsIndex": 4, "key": "sumDistance", "unit": map[string]any{"key": "meter"}},
		map[string]any{"metricsIndex": 1, "key": "sumDuration", "unit": map[string]any{"key": "second"}},
		map[string]any{"metricsIndex": 3, "key": "directPower", "unit": map[string]any{"key": "watt"}},
		map[string]any{"metricsIndex": 5, "key": "directSpeed", "unit": map[string]any{"key": "mps"}},
	}
	var samples []any
	for i := 0; i < 25; i++ {
		// Power was never recorded; heart rate is missing from the first sample.
		var hr any = 140 + i
		if i == 0 {
			hr = nil
		}
		samples = append(samples, map[string]any{"metrics": []any{50.123456789, i * 10, hr, nil, float64(i) * 33.3333333, 3.3333333}})
	}
	var asked url.Values
	e.mock.Handle("/activity-service/activity/7/details", func(r garmintest.Request) (int, any) {
		asked = r.Query
		return 200, map[string]any{"activityId": 7, "totalMetricsCount": 1800, "metricDescriptors": descriptors, "activityDetailMetrics": samples}
	})

	out := e.ok("garmin_get_activity_track", map[string]any{"activity_id": 7, "points": 5})
	if asked.Get("maxChartSize") != "5" || asked.Get("maxPolylineSize") != "0" {
		t.Errorf("asked Garmin for %v", asked)
	}
	if b, _ := json.Marshal(out["columns"]); string(b) != `["sumDuration","sumDistance","directSpeed","directHeartRate"]` {
		t.Errorf("columns: %s", b)
	}
	if b, _ := json.Marshal(out["units"]); string(b) != `{"directHeartRate":"bpm","directSpeed":"mps","sumDistance":"meter","sumDuration":"second"}` {
		t.Errorf("units: %s", b)
	}
	// Exactly 5 of the 25 samples, evenly spaced with both ends; values rounded to two places.
	if b, _ := json.Marshal(out["rows"]); string(b) != `[[0,0,3.33,null],[60,200,3.33,146],[120,400,3.33,152],[180,600,3.33,158],[240,800,3.33,164]]` {
		t.Errorf("rows: %s", b)
	}
	if b, _ := json.Marshal(out["left_out"]); string(b) != `["directLatitude"]` || out["points"] != float64(5) || out["recorded_points"] != float64(1800) {
		t.Errorf("left out %s, points %v of %v", b, out["points"], out["recorded_points"])
	}

	// Named metrics come back in the order asked for, positions unrounded, with a hint
	// for one that wasn't recorded and the rest listed as left out.
	out = e.ok("garmin_get_activity_track", map[string]any{"activity_id": 7, "points": 2, "metrics": []string{"directLatitude", "sumDistance", "directBikeCadence"}})
	rows, _ := json.Marshal(out["rows"])
	hint, _ := out["hint"].(string)
	if string(rows) != `[[50.123456789,0],[50.123456789,800]]` || !strings.Contains(hint, "directBikeCadence") || !strings.Contains(hint, "It has: sumDuration, sumDistance") {
		t.Errorf("named metrics: %s, hint %q", rows, hint)
	}
	if b, _ := json.Marshal(out["left_out"]); string(b) != `["sumDuration","directSpeed","directHeartRate","directPower"]` {
		t.Errorf("left out: %s", b)
	}

	if _, errText := e.call("garmin_get_activity_track", map[string]any{"activity_id": 7, "metrics": []string{"nope"}}); !strings.Contains(errText, "It has: sumDuration") {
		t.Errorf("no metric matched: %q", errText)
	}
	if _, errText := e.call("garmin_get_activity_track", map[string]any{"activity_id": 7, "points": 1}); !strings.Contains(errText, "between 2 and 2000") {
		t.Errorf("points: %q", errText)
	}
	raw := e.ok("garmin_get_activity_track", map[string]any{"activity_id": 7, "raw": true})
	if data, _ := raw["data"].(map[string]any); data["metricDescriptors"] == nil || raw["rows"] != nil {
		t.Errorf("raw: %v", raw)
	}

	e.mock.JSON("/activity-service/activity/8/details", map[string]any{"activityId": 8, "detailsAvailable": false, "metricDescriptors": nil, "activityDetailMetrics": nil})
	if note, _ := e.ok("garmin_get_activity_track", map[string]any{"activity_id": 8})["note"].(string); !strings.Contains(note, "no track") {
		t.Errorf("no track: %q", note)
	}
}

func TestATrackThatIsTooLargeSaysHowToShrinkIt(t *testing.T) {
	small := config.AllTools()
	small.MaxResultChars = 200
	e := newEnv(t, small)
	var samples []any
	for i := 0; i < 100; i++ {
		samples = append(samples, map[string]any{"metrics": []any{i, i * 3}})
	}
	e.mock.JSON("/activity-service/activity/7/details", map[string]any{
		"metricDescriptors":     []any{map[string]any{"metricsIndex": 0, "key": "sumDuration"}, map[string]any{"metricsIndex": 1, "key": "sumDistance"}},
		"activityDetailMetrics": samples,
	})
	_, errText := e.call("garmin_get_activity_track", map[string]any{"activity_id": 7})
	if !strings.Contains(errText, "fewer points, or name fewer metrics") || strings.Contains(errText, "fewer days") {
		t.Errorf("too large: %q", errText)
	}
}

func TestAuthStatusSaysWhenThereIsANewerRelease(t *testing.T) {
	if out := newEnv(t).ok("garmin_get_auth_status", nil); out["version"] != Version || out["update_available"] != nil {
		t.Errorf("without a notice: %v", out)
	}
	o := config.AllTools()
	o.UpdateNotice = func() string { return "garmin-mcp 9.9.9 has been released" }
	if out := newEnv(t, o).ok("garmin_get_auth_status", nil); out["update_available"] != "garmin-mcp 9.9.9 has been released" {
		t.Errorf("with a notice: %v", out)
	}
}
