// Command gen-tool-docs writes docs/tools.md from the registered tools and
// prompts, so the reference can't drift from the code. With -check it fails
// when the committed file is out of date. With -manifest it prints the manifest
// of the MCP Bundle instead, and with -server-json the MCP Registry's listing
// (see manifest.go).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/garmin"
	"github.com/tomkp/garmin-mcp/internal/tools"
)

var toolsetInfo = map[string]string{
	"account":       "The connection to Garmin, the user's profile settings and heart rate zones, and a one-call overview of a day.",
	"activities":    "Recorded activities: runs, rides, swims, walks, strength sessions and the rest, with their summaries, splits, workouts and original files.",
	"health":        "Day-by-day health data: daily summaries, steps, stress, hydration, Body Battery, heart rate, HRV, blood oxygen, VO2 max and fitness age.",
	"sleep":         "Sleep: one night in detail, or a summary of each night in a range.",
	"body":          "Weight and body composition, weight goals and the food log.",
	"womens_health": "Menstrual cycle tracking. Sensitive; leave it out of `GARMIN_TOOLSETS` if you don't want it exposed.",
	"raw":           "A raw API escape hatch for Personal API endpoints the other tools don't cover. GET only, like the API itself. It is only enabled when listed by name in `GARMIN_TOOLSETS` (`all` leaves it out).",
}

type schema struct {
	Type        any                `json:"type"`
	Description string             `json:"description"`
	Enum        []any              `json:"enum"`
	Items       *schema            `json:"items"`
	Properties  map[string]*schema `json:"properties"`
	Required    []string           `json:"required"`
}

func typeOf(s *schema) string {
	if s == nil {
		return "any"
	}
	if len(s.Enum) > 0 {
		var parts []string
		for _, v := range s.Enum {
			b, _ := json.Marshal(v)
			parts = append(parts, "`"+string(b)+"`")
		}
		return strings.Join(parts, " | ")
	}
	switch t := s.Type.(type) {
	case string:
		if t == "array" {
			return typeOf(s.Items) + "[]"
		}
		return t
	case []any:
		var parts []string
		for _, x := range t {
			parts = append(parts, fmt.Sprint(x))
		}
		return strings.Join(parts, " | ")
	}
	return "any"
}

// rows renders arguments, required first, with the fields of nested objects (one level) as name.field rows.
func rows(prefix string, s *schema) []string {
	required := map[string]bool{}
	for _, r := range s.Required {
		required[r] = true
	}
	names := make([]string, 0, len(s.Properties))
	for n := range s.Properties {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if required[names[i]] != required[names[j]] {
			return required[names[i]]
		}
		return names[i] < names[j]
	})
	var out []string
	for _, n := range names {
		p := s.Properties[n]
		req := ""
		if required[n] {
			req = "yes"
		}
		out = append(out, fmt.Sprintf("| `%s%s` | %s | %s | %s |", prefix, n, cell(typeOf(p)), req, cell(p.Description)))
		if prefix != "" {
			continue
		}
		switch {
		case p.Items != nil && len(p.Items.Properties) > 0:
			out = append(out, rows(n+"[].", p.Items)...)
		case len(p.Properties) > 0:
			out = append(out, rows(n+".", p)...)
		}
	}
	return out
}

var spaces = regexp.MustCompile(`\s*\n\s*`)

func cell(s string) string { return spaces.ReplaceAllString(strings.ReplaceAll(s, "|", "\\|"), " ") }

