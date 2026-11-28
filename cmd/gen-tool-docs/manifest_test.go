package main

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomkp/garmin-mcp/internal/tools"
)

func TestManifest(t *testing.T) {
	all := []*mcp.Tool{{Name: "garmin_get_sleep", Title: "A night's sleep"}, {Name: "garmin_api_get", Title: "Any endpoint"}}
	registered := map[string]tools.Info{"garmin_get_sleep": {Toolset: "sleep"}, "garmin_api_get": {Toolset: "raw"}}
	var m struct {
		Version string
		Server  struct {
			McpConfig struct {
				Env map[string]string
			} `json:"mcp_config"`
		}
		UserConfig map[string]any `json:"user_config"`
		Tools      []struct{ Name, Description string }
	}
	if err := json.Unmarshal(manifest("1.2.3", all, registered), &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.2.3" {
		t.Errorf("version = %q", m.Version)
	}
	// The opt-in raw toolset is not advertised.
	if len(m.Tools) != 1 || m.Tools[0].Name != "garmin_get_sleep" || m.Tools[0].Description == "" {
		t.Errorf("tools = %+v", m.Tools)
	}
	// Every setting the server is started with is one the user is asked for.
	setting := regexp.MustCompile(`^\$\{user_config\.(\w+)\}$`)
	for name, value := range m.Server.McpConfig.Env {
		match := setting.FindStringSubmatch(value)
		if match == nil {
			t.Errorf("%s = %q, want a user_config setting", name, value)
		} else if _, ok := m.UserConfig[match[1]]; !ok {
			t.Errorf("%s uses %s, which user_config doesn't define", name, match[1])
		}
	}
	if len(m.UserConfig) != len(m.Server.McpConfig.Env) {
		t.Errorf("%d settings but %d are passed to the server", len(m.UserConfig), len(m.Server.McpConfig.Env))
	}
}
