package main

import (
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/tools"
)

type object = map[string]any

const repo = "https://github.com/tomkp/garmin-mcp"

// manifest is the manifest.json of the MCP Bundle (.mcpb) that Claude Desktop installs:
// https://github.com/modelcontextprotocol/mcpb/blob/main/MANIFEST.md. It is generated so
// the version and the list of tools can't drift from the code. The bundle holds a
// universal macOS binary and a Windows one in server/ (see `make bundle`).
//
// Settings the user leaves empty reach the server as the literal ${user_config.name},
// which config.Load treats as unset.
func manifest(version string, all []*mcp.Tool, registered map[string]tools.Info) []byte {
	var listed []object
	for _, t := range all {
		// Opt-in toolsets aren't on unless the user names them, so they aren't advertised.
		if !config.OptInToolsets[registered[t.Name].Toolset] {
			listed = append(listed, object{"name": t.Name, "description": t.Title})
		}
	}
	m := object{
		"manifest_version": "0.3",
		"name":             "garmin-mcp",
		"display_name":     "Garmin Connect",
		"version":          version,
		"description":      "Read your own Garmin Connect data: activities, sleep, HRV, heart rate, stress, Body Battery, VO2 max, weight and more.",
		"long_description": "Ask about your training and health in plain English. The server reads your own data through Garmin's official Personal API, with a key you create in Garmin Connect and can delete at any time. It never sees your Garmin password, and it is read-only: nothing here can change anything in your account.\n\n" +
			"To get a key, sign in to Garmin Connect, open Settings → Personal API key (https://connect.garmin.com/app/settings/personalApiToken), choose Create Key and copy it. Keys expire after a year at most; paste a new one here when Garmin emails you.\n\n" +
			"An independent community project, not affiliated with or endorsed by Garmin.",
		"author":        object{"name": "tomkp", "url": "https://github.com/tomkp"},
		"repository":    object{"type": "git", "url": repo},
		"homepage":      repo,
		"documentation": repo + "#readme",
		"support":       repo + "/issues",
		"license":       "MIT",
		"icon":          "icon.png",
		"keywords":      []string{"garmin", "garmin connect", "fitness", "health", "running", "cycling", "sleep", "hrv"},
		// The data comes from Garmin and goes nowhere but the assistant that asked for it.
		"privacy_policies": []string{"https://www.garmin.com/en-US/privacy/connect/policy/"},
		"server": object{
			"type":        "binary",
			"entry_point": "server/garmin-mcp",
			"mcp_config": object{
				"command": "${__dirname}/server/garmin-mcp",
				"args":    []string{},
				"env": object{
					"GARMIN_PERSONAL_API_KEY": "${user_config.api_key}",
					"GARMIN_TOOLSETS":         "${user_config.toolsets}",
					"GARMIN_FILES_DIR":        "${user_config.files_dir}",
				},
				"platform_overrides": object{
					"win32": object{"command": "${__dirname}/server/garmin-mcp.exe"},
				},
			},
		},
		"compatibility": object{"platforms": []string{"darwin", "win32"}},
		"user_config": object{
			"api_key": object{
				"type":        "string",
				"title":       "Garmin Personal API key",
				"description": "Create one in Garmin Connect under Settings → Personal API key: https://connect.garmin.com/app/settings/personalApiToken",
				"sensitive":   true,
				"required":    true,
			},
			"toolsets": object{
				"type":        "string",
				"title":       "Toolsets",
				"description": "Which groups of tools to offer, separated by commas: account, activities, health, sleep, body, womens_health. Leave empty for all of them.",
				"required":    false,
			},
			"files_dir": object{
				"type":        "directory",
				"title":       "Folder for downloaded activities",
				"description": "Where an activity's original FIT file may be saved. Leave empty and the server saves no files.",
				"required":    false,
			},
		},
		"tools":             listed,
		"prompts_generated": true,
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

// registryDescription is what the MCP Registry lists the server as. It allows 100 characters.
const registryDescription = "Read your own Garmin Connect data (activities, sleep, HRV and more) via the official Personal API"

// serverJSON is the server.json published to the MCP Registry
// (https://registry.modelcontextprotocol.io), which is where clients and directories
// look servers up. It points at a release's MCP Bundle; sha256 is that file's checksum,
// which clients check before installing it.
func serverJSON(version, sha256 string) []byte {
	m := object{
		"$schema":     "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
		"name":        "io.github.tomkp/garmin-mcp",
		"title":       "Garmin Connect",
		"description": registryDescription,
		"version":     version,
		"repository":  object{"url": repo, "source": "github"},
		"icons": []object{{
			"src":      "https://raw.githubusercontent.com/tomkp/garmin-mcp/main/packaging/icon.png",
			"mimeType": "image/png",
			"sizes":    []string{"512x512"},
		}},
		"packages": []object{{
			"registryType": "mcpb",
			"identifier":   repo + "/releases/download/v" + version + "/garmin-mcp.mcpb",
			"fileSha256":   sha256,
			"transport":    object{"type": "stdio"},
			"environmentVariables": []object{
				{
					"name":        "GARMIN_PERSONAL_API_KEY",
					"description": "Your Personal API key, from Garmin Connect under Settings → Personal API key",
					"isRequired":  true,
					"isSecret":    true,
				},
				{
					"name":        "GARMIN_TOOLSETS",
					"description": "Toolsets to offer, separated by commas: account, activities, health, sleep, body, womens_health, raw. The default is all but raw.",
				},
				{
					"name":        "GARMIN_FILES_DIR",
					"description": "A folder where an activity's original FIT file may be saved. Unset, the server saves no files.",
					"format":      "filepath",
				},
			},
		}},
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}
