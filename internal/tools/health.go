package tools

import (
	"context"
	"fmt"
)

// How many days each range endpoint accepts in one request, measured against the live
// API with `go run ./cmd/live-check -ranges`, and how many days one tool call covers.
var (
	month28 = limits{chunk: 28, total: 366}  // steps and stress refuse 31 days
	month31 = limits{chunk: 31, total: 366}  // hydration and Body Battery refuse 32
	year    = limits{chunk: 366, total: 366} // accepted in one request
	years   = limits{chunk: 1100, total: 1100}
)

func registerHealth(c *Context) {
	addRange(c, Def{
		Toolset: "health", Name: "garmin_get_daily_summaries", Title: "Get daily summaries",
		Description: "One summary per day, each covering the whole day: movement (steps, distance, floors), calories (active, resting, total), heart rate (resting, minimum, maximum), stress (average, and time at rest, low, medium and high), Body Battery (highest, lowest, charged, drained), intensity minutes, respiration and SpO2. " +
			"The best single source for trends across days; use fields to keep only the parts you need over long ranges, such as calendarDate, heartRate.restingValue, stress.avgLevel, bodyBattery.maxValue and movement.steps.value (bodyBattery as a whole carries every event of the day and is large). Covers up to 366 days.",
	}, year, func(ctx context.Context, start, end string) (any, error) {
		var res struct {
			Data []any `json:"data"`
		}
		if err := c.Client.Get(ctx, "/usersummary-service/v2/dailysummaries", Q{"startDate": start, "endDate": end}, &res); err != nil {
			return nil, err
		}
		if res.Data == nil {
			return nil, nil
		}
		return res.Data, nil
	})

	addRange(c, Def{
		Toolset: "health", Name: "garmin_get_steps", Title: "Get daily steps",
		Description: "Steps for each day: total steps, the step goal and the distance covered (metres). Covers up to 366 days.",
	}, month28, func(ctx context.Context, start, end string) (any, error) {
		return c.Client.GetAny(ctx, fmt.Sprintf("/usersummary-service/stats/steps/daily/%s/%s", start, end), nil)
	})

	addRange(c, Def{
		Toolset: "health", Name: "garmin_get_stress", Title: "Get daily stress",
		Description: "Stress for each day: the overall stress level (0 to 100) and the seconds spent at rest and in low, medium and high stress. Covers up to 366 days.",
	}, month28, func(ctx context.Context, start, end string) (any, error) {
		return c.Client.GetAny(ctx, fmt.Sprintf("/usersummary-service/stats/stress/daily/%s/%s", start, end), nil)
	})

	addRange(c, Def{
		Toolset: "health", Name: "garmin_get_hydration", Title: "Get daily hydration",
		Description: "Hydration for each day the user logged it: how much they drank against their goal, and the sweat loss Garmin estimated from activities. Empty when hydration isn't tracked. Covers up to 366 days.",
		Empty:       "No hydration was logged on these days.",
	}, month31, func(ctx context.Context, start, end string) (any, error) {
		return c.Client.GetAny(ctx, fmt.Sprintf("/usersummary-service/stats/hydration/daily/%s/%s", start, end), nil)
	})

	add(c, Def{
		Toolset: "health", Name: "garmin_get_body_battery", Title: "Get Body Battery",
		Description: "Body Battery (Garmin's 0 to 100 estimate of energy reserves) for each day: how much was charged and drained, the highs and lows through the day as [timestamp, level] pairs, and the events that moved it, such as sleep, naps and activities, with their impact. Covers up to 366 days.",
	}, func(ctx context.Context, a struct {
		RangeArgs
		Chunks *int `json:"chunks,omitempty" jsonschema:"How many high and low pairs to return for each day (Garmin's default when left out)"`
		ShapeArgs
	}) (any, error) {
		if a.Chunks != nil && (*a.Chunks < 1 || *a.Chunks > 96) {
			return nil, fmt.Errorf("chunks must be between 1 and 96, got %d", *a.Chunks)
		}
		return c.ranged(ctx, a.RangeArgs, a.ShapeArgs, month31, func(ctx context.Context, start, end string) (any, error) {
			return c.Client.GetAny(ctx, "/wellness-service/wellness/bodyBattery/reports/daily", Q{"startDate": start, "endDate": end, "chunks": a.Chunks})
		})
	})

	addDay(c, Def{
		Toolset: "health", Name: "garmin_get_heart_rate", Title: "Get a day's heart rate",
		Description: "Heart rate through one day: resting, minimum and maximum heart rate, the 7-day average resting heart rate, and the readings as [timestamp, beats per minute] pairs (one every two minutes, thinned to about 48 unless raw: true). " +
			"For resting heart rate across many days, garmin_get_daily_summaries is cheaper.",
	}, true, func(ctx context.Context, date string) (any, error) {
		return c.Client.GetAny(ctx, "/wellness-service/wellness/dailyHeartRate", Q{"date": date})
	})

	addDay(c, Def{
		Toolset: "health", Name: "garmin_get_hrv", Title: "Get a night's HRV",
		Description: "Heart rate variability for the night before one day: last night's average and highest 5-minute HRV (milliseconds), the weekly average, the status (such as BALANCED, UNBALANCED or LOW) against the user's baseline, and the 5-minute readings through the night (thinned unless raw: true).",
	}, true, func(ctx context.Context, date string) (any, error) {
		return c.Client.GetAny(ctx, "/hrv-service/hrv/"+date, nil)
	})

	addRange(c, Def{
		Toolset: "health", Name: "garmin_get_hrv_summaries", Title: "Get nightly HRV summaries",
		Description: "The HRV summary for each night in a range: the night's average and highest 5-minute HRV, the weekly average, the baseline range and the status. Use it for HRV trends. Covers up to 366 days.",
	}, year, func(ctx context.Context, start, end string) (any, error) {
		var res struct {
			Summaries []any `json:"hrvSummaries"`
		}
		if err := c.Client.Get(ctx, fmt.Sprintf("/hrv-service/hrv/daily/%s/%s", start, end), nil, &res); err != nil {
			return nil, err
		}
		if res.Summaries == nil {
			return nil, nil
		}
		return res.Summaries, nil
	})

	addDay(c, Def{
		Toolset: "health", Name: "garmin_get_spo2", Title: "Get a day's blood oxygen",
		Description: "Blood oxygen saturation (SpO2, pulse ox) for one day: the average, lowest and latest readings, the average during sleep, the 7-day average, hourly averages, and altitude acclimation readings (thinned unless raw: true). Empty when the device doesn't measure it or it is switched off.",
	}, true, func(ctx context.Context, date string) (any, error) {
		return c.Client.GetAny(ctx, "/wellness-service/wellness/daily/spo2acclimation/"+date, nil)
	})

	add(c, Def{
		Toolset: "health", Name: "garmin_get_vo2_max", Title: "Get VO2 max",
		Description: "VO2 max estimates (ml/kg/min) on the days Garmin updated them, for running and walking (generic) and for cycling. Days without a new estimate are left out, so ask for a few weeks to be sure of finding one. Defaults to the last 30 days; covers up to 366 days.",
	}, func(ctx context.Context, a struct {
		MonthArgs
		Sport []string `json:"sport,omitempty" jsonschema:"Only these sports, as Garmin names them (for example running or cycling)"`
		ShapeArgs
	}) (any, error) {
		return c.ranged(ctx, a.rangeArgs(), a.ShapeArgs, year, func(ctx context.Context, start, end string) (any, error) {
			return c.Client.GetAny(ctx, fmt.Sprintf("/metrics-service/metrics/maxmet/daily/%s/%s", start, end), Q{"sport": a.Sport})
		})
	})

	addDay(c, Def{
		Toolset: "health", Name: "garmin_get_fitness_age", Title: "Get fitness age",
		Description: "Garmin's fitness age on one day against the user's actual age, the previous value, and what it is worked out from: BMI, resting heart rate, and how many days and minutes a week of vigorous activity.",
	}, false, func(ctx context.Context, date string) (any, error) {
		return c.Client.GetAny(ctx, "/fitnessage-service/fitnessage/v2/"+date, nil)
	})

	addRange(c, Def{
		Toolset: "health", Name: "garmin_get_wellness_activity_summaries", Title: "Get wellness activity summaries",
		Description: "Health activities logged in a range of days, such as breathwork, meditation and health snapshots, as opposed to recorded sports activities" + c.ifTool("garmin_list_activities", " (see garmin_list_activities for those)") + ". Empty when there are none. Covers up to 1100 days.",
		Empty:       "No health activities (breathwork, meditation, health snapshots) were logged on these days.",
	}, years, func(ctx context.Context, start, end string) (any, error) {
		return c.Client.GetAny(ctx, fmt.Sprintf("/wellnessactivity-service/activity/summary/range/%s/%s", start, end), nil)
	})
}

