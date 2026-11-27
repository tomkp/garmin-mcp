// Command live-check calls every Personal API endpoint garmin-mcp uses with your own key
// and reports the HTTP status and the shape of each response: field names, types and
// list lengths, never the values. Use it to see what Garmin returns for your account and
// to spot endpoints that have changed.
//
//	go run ./cmd/live-check            # every endpoint, shapes to stdout
//	go run ./cmd/live-check -ranges    # also find how many days each range endpoint accepts
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/garmin"
)

type check struct {
	name   string
	path   func(start, end string) string
	query  func(start, end string) garmin.Query
	ranged bool
}

func p(format string) func(string, string) string {
	return func(s, e string) string {
		return strings.NewReplacer("{s}", s, "{e}", e).Replace(format)
	}
}

func se(s, e string) garmin.Query  { return garmin.Query{"startDate": s, "endDate": e} }
func day(_, e string) garmin.Query { return garmin.Query{"date": e} }

var checks = []check{
	{name: "profile settings", path: p("/userprofile-service/userprofile/settings")},
	{name: "heart rate zones", path: p("/biometric-service/heartRateZones/v2")},
	{name: "activity types", path: p("/activity-service/activity/activityTypes/simple")},
	{name: "activities", path: p("/activitylist-service/activities/search/activities"), query: func(s, e string) garmin.Query {
		return garmin.Query{"start": 0, "limit": 5, "startDate": s, "endDate": e}
	}, ranged: true},
	{name: "daily summaries", path: p("/usersummary-service/v2/dailysummaries"), query: se, ranged: true},
	{name: "steps", path: p("/usersummary-service/stats/steps/daily/{s}/{e}"), ranged: true},
	{name: "stress", path: p("/usersummary-service/stats/stress/daily/{s}/{e}"), ranged: true},
	{name: "hydration", path: p("/usersummary-service/stats/hydration/daily/{s}/{e}"), ranged: true},
	{name: "body battery", path: p("/wellness-service/wellness/bodyBattery/reports/daily"), query: se, ranged: true},
	{name: "heart rate (day)", path: p("/wellness-service/wellness/dailyHeartRate"), query: day},
	{name: "spo2 (day)", path: p("/wellness-service/wellness/daily/spo2acclimation/{e}")},
	{name: "wellness activity summaries", path: p("/wellnessactivity-service/activity/summary/range/{s}/{e}"), ranged: true},
	{name: "vo2 max", path: p("/metrics-service/metrics/maxmet/daily/{s}/{e}"), ranged: true},
	{name: "fitness age (day)", path: p("/fitnessage-service/fitnessage/v2/{e}")},
	{name: "sleep (day)", path: p("/sleep-service/sleep/dailySleep"), query: day},
	{name: "sleep summaries", path: p("/sleep-service/sleep/dailySleepSummariesByDate"), query: se, ranged: true},
	{name: "hrv (day)", path: p("/hrv-service/hrv/{e}")},
	{name: "hrv summaries", path: p("/hrv-service/hrv/daily/{s}/{e}"), ranged: true},
	{name: "weight", path: p("/weight-service/weight/range/{s}/{e}"), query: func(string, string) garmin.Query { return garmin.Query{"includeAll": "true"} }, ranged: true},
	{name: "weight goals", path: p("/goal-service/goal/user/effective/weightgoal/{s}/{e}"), ranged: true},
	{name: "food log (day)", path: p("/nutrition-service/food/logs/{e}")},
	{name: "menstrual cycle summary (day)", path: p("/periodichealth-service/menstrualcycle/summary/{e}")},
	{name: "menstrual cycle day view", path: p("/periodichealth-service/menstrualcycle/dayview/{e}"), query: func(_, e string) garmin.Query { return garmin.Query{"todayDate": e} }},
}

