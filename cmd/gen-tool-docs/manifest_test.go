package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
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

func TestManifestIconExists(t *testing.T) {
	var m struct{ Icon string }
	if err := json.Unmarshal(manifest("1.2.3", nil, nil), &m); err != nil {
		t.Fatal(err)
	}
	// `make bundle` copies it from packaging/ to the root of the bundle. The image build
	// runs the tests with only the Go source, where there is nothing to check.
	if _, err := os.Stat("../../packaging"); err != nil {
		t.Skip("no packaging directory here")
	}
	if _, err := os.Stat("../../packaging/" + m.Icon); err != nil {
		t.Error(err)
	}
}

func TestServerJSON(t *testing.T) {
	var m struct {
		Name, Description, Version string
		Packages                   []struct {
			Identifier, FileSha256 string
			EnvironmentVariables   []struct{ Name string }
		}
	}
	sum := strings.Repeat("ab", 32)
	if err := json.Unmarshal(serverJSON("1.2.3", sum), &m); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(m.Description)); n > 100 {
		t.Errorf("the description is %d characters; the registry allows 100", n)
	}
	if len(m.Packages) != 1 {
		t.Fatalf("packages = %+v", m.Packages)
	}
	p := m.Packages[0]
	if p.Identifier != "https://github.com/tomkp/garmin-mcp/releases/download/v1.2.3/garmin-mcp.mcpb" || p.FileSha256 != sum {
		t.Errorf("package = %+v", p)
	}
	// The registry lists the same settings the bundle asks for.
	var bundle struct {
		Server struct {
			McpConfig struct{ Env map[string]string } `json:"mcp_config"`
		}
	}
	if err := json.Unmarshal(manifest("1.2.3", nil, nil), &bundle); err != nil {
		t.Fatal(err)
	}
	for _, v := range p.EnvironmentVariables {
		if _, ok := bundle.Server.McpConfig.Env[v.Name]; !ok {
			t.Errorf("%s is listed in the registry but the bundle doesn't set it", v.Name)
		}
	}
	if len(p.EnvironmentVariables) != len(bundle.Server.McpConfig.Env) {
		t.Errorf("%d variables listed, %d set by the bundle", len(p.EnvironmentVariables), len(bundle.Server.McpConfig.Env))
	}
}
