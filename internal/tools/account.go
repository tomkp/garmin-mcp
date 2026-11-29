package tools

import (
	"context"
	"sync"
)

// unitsHelp is the server instructions' explanation of Garmin's units.
const unitsHelp = "Garmin's units: distances and elevations in metres, durations in seconds (fields ending InMillis or InMilliseconds are milliseconds), speeds in metres per second, weights in grams, heart rate in beats per minute, HRV in milliseconds. " +
	"Timestamps are ISO strings (inside a time series, and with raw: true, numbers counting milliseconds since 1970); fields ending Local are in the user's own time zone and fields ending GMT are UTC. Convert to the user's preferred units (garmin_get_profile says whether they use metric or statute) when you report. "

// dayIn and rangeIn are the arguments of the plain one-day and several-day tools.
type dayIn struct {
	DayArgs
	ShapeArgs
}

type rangeIn struct {
	RangeArgs
	ShapeArgs
}

type monthIn struct {
	MonthArgs
	ShapeArgs
}

// addDay registers a tool that reports on one day. series thins long time series.
func addDay(c *Context, d Def, series bool, fetch func(ctx context.Context, date string) (any, error)) {
	add(c, d, func(ctx context.Context, a dayIn) (any, error) {
		date, err := c.one(a.DayArgs)
		if err != nil {
			return nil, err
		}
		data, err := fetch(ctx, date)
		if err != nil {
			return nil, err
		}
		return a.shape(Obj{"date": date}, data, series), nil
	})
}

// addRange registers a tool that reports on a range of days.
func addRange(c *Context, d Def, lim limits, fetch func(ctx context.Context, start, end string) (any, error)) {
	add(c, d, func(ctx context.Context, a rangeIn) (any, error) {
		return c.ranged(ctx, a.RangeArgs, a.ShapeArgs, lim, fetch)
	})
}

// ranged fetches a range in pieces and shapes the result.
func (c *Context) ranged(ctx context.Context, r RangeArgs, s ShapeArgs, lim limits, fetch func(ctx context.Context, start, end string) (any, error)) (any, error) {
	start, end, err := c.span(r, lim.total)
	if err != nil {
		return nil, err
	}
	data, err := fetchRange(ctx, start, end, lim.chunk, fetch)
	if err != nil {
		return nil, err
	}
	out := Obj{"start_date": start.Format(isoDate), "end_date": end.Format(isoDate), "days": daysBetween(start, end)}
	if list, ok := data.([]any); ok {
		out["count"] = len(list)
	}
	return s.shape(out, data, false), nil
}

// sleepOverview is what the overview keeps of a night's sleep.
var sleepOverview = []string{
	"calendarDate", "sleepTimeSeconds", "deepSleepSeconds", "lightSleepSeconds", "remSleepSeconds", "awakeSleepSeconds",
	"napTimeSeconds", "awakeCount", "sleepStartTimestampLocal", "sleepEndTimestampLocal", "avgHeartRate", "avgSleepStress",
	"averageRespirationValue", "averageSpO2Value", "sleepScores.overall", "sleepScoreFeedback",
	"sleepNeed.actual", "sleepNeed.baseline", "sleepNeed.feedback",
}