func registerSleep(c *Context) {
	addDay(c, Def{
		Toolset: "sleep", Name: "garmin_get_sleep", Title: "Get a night's sleep",
		Description: "The night's sleep that ended on one day: total sleep and time in deep, light, REM and awake (seconds), when the user fell asleep and woke (local and GMT), times woken, naps, average heart rate, stress, respiration and SpO2 during sleep, the sleep score with its parts and Garmin's feedback, and how much sleep Garmin says was needed that night and the next.",
	}, true, func(ctx context.Context, date string) (any, error) {
		v, err := c.Client.GetAny(ctx, "/sleep-service/sleep/dailySleep", Q{"date": date})
		// A night with nothing recorded comes back as a shell without a date.
		if night, ok := v.(map[string]any); ok && night["calendarDate"] == nil && night["sleepTimeSeconds"] == nil {
			return nil, err
		}
		return v, err
	})

	addRange(c, Def{
		Toolset: "sleep", Name: "garmin_get_sleep_summaries", Title: "Get nightly sleep summaries",
		Description: "A summary of each night's sleep in a range, with the same fields as garmin_get_sleep. Each night is large, so over more than a week or two pass fields to keep what you need, such as calendarDate, sleepTimeSeconds, deepSleepSeconds, remSleepSeconds, sleepScores.overall and avgSleepStress. Covers up to 366 days.",
	}, month28, func(ctx context.Context, start, end string) (any, error) {
		return c.Client.GetAny(ctx, "/sleep-service/sleep/dailySleepSummariesByDate", Q{"startDate": start, "endDate": end})
	})
}

