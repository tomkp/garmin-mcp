#!/usr/bin/env python3
"""Renders the example conversations on the website and in the README (`make shots`).

They are drawn, not captured: a screenshot of a real conversation would publish someone's
health data. Every figure below is made up. Each conversation is laid out as a small HTML
page, photographed with headless Chrome and trimmed to its frame. Needs Chrome and Pillow.
"""
import html
import pathlib
import subprocess
import sys
import tempfile

from PIL import Image

CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
OUT = pathlib.Path(__file__).resolve().parents[2] / "site" / "shots"

STYLE = """
* { box-sizing: border-box; }
html, body { margin: 0; background: transparent; }
body { padding: 24px; font: 17px/1.55 system-ui, -apple-system, "Segoe UI", Helvetica, Arial, sans-serif; color: #1d1c19; }
.frame { width: 860px; background: #fdfbf6; border: 1px solid #d8d1c2; border-radius: 14px; padding: 34px 40px 38px; box-shadow: 0 10px 30px rgba(40, 34, 20, 0.10); }
.asked { margin: 0 0 22px auto; width: fit-content; max-width: 78%; background: #ece6d8; border-radius: 16px; padding: 11px 18px; }
.used { display: flex; align-items: center; gap: 9px; color: #66625a; font-size: 14.5px; margin: 0 0 16px; }
.used img { width: 20px; height: 20px; border-radius: 5px; }
.used code { font: 13px ui-monospace, "SF Mono", Menlo, monospace; }
p { margin: 0 0 13px; }
p:last-child { margin-bottom: 0; }
ul { margin: 0 0 13px; padding-left: 22px; }
li { margin-bottom: 6px; }
table { border-collapse: collapse; margin: 4px 0 16px; width: 100%; font-variant-numeric: tabular-nums; }
th { text-align: left; font-weight: 600; font-size: 14.5px; color: #66625a; border-bottom: 1px solid #d8d1c2; padding: 7px 14px 7px 0; }
td { border-bottom: 1px solid #e7e1d3; padding: 8px 14px 8px 0; }
tr:last-child td { border-bottom: 0; }
.num { text-align: right; padding-right: 0; }
th.num { text-align: right; }
"""

SHOTS = {
    "sleep": {
        "asked": "How did I sleep last night?",
        "tools": "garmin_get_sleep · garmin_get_hrv",
        "answer": """
<p>Pretty well. Your sleep score was <strong>81 (Good)</strong>.</p>
<ul>
  <li><strong>Timing:</strong> asleep at 23:12, up at 06:58, for <strong>7h 21m</strong> of actual sleep. Garmin estimated you needed 7h 40m, so you were a little short.</li>
  <li><strong>Stages:</strong> 1h 34m REM, 1h 08m deep, 4h 39m light and 25 minutes awake.</li>
  <li><strong>Body:</strong> average heart rate 52, respiration 13 breaths a minute, blood oxygen 96%.</li>
</ul>
<p>Your overnight HRV averaged <strong>58 ms</strong>, inside your usual 54–68 range, so Garmin's status is Balanced.</p>
<p>Compared with the week, that is your second-best night. Tuesday (score 64, 5h 50m) was the one that stands out.</p>
""",
    },
    "training": {
        "asked": "Summarise my training by week this month.",
        "tools": "garmin_list_activities",
        "answer": """
<p>Four weeks, 19 activities, and a steady build until last week:</p>
<table>
  <tr><th>Week from</th><th class="num">Sessions</th><th class="num">Time</th><th class="num">Running</th><th class="num">Cycling</th></tr>
  <tr><td>2 March</td><td class="num">4</td><td class="num">4h 35m</td><td class="num">31 km</td><td class="num">42 km</td></tr>
  <tr><td>9 March</td><td class="num">5</td><td class="num">5h 50m</td><td class="num">38 km</td><td class="num">61 km</td></tr>
  <tr><td>16 March</td><td class="num">6</td><td class="num">6h 40m</td><td class="num">44 km</td><td class="num">58 km</td></tr>
  <tr><td>23 March</td><td class="num">4</td><td class="num">3h 55m</td><td class="num">24 km</td><td class="num">35 km</td></tr>
</table>
<p>Running distance rose about 20% a week for three weeks, which is on the quick side, and then dropped by nearly half. If last week was a planned easy week, that's a sensible shape. If it wasn't, it's worth asking what got in the way.</p>
""",
    },
    "pacing": {
        "asked": "Did I go out too fast on Sunday?",
        "tools": "garmin_list_activities · garmin_get_activity_track",
        "answer": """
<p>Yes, a little. Sunday's half marathon, 1:47:54, in quarters:</p>
<table>
  <tr><th>Distance</th><th class="num">Pace</th><th class="num">Heart rate</th></tr>
  <tr><td>0–5 km</td><td class="num">4:52 /km</td><td class="num">158</td></tr>
  <tr><td>5–10 km</td><td class="num">5:01 /km</td><td class="num">164</td></tr>
  <tr><td>10–15 km</td><td class="num">5:09 /km</td><td class="num">168</td></tr>
  <tr><td>15–21.1 km</td><td class="num">5:22 /km</td><td class="num">171</td></tr>
</table>
<p>You slowed by 30 seconds a kilometre from the first quarter to the last while your heart rate kept climbing, which is the usual sign of starting above what you could hold. The course doesn't explain it: the second half was slightly downhill.</p>
<p>Starting at about 5:00 /km would probably have got you home in a similar time, and more comfortably.</p>
""",
    },
}


def render(name, shot, icon):
    page = f"""<!doctype html><meta charset="utf-8"><style>{STYLE}</style>
<div class="frame">
  <p class="asked">{html.escape(shot["asked"])}</p>
  <p class="used"><img src="{icon}" alt=""> Used Garmin Connect <code>{html.escape(shot["tools"])}</code></p>
  {shot["answer"]}
</div>"""
    with tempfile.TemporaryDirectory() as tmp:
        src, raw = pathlib.Path(tmp, "shot.html"), pathlib.Path(tmp, "shot.png")
        src.write_text(page, encoding="utf-8")
        subprocess.run(
            [CHROME, "--headless=new", "--disable-gpu", "--hide-scrollbars", f"--user-data-dir={tmp}/profile",
             "--force-device-scale-factor=2", "--default-background-color=00000000", "--window-size=960,1400",
             f"--screenshot={raw}", src.as_uri()],
            check=True, capture_output=True)
        image = Image.open(raw)
        image = image.crop(image.getbbox())
        image.save(OUT / f"{name}.png", optimize=True)
        print(f"{name}.png", image.size)


if __name__ == "__main__":
    OUT.mkdir(parents=True, exist_ok=True)
    icon = (pathlib.Path(__file__).resolve().parents[1] / "icon.svg").as_uri()
    for name in sys.argv[1:] or SHOTS:
        render(name, SHOTS[name], icon)