func main() {
	log.SetFlags(0)
	ranges := flag.Bool("ranges", false, "also try longer date ranges to find each endpoint's limit")
	only := flag.String("only", "", "only run checks whose name contains this")
	depth := flag.Int("depth", 4, "how deep to describe nested values")
	daysAgo := flag.Int("days-ago", 1, "the day to ask about, counted back from today")
	flag.Parse()

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		log.Fatal(err)
	}
	cfg.Garmin.UserAgent = "garmin-mcp/live-check"
	client, err := garmin.New(cfg.Garmin)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	end := time.Now().AddDate(0, 0, -*daysAgo)
	iso := func(t time.Time) string { return t.Format("2006-01-02") }

	failed := 0
	for _, c := range checks {
		if *only != "" && !strings.Contains(c.name, *only) {
			continue
		}
		get := func(days int) (any, error) {
			s, e := iso(end.AddDate(0, 0, -(days-1))), iso(end)
			var q garmin.Query
			if c.query != nil {
				q = c.query(s, e)
			}
			return client.GetAny(ctx, c.path(s, e), q)
		}
		v, err := get(7)
		if err != nil {
			failed++
			fmt.Printf("FAIL %-32s %s\n     %v\n", c.name, c.path("{start}", "{end}"), short(err))
			continue
		}
		fmt.Printf("ok   %-32s %s\n", c.name, c.path("{start}", "{end}"))
		fmt.Println(indent(shape(v, *depth), "     "))
		if *ranges && c.ranged {
			var line []string
			for _, days := range []int{28, 31, 32, 60, 92, 183, 366, 1100} {
				_, err := get(days)
				res := "ok"
				if err != nil {
					res = short(err)
				}
				line = append(line, fmt.Sprintf("%dd=%s", days, res))
				if err != nil {
					break
				}
				time.Sleep(300 * time.Millisecond)
			}
			fmt.Println("     ranges: " + strings.Join(line, ", "))
		}
		time.Sleep(300 * time.Millisecond)
	}
	if *only == "" || strings.Contains("activity detail", *only) {
		failed += activityChecks(ctx, client, *depth)
	}
	if failed > 0 {
		os.Exit(1)
	}
}

// activityChecks looks at the most recent activity: its details, its workouts and its
// original file (only the size and the names inside the ZIP are reported).
func activityChecks(ctx context.Context, client *garmin.Client, depth int) int {
	var list []map[string]any
	if err := client.Get(ctx, "/activitylist-service/activities/search/activities", garmin.Query{"start": 0, "limit": 1}, &list); err != nil || len(list) == 0 {
		fmt.Printf("skip activity detail: no activity to look at (%v)\n", err)
		return 0
	}
	id := fmt.Sprint(list[0]["activityId"])
	failed := 0
	for _, c := range []struct{ name, path string }{
		{"activity detail", "/activity-service/activity/" + id},
		{"activity workouts", "/activity-service/activity/" + id + "/workouts"},
		{"activity track", "/activity-service/activity/" + id + "/details?maxChartSize=10&maxPolylineSize=0"},
	} {
		path, query, _ := strings.Cut(c.path, "?")
		q := garmin.Query{}
		for _, pair := range strings.Split(query, "&") {
			if k, v, ok := strings.Cut(pair, "="); ok {
				q[k] = v
			}
		}
		v, err := client.GetAny(ctx, path, q)
		if err != nil {
			failed++
			fmt.Printf("FAIL %-32s %v\n", c.name, short(err))
			continue
		}
		fmt.Printf("ok   %-32s %s\n", c.name, strings.Replace(c.path, id, "{id}", 1))
		fmt.Println(indent(shape(v, depth), "     "))
	}
	f, err := client.Download(ctx, "/download-service/files/activity/"+id)
	if err != nil {
		fmt.Printf("FAIL %-32s %v\n", "activity download", short(err))
		return failed + 1
	}
	fmt.Printf("ok   %-32s /download-service/files/activity/{id}\n     %d bytes, content type %q, file name set: %t\n", "activity download", len(f.Data), f.ContentType, f.Filename != "")
	if zr, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data))); err == nil {
		for _, zf := range zr.File {
			fmt.Printf("     contains *%s (%d bytes)\n", filepath.Ext(zf.Name), zf.UncompressedSize64)
		}
	}
	return failed
}

func short(err error) string {
	var e *garmin.Error
	if errors.As(err, &e) {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return err.Error()
}

// shape describes a value without its contents.
func shape(v any, depth int) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case map[string]any:
		if depth == 0 {
			return fmt.Sprintf("{%d fields}", len(x))
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var lines []string
		for _, k := range keys {
			lines = append(lines, k+": "+shape(x[k], depth-1))
		}
		return "{\n" + indent(strings.Join(lines, "\n"), "  ") + "\n}"
	case []any:
		if len(x) == 0 {
			return "[] (empty)"
		}
		return fmt.Sprintf("[%d] of %s", len(x), shape(x[0], depth-1))
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "bool"
	}
	return fmt.Sprintf("%T", v)
}

func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}