func registerBody(c *Context) {
	add(c, Def{
		Toolset: "body", Name: "garmin_get_weight", Title: "Get weight measurements",
		Description: "Weigh-ins in a range of days, from a Garmin scale or entered by hand: weight (grams), BMI, and body fat, body water, bone and muscle mass where the scale measures them, each day's measurements, and the average over the range. Defaults to the last 30 days; covers up to 1100 days.",
	}, func(ctx context.Context, a monthIn) (any, error) {
		weighIns, previous := 0, false
		out, err := c.ranged(ctx, a.rangeArgs(), a.ShapeArgs, years, func(ctx context.Context, start, end string) (any, error) {
			v, err := c.Client.GetAny(ctx, fmt.Sprintf("/weight-service/weight/range/%s/%s", start, end), Q{"includeAll": "true"})
			if res, ok := v.(map[string]any); ok {
				days, _ := res["dailyWeightSummaries"].([]any)
				weighIns += len(days)
				previous = previous || res["previousDateWeight"] != nil
			}
			return v, err
		})
		// Garmin still answers a range without weigh-ins, with the one before it and an
		// empty average, which reads like a result.
		if obj, ok := out.(Obj); ok && err == nil && weighIns == 0 && obj["note"] == nil {
			obj["note"] = "There are no weigh-ins in these days."
			if previous {
				obj["note"] = "There are no weigh-ins in these days. previousDateWeight is the last one before them, not a measurement from this range."
			}
		}
		return out, err
	})

	add(c, Def{
		Toolset: "body", Name: "garmin_get_weight_goals", Title: "Get weight goals",
		Description: "The weight goals that were in effect during a range of days. Empty when the user has set none. Defaults to the last 30 days; covers up to 1100 days.",
		Empty:       "No weight goal was in effect on these days.",
	}, func(ctx context.Context, a monthIn) (any, error) {
		return c.ranged(ctx, a.rangeArgs(), a.ShapeArgs, years, func(ctx context.Context, start, end string) (any, error) {
			return c.Client.GetAny(ctx, fmt.Sprintf("/goal-service/goal/user/effective/weightgoal/%s/%s", start, end), nil)
		})
	})

	addDay(c, Def{
		Toolset: "body", Name: "garmin_get_food_log", Title: "Get a day's food log",
		Description: "What the user logged eating on one day in Garmin Connect's nutrition tracking: each meal's totals and the foods with their serving sizes. Empty lists when nothing was logged.",
	}, false, func(ctx context.Context, date string) (any, error) {
		return c.Client.GetAny(ctx, "/nutrition-service/food/logs/"+date, nil)
	})
}

func registerWomensHealth(c *Context) {
	addDay(c, Def{
		Toolset: "womens_health", Name: "garmin_get_menstrual_cycle_summary", Title: "Get menstrual cycle summary",
		Description: "The menstrual cycle that one day falls in, from Garmin's women's health tracking: when the cycle and period started, their lengths, the phase and day of the cycle, and predictions. Empty when cycle tracking isn't set up. This is sensitive: only fetch it when the user asks about their cycle.",
	}, false, func(ctx context.Context, date string) (any, error) {
		return c.Client.GetAny(ctx, "/periodichealth-service/menstrualcycle/summary/"+date, nil)
	})

	addDay(c, Def{
		Toolset: "womens_health", Name: "garmin_get_menstrual_cycle_day", Title: "Get a day in the menstrual cycle",
		Description: "The detail for one day of the menstrual cycle: the cycle summary, and what the user logged that day, such as flow, symptoms and moods. Empty when cycle tracking isn't set up. This is sensitive: only fetch it when the user asks about their cycle.",
	}, false, func(ctx context.Context, date string) (any, error) {
		return c.Client.GetAny(ctx, "/periodichealth-service/menstrualcycle/dayview/"+date, Q{"todayDate": c.today().Format(isoDate)})
	})
}