func registerAccount(c *Context) {
	add(c, Def{
		Toolset: "account", Name: "garmin_get_auth_status", Title: "Check the Garmin connection",
		Description: "Whether a Garmin Personal API key is configured, where it comes from, and whether a token is held and when it expires. Never shows the key or the token. Use it when another tool reports a problem with the key. Also gives the server's version and, when a newer one has been released, update_available with how to get it: pass that on to the user.",
	}, func(ctx context.Context, _ NoArgs) (any, error) {
		status := c.Client.Auth.Status()
		status["version"] = Version
		if c.Tools.UpdateNotice != nil {
			if notice := c.Tools.UpdateNotice(); notice != "" {
				status["update_available"] = notice
			}
		}
		return status, nil
	})

	add(c, Def{
		Toolset: "account", Name: "garmin_get_overview", Title: "Daily overview",
		Description: "A snapshot of one day in a single call: the daily summary (steps and distance, calories, resting and average heart rate, stress, Body Battery, intensity minutes, respiration, SpO2), last night's sleep, the overnight HRV summary and the activities of the last 7 days. " +
			"Start here for questions like \"how am I doing today?\" or \"am I recovered?\". A part Garmin has nothing for is left out, and a part that fails is listed under errors." +
			c.ifTool("garmin_get_sleep", " For more detail use garmin_get_sleep") + c.ifTool("garmin_get_hrv", ", garmin_get_hrv") + c.ifTool("garmin_list_activities", " and garmin_list_activities") + ".",
	}, func(ctx context.Context, a DayArgs) (any, error) {
		day, err := c.day("date", a.Date, c.today())
		if err != nil {
			return nil, err
		}
		date := day.Format(isoDate)
		weekAgo := day.AddDate(0, 0, -6).Format(isoDate)

		out := Obj{"date": date}
		errs := Obj{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		part := func(name string, fetch func() (any, error)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				v, err := fetch()
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					errs[name] = err.Error()
				case !isEmpty(v):
					out[name] = v
				}
			}()
		}
		part("daily_summary", func() (any, error) {
			var res struct {
				Data []any `json:"data"`
			}
			if err := c.Client.Get(ctx, "/usersummary-service/v2/dailysummaries", Q{"startDate": date, "endDate": date}, &res); err != nil || len(res.Data) == 0 {
				return nil, err
			}
			return tidy(res.Data[0]), nil
		})
		part("sleep", func() (any, error) {
			v, err := c.Client.GetAny(ctx, "/sleep-service/sleep/dailySleep", Q{"date": date})
			if err != nil {
				return nil, err
			}
			picked, _ := selectFields(tidy(v), sleepOverview)
			return picked, nil
		})
		part("hrv", func() (any, error) {
			var res struct {
				Summary any `json:"hrvSummary"`
			}
			if err := c.Client.Get(ctx, "/hrv-service/hrv/"+date, nil, &res); err != nil {
				return nil, err
			}
			return tidy(res.Summary), nil
		})
		part("recent_activities", func() (any, error) {
			var list []any
			if err := c.Client.Get(ctx, "/activitylist-service/activities/search/activities", Q{"start": 0, "limit": 20, "startDate": weekAgo, "endDate": date}, &list); err != nil {
				return nil, err
			}
			return summariseActivities(list), nil
		})
		wg.Wait()
		if len(errs) > 0 {
			out["errors"] = errs
		}
		if len(out) == 1 {
			out["note"] = "Garmin has no data for this day. The device may not have synced yet."
		}
		return out, nil
	})

	add(c, Def{
		Toolset: "account", Name: "garmin_get_profile", Title: "Get profile settings",
		Description: "The user's Garmin Connect settings: display name, time zone, measurement system (metric or statute), first day of the week, and the formats they see dates, times, heart rate and power in. Use it to report in the units the user prefers.",
	}, func(ctx context.Context, a ShapeArgs) (any, error) {
		v, err := c.Client.GetAny(ctx, "/userprofile-service/userprofile/settings", nil)
		if err != nil {
			return nil, err
		}
		return a.shape(Obj{}, v, false), nil
	})

	add(c, Def{
		Toolset: "account", Name: "garmin_get_heart_rate_zones", Title: "Get heart rate zones",
		Description: "The user's heart rate zones for each sport: where each of the five zones starts (in beats per minute), and the maximum, resting and lactate threshold heart rates they are worked out from. Use it to interpret time in zones for an activity.",
	}, func(ctx context.Context, a ShapeArgs) (any, error) {
		v, err := c.Client.GetAny(ctx, "/biometric-service/heartRateZones/v2", nil)
		if err != nil {
			return nil, err
		}
		return a.shape(Obj{}, v, false), nil
	})
}
