package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, env map[string]string) (*Config, error) {
	t.Helper()
	if _, ok := env["HOME"]; !ok {
		env["HOME"] = t.TempDir()
	}
	return Load(MapEnv(env))
}

func TestDefaults(t *testing.T) {
	home := t.TempDir()
	cfg, err := load(t, map[string]string{"HOME": home})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transport != "stdio" || cfg.Garmin.APIURL != DefaultAPIURL {
		t.Errorf("transport %q, api %q", cfg.Transport, cfg.Garmin.APIURL)
	}
	if want := filepath.Join(home, ".config", "garmin", "connect-personal-api-key"); cfg.Garmin.APIKeyFile != want || cfg.Garmin.KeyFileExplicit {
		t.Errorf("key file %q (explicit %t), want Garmin's default %q", cfg.Garmin.APIKeyFile, cfg.Garmin.KeyFileExplicit, want)
	}
	if want := filepath.Join(home, ".config", "garmin-mcp", "token.json"); cfg.Garmin.TokenFile != want {
		t.Errorf("token file %q, want %q", cfg.Garmin.TokenFile, want)
	}
	if cfg.Tools.Toolsets["raw"] || !cfg.Tools.Toolsets["womens_health"] || !cfg.Tools.Toolsets["account"] {
		t.Errorf("default toolsets: %v", cfg.Tools.Toolsets)
	}
	if cfg.Tools.FilesDir != "" {
		t.Errorf("files dir %q", cfg.Tools.FilesDir)
	}
}

func TestKeySources(t *testing.T) {
	cfg, err := load(t, map[string]string{"GARMIN_PERSONAL_API_KEY": " abc "})
	if err != nil || cfg.Garmin.APIKey != "abc" || cfg.Garmin.APIKeyFile != "" {
		t.Errorf("env key: %+v, %v", cfg.Garmin, err)
	}
	cfg, err = load(t, map[string]string{"GARMIN_PERSONAL_API_KEY_FILE": "/run/secrets/garmin"})
	if err != nil || cfg.Garmin.APIKeyFile != "/run/secrets/garmin" || !cfg.Garmin.KeyFileExplicit {
		t.Errorf("key file: %+v, %v", cfg.Garmin, err)
	}
	if _, err = load(t, map[string]string{"GARMIN_PERSONAL_API_KEY": "abc", "GARMIN_PERSONAL_API_KEY_FILE": "/x"}); err == nil {
		t.Error("key and key file together were accepted")
	}
	// An unfilled MCP Bundle placeholder means "not set".
	cfg, err = load(t, map[string]string{"GARMIN_PERSONAL_API_KEY": "${user_config.api_key}"})
	if err != nil || cfg.Garmin.APIKey != "" {
		t.Errorf("placeholder: %+v, %v", cfg.Garmin, err)
	}
}

func TestToolsets(t *testing.T) {
	cfg, err := load(t, map[string]string{"GARMIN_TOOLSETS": "all, raw"})
	if err != nil || !cfg.Tools.Toolsets["raw"] || !cfg.Tools.Toolsets["sleep"] {
		t.Errorf("all,raw: %v %v", cfg.Tools.Toolsets, err)
	}
	cfg, err = load(t, map[string]string{"GARMIN_TOOLSETS": "account,Activities"})
	if err != nil || len(cfg.Tools.Toolsets) != 2 || !cfg.Tools.Toolsets["activities"] {
		t.Errorf("two toolsets: %v %v", cfg.Tools.Toolsets, err)
	}
	if _, err = load(t, map[string]string{"GARMIN_TOOLSETS": "nope"}); err == nil || !strings.Contains(err.Error(), "unknown toolset") {
		t.Errorf("unknown toolset: %v", err)
	}
}

func TestAPIURLMustBeHTTPS(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://personal.connectapi.garmin.com/": true,
		"http://127.0.0.1:9000":                   true,
		"http://localhost:9000":                   true,
		"http://example.com":                      false,
		"https://user:pass@example.com":           false,
		"ftp://example.com":                       false,
		"not a url":                               false,
	} {
		cfg, err := load(t, map[string]string{"GARMIN_PERSONAL_API_BASE_URL": url})
		if (err == nil) != ok {
			t.Errorf("%s: err %v, want ok=%t", url, err, ok)
		}
		if err == nil && strings.HasSuffix(cfg.Garmin.APIURL, "/") {
			t.Errorf("%s: trailing slash kept", url)
		}
	}
}

func TestHTTPNeedsAToken(t *testing.T) {
	if _, err := load(t, map[string]string{"MCP_TRANSPORT": "http"}); err == nil {
		t.Error("http without a token was accepted")
	}
	if _, err := load(t, map[string]string{"MCP_TRANSPORT": "http", "MCP_AUTH_TOKEN": "short"}); err == nil {
		t.Error("a short token was accepted")
	}
	if _, err := load(t, map[string]string{"MCP_TRANSPORT": "http", "MCP_ALLOW_UNAUTHENTICATED": "true"}); err == nil {
		t.Error("unauthenticated without allowed hosts was accepted")
	}
	cfg, err := load(t, map[string]string{"MCP_TRANSPORT": "http", "MCP_AUTH_TOKEN": "0123456789abcdef", "MCP_ALLOWED_HOSTS": "Mcp.example.com, localhost:8080"})
	if err != nil || len(cfg.HTTP.AllowedHosts) != 2 || cfg.HTTP.AllowedHosts[0] != "mcp.example.com" {
		t.Errorf("http: %+v, %v", cfg, err)
	}
}

func TestFilesDir(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip(err)
	}
	cfg, err := load(t, map[string]string{"GARMIN_FILES_DIR": link})
	real, _ := filepath.EvalSymlinks(dir)
	if err != nil || cfg.Tools.FilesDir != real {
		t.Errorf("files dir %q, want %q (%v)", cfg.Tools.FilesDir, real, err)
	}
	if _, err := load(t, map[string]string{"GARMIN_FILES_DIR": filepath.Join(dir, "missing")}); err == nil {
		t.Error("a missing files dir was accepted")
	}
}

func TestRawAllow(t *testing.T) {
	cfg, err := load(t, map[string]string{"GARMIN_RAW_ALLOWED_PATHS": "/sleep-service/, /hrv-service/hrv"})
	if err != nil {
		t.Fatal(err)
	}
	for path, ok := range map[string]bool{
		"/sleep-service/sleep/dailySleep": true,
		"/sleep-service":                  true,
		"/sleep-service-x/a":              false,
		"/hrv-service/hrv/2026-01-01":     true,
		"/hrv-service/other":              false,
	} {
		if cfg.Tools.RawAllowed(path) != ok {
			t.Errorf("%s: allowed %t, want %t", path, !ok, ok)
		}
	}
	if _, err := load(t, map[string]string{"GARMIN_RAW_ALLOWED_PATHS": "/a/../b"}); err == nil {
		t.Error("a path with .. was accepted")
	}
	if !(Tools{}).RawAllowed("/anything") {
		t.Error("no allow-list should allow everything")
	}
}

func TestTheUpdateCheckIsOnUnlessSwitchedOff(t *testing.T) {
	for value, want := range map[string]bool{"": true, "true": true, "false": false} {
		cfg, err := load(t, map[string]string{"GARMIN_UPDATE_CHECK": value})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Tools.UpdateCheck != want {
			t.Errorf("GARMIN_UPDATE_CHECK=%q: UpdateCheck = %v", value, cfg.Tools.UpdateCheck)
		}
	}
}
