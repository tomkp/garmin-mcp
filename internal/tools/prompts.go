package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type prompt struct {
	name, title, description string
	args                     []*mcp.PromptArgument
	// needs lists the tools the prompt tells the model to call. A prompt is only
	// registered when all of them are.
	needs []string
	text  func(args map[string]string) string
}

func or(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

const promptRules = `Use my preferred units (garmin_get_profile says whether I use metric or statute), give durations as hours and minutes and paces per kilometre or mile, and say which dates you looked at. Describe what the data shows; don't diagnose.`

var prompts = []prompt{
	{
		name: "daily_briefing", title: "Daily briefing",
		description: "A short morning briefing: how you slept, how recovered you are, what you did yesterday and what today is good for.",
		args:        []*mcp.PromptArgument{{Name: "date", Description: "The day to brief on, as YYYY-MM-DD (default today)"}},
		needs:       []string{"garmin_get_overview", "garmin_get_profile"},
		text: func(a map[string]string) string {
			return fmt.Sprintf(`Give me a briefing for %s from my Garmin data.

1. garmin_get_overview (date: %s): the daily summary, last night's sleep, overnight HRV and the last week's activities.
2. garmin_get_overview for the day before, to compare.

Report: a one-line verdict on how ready I am, then sleep (duration, score, anything unusual), recovery (HRV status against its weekly average, resting heart rate, Body Battery on waking, stress), what I did yesterday, and a suggestion for today (push, steady or rest) with the reason. Keep it to a few short paragraphs.

%s`, or(a["date"], "today"), or(a["date"], "today"), promptRules)
		},
	},
	{
		name: "weekly_training_review", title: "Weekly training review",
		description: "A review of recent training: volume and intensity by sport, how each week compares, the standout sessions and how well recovery kept up.",
		args:        []*mcp.PromptArgument{{Name: "weeks", Description: "How many weeks to review (default 4)"}},
		needs:       []string{"garmin_list_activities", "garmin_get_daily_summaries", "garmin_get_hrv_summaries", "garmin_get_profile"},
		text: func(a map[string]string) string {
			weeks := or(a["weeks"], "4")
			return fmt.Sprintf(`Review my training over the last %s weeks from my Garmin data.

1. garmin_list_activities with start_date %s weeks before today (limit 100; follow next_start if there are more).
2. garmin_get_daily_summaries for the same days with fields calendarDate, heartRate.restingValue, stress.avgLevel, bodyBattery.maxValue, bodyBattery.minValue, intensityMinutes.
3. garmin_get_hrv_summaries for the same days.
4. garmin_get_vo2_max for the same days, if it is available.

Report, week by week (weeks start on the day my profile says): sessions, time, distance and elevation by sport, the split between easy and hard (time in heart rate zones, training effect), and the standout sessions. Then the trend across the weeks: is the load building, steady or dropping, and did resting heart rate, HRV and Body Battery keep up with it? Finish with two or three specific suggestions for next week.

%s`, weeks, weeks, promptRules)
		},
	},
	{
		name: "sleep_review", title: "Sleep review",
		description: "How you've been sleeping: duration, consistency, sleep stages and scores, and what seems to go with the good and bad nights.",
		args:        []*mcp.PromptArgument{{Name: "days", Description: "How many nights to review (default 14)"}},
		needs:       []string{"garmin_get_sleep_summaries", "garmin_get_daily_summaries", "garmin_list_activities"},
		text: func(a map[string]string) string {
			days := or(a["days"], "14")
			return fmt.Sprintf(`Review my sleep over the last %s nights from my Garmin data.

1. garmin_get_sleep_summaries (days: %s) with fields calendarDate, sleepTimeSeconds, deepSleepSeconds, lightSleepSeconds, remSleepSeconds, awakeSleepSeconds, awakeCount, sleepStartTimestampLocal, sleepEndTimestampLocal, avgSleepStress, avgHeartRate, sleepScores.overall, sleepNeed.actual.
2. garmin_get_daily_summaries (days: %s) with fields calendarDate, stress.avgLevel, intensityMinutes, bodyBattery.maxValue, bodyBattery.minValue.
3. garmin_list_activities over the same days, to see which nights followed training.

Report: average sleep against what Garmin says I needed, how regular my bedtime and wake time are, the balance of deep, light and REM sleep, the best and worst nights and what they had in common (training, stress, late nights), and two or three changes worth trying.

%s`, days, days, days, promptRules)
		},
	},
	{
		name: "recovery_check", title: "Recovery check",
		description: "Whether you're recovered enough to train hard today, from sleep, HRV, resting heart rate, stress, Body Battery and recent training.",
		needs:       []string{"garmin_get_overview", "garmin_get_hrv_summaries", "garmin_get_daily_summaries"},
		text: func(map[string]string) string {
			return `Am I recovered enough to train hard today? Check my Garmin data.

1. garmin_get_overview: today's summary, last night's sleep, overnight HRV and the last week's activities.
2. garmin_get_hrv_summaries (days: 14): is last night's HRV inside my baseline, and which way is it heading?
3. garmin_get_daily_summaries (days: 14) with fields calendarDate, heartRate.restingValue, stress.avgLevel, bodyBattery.maxValue, bodyBattery.minValue: is my resting heart rate above its usual level?

Answer with a clear verdict first (go hard, keep it easy, or rest), then the evidence for and against in a few bullet points, and what would change your mind.

` + promptRules
		},
	},
	{
		name: "analyse_activity", title: "Analyse an activity",
		description: "A close look at one activity: pacing, heart rate, effort and how it compares with similar recent sessions.",
		args:        []*mcp.PromptArgument{{Name: "activity", Description: "Which activity: an ID, a name, or a description such as \"yesterday's run\" (default: the most recent)"}},
		needs:       []string{"garmin_list_activities", "garmin_get_activity", "garmin_get_activity_track", "garmin_get_heart_rate_zones"},
		text: func(a map[string]string) string {
			return fmt.Sprintf(`Analyse this activity from my Garmin data: %s.

1. garmin_list_activities to find it (and note its type).
2. garmin_get_activity for its summary.
3. garmin_get_activity_track for how it unfolded: work out the pace and average heart rate of each kilometre (or each quarter, for a long one) from sumDistance, sumDuration and directHeartRate.
4. garmin_get_heart_rate_zones to interpret the heart rate.
5. garmin_list_activities with the same activity_type over the 8 weeks before it, to compare with similar sessions.

Report: what the session was, how the pacing and heart rate went from start to finish, how hard it was (training effect, time in zones), how it compares with my recent similar sessions, and one thing that went well and one to work on.

%s`, or(a["activity"], "my most recent activity"), promptRules)
		},
	},
}

// registerPrompts adds the prompts whose tools are all registered.
func registerPrompts(s *mcp.Server, available map[string]bool) {
	for _, p := range prompts {
		usable := true
		for _, tool := range p.needs {
			usable = usable && available[tool]
		}
		if !usable {
			continue
		}
		s.AddPrompt(&mcp.Prompt{Name: p.name, Title: p.title, Description: p.description, Arguments: p.args}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{
				Description: p.description,
				Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: p.text(req.Params.Arguments)}}},
			}, nil
		})
	}
}