func main() {
	check := flag.Bool("check", false, "fail if docs/tools.md is out of date instead of writing it")
	out := flag.String("o", "docs/tools.md", "output file")
	bundle := flag.String("manifest", "", "print the MCP Bundle's manifest.json for this `version` instead")
	registry := flag.String("server-json", "", "print the MCP Registry's server.json for this `version` instead; needs -sha256")
	sum := flag.String("sha256", "", "the SHA-256 of that version's garmin-mcp.mcpb, for -server-json")
	flag.Parse()
	if *registry != "" {
		if len(*sum) != 64 {
			log.Fatal("-server-json needs -sha256, the 64-character checksum of the release's garmin-mcp.mcpb")
		}
		_, _ = os.Stdout.Write(serverJSON(*registry, strings.ToLower(*sum)))
		return
	}

	// A client that is never used: listing tools doesn't touch Garmin.
	client, err := garmin.New(config.Garmin{APIURL: "https://invalid", Timeout: 1e9})
	if err != nil {
		log.Fatal(err)
	}
	registered := map[string]tools.Info{}
	opts := config.AllTools()
	opts.FilesDir = "/files" // so the tool that saves files is listed; nothing is written
	server := tools.NewServer(client, opts, registered)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		log.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "gen-tool-docs", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer session.Close()

	var all []*mcp.Tool
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			log.Fatal(err)
		}
		all = append(all, t)
	}
	var prompts []*mcp.Prompt
	for p, err := range session.Prompts(ctx, nil) {
		if err != nil {
			log.Fatal(err)
		}
		prompts = append(prompts, p)
	}
	if *bundle != "" {
		_, _ = os.Stdout.Write(manifest(*bundle, all, registered))
		return
	}
	saves := 0
	for _, t := range all {
		if registered[t.Name].SavesFiles {
			saves++
		}
	}

	var b strings.Builder
	w := func(lines ...string) {
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
	}
	w("# Tool reference", "",
		"<!-- Generated by `make docs` (go run ./cmd/gen-tool-docs) from the tool definitions. Do not edit by hand. -->", "",
		fmt.Sprintf("garmin-mcp has **%d tools** in **%d toolsets**. It also has **%d prompts**.", len(all), len(config.Toolsets), len(prompts)), "",
		fmt.Sprintf("Every tool only reads from Garmin: the Personal API has no way to change anything. %d tool saves a file on the server's machine (📥) and is only registered when `GARMIN_FILES_DIR` is set.", saves), "",
		"Every tool needs its toolset to be enabled in `GARMIN_TOOLSETS`, which enables every toolset except `raw` by default (list `raw` by name to add it).", "",
		"- **Dates** are `YYYY-MM-DD`, `today` or `yesterday`. One-day tools take `date` (default today). Range tools take `end_date` (default today) with `start_date` or `days` (default 7); ranges longer than Garmin accepts in one request are fetched in pieces and joined.",
		"- **Results** are Garmin's own JSON, with empty fields and account identifiers left out and long time series thinned to about 48 points. `fields` keeps only the dot paths you name; `raw: true` returns everything.",
		"- **Units** are Garmin's: metres, seconds, metres per second, grams, beats per minute.", "",
		"## Contents", "")
	for _, ts := range config.Toolsets {
		w(fmt.Sprintf("- [`%s`](#%s): %s", ts, ts, toolsetInfo[ts]))
	}
	w("- [Prompts](#prompts)", "")

	for _, ts := range config.Toolsets {
		w("## "+ts, "", toolsetInfo[ts], "", "| Tool | Summary |", "|---|---|")
		var inSet []*mcp.Tool
		for _, t := range all {
			if registered[t.Name].Toolset == ts {
				inSet = append(inSet, t)
			}
		}
		for _, t := range inSet {
			w(fmt.Sprintf("| [`%s`](#%s) | %s |", t.Name, t.Name, cell(t.Title)))
		}
		w("")
		for _, t := range inSet {
			w("### "+t.Name, "")
			if registered[t.Name].SavesFiles {
				w("📥 saves a file · needs `GARMIN_FILES_DIR`", "")
			}
			w(t.Description, "")
			raw, _ := json.Marshal(t.InputSchema)
			var s schema
			_ = json.Unmarshal(raw, &s)
			if len(s.Properties) == 0 {
				w("_No arguments._", "")
				continue
			}
			w("| Argument | Type | Required | Description |", "|---|---|---|---|")
			for _, row := range rows("", &s) {
				w(row)
			}
			w("")
		}
	}

	w("## Prompts", "", "Prompts are ready-made requests that tell the model which tools to call and what to report. In Claude Code they appear as slash commands, such as `/mcp__garmin__daily_briefing`.", "")
	for _, p := range prompts {
		w("### "+p.Name, "", p.Description, "")
		if len(p.Arguments) > 0 {
			w("| Argument | Required | Description |", "|---|---|---|")
			for _, a := range p.Arguments {
				req := ""
				if a.Required {
					req = "yes"
				}
				w(fmt.Sprintf("| `%s` | %s | %s |", a.Name, req, cell(a.Description)))
			}
			w("")
		}
	}

	text := regexp.MustCompile(`\n{3,}`).ReplaceAllString(b.String(), "\n\n")
	text = strings.TrimRight(text, "\n") + "\n"
	if *check {
		current, _ := os.ReadFile(*out)
		if string(current) != text {
			log.Fatalf("%s is out of date. Run `make docs` and commit the result.", *out)
		}
		fmt.Printf("%s is up to date.\n", *out)
		return
	}
	if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Wrote %s (%d tools, %d prompts).\n", *out, len(all), len(prompts))
}
