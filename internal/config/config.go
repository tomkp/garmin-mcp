// Package config reads garmin-mcp's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Toolsets are groups of tools that can be switched on and off with GARMIN_TOOLSETS.
var Toolsets = []string{"account", "activities", "health", "sleep", "body", "womens_health", "raw"}

// OptInToolsets are left out of "all" (and so of the default) and must be listed by name. The
// raw API tool reaches every endpoint, including those of toolsets that were left out, so it
// is never enabled without being asked for.
var OptInToolsets = map[string]bool{"raw": true}

// DefaultAPIURL is the root of Garmin's Personal API.
const DefaultAPIURL = "https://personal.connectapi.garmin.com"

// Garmin holds the API settings.
type Garmin struct {
	// APIURL is the base URL of the Personal API.
	APIURL string
	// APIKey is a Personal API key given directly (GARMIN_PERSONAL_API_KEY).
	APIKey string
	// APIKeyFile is a file holding the key. It is read each time a token is needed, so a
	// replaced key is picked up without a restart.
	APIKeyFile string
	// KeyFileExplicit is true when APIKeyFile was configured rather than defaulted: a
	// missing file is then an error, not "no key".
	KeyFileExplicit bool
	// TokenFile caches the bearer token the key is exchanged for. Empty keeps it in memory.
	TokenFile string
	Timeout   time.Duration
	UserAgent string
}

// Tools controls which tools are registered.
type Tools struct {
	Toolsets map[string]bool
	// FilesDir is the only directory activity downloads may be saved to (absolute, symlinks
	// resolved). Empty disables saving files.
	FilesDir string
	// RawAllow limits the raw API tool to these path prefixes (GARMIN_RAW_ALLOWED_PATHS).
	// Empty allows any path.
	RawAllow []string
	// MaxResultChars is the largest result a tool returns (GARMIN_MAX_RESULT_CHARS). A
	// larger one is refused with advice on asking for less. 0 means no limit.
	MaxResultChars int
	// UpdateCheck lets the server ask GitHub, once a day, whether a newer release exists
	// (GARMIN_UPDATE_CHECK). Load turns it on by default.
	UpdateCheck bool
	// UpdateNotice, when set, returns the sentence that says a newer release exists, or "".
	UpdateNotice func() string
}

// DefaultMaxResultChars keeps a result within what MCP clients accept from one tool
// call (Claude Code's default is 25,000 tokens).
const DefaultMaxResultChars = 80000

// AllTools enables every tool, for documentation and tests.
func AllTools() Tools {
	t := Tools{Toolsets: map[string]bool{}, MaxResultChars: DefaultMaxResultChars}
	for _, ts := range Toolsets {
		t.Toolsets[ts] = true
	}
	return t
}

// MinAuthTokenLength is the shortest MCP_AUTH_TOKEN accepted.
const MinAuthTokenLength = 16

// HTTP holds the Streamable HTTP transport settings.
type HTTP struct {
	Host                 string
	Port                 int
	AuthToken            string
	AllowUnauthenticated bool
	// AllowedHosts are host or host:port entries checked against the Host and Origin headers.
	AllowedHosts []string
}

// Config is the whole configuration.
type Config struct {
	Garmin    Garmin
	Tools     Tools
	Transport string // "stdio" or "http"
	HTTP      HTTP
}

// Env looks up a variable; os.LookupEnv in production, a map in tests.
type Env func(string) (string, bool)

// MapEnv adapts a map for tests.
func MapEnv(m map[string]string) Env {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// placeholder matches a ${user_config.<key>} reference that an MCP Bundle host such as
// Claude Desktop passed through unchanged because the user left an optional setting empty.
// It means "not set", not a value.
var placeholder = regexp.MustCompile(`^\$\{user_config\.[^}]*\}$`)

// lookup returns a trimmed variable, or "" when it is unset, blank or an unfilled bundle placeholder.
func lookup(env Env, name string) string {
	v, _ := env(name)
	v = strings.TrimSpace(v)
	if placeholder.MatchString(v) {
		return ""
	}
	return v
}

// read returns a trimmed variable, honouring the <NAME>_FILE convention for Docker secrets.
func read(env Env, name string) (string, error) {
	if file := lookup(env, name+"_FILE"); file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("could not read %s_FILE (%s): %w", name, file, err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return lookup(env, name), nil
}

func boolValue(name, v string, fallback bool) (bool, error) {
	if v == "" {
		return fallback, nil
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("%s must be true or false, got %q", name, v)
}

func positiveInt(name, v string, fallback int) (int, error) {
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer, got %q", name, v)
	}
	return n, nil
}

// checkURL validates the API URL. Credentials in it are refused, and plain http:// is only
// accepted for loopback hosts, such as a local mock: requests carry the API key and bearer
// token, which must not cross a network in cleartext.
func checkURL(name, v string) (string, error) {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%s is not a valid URL: %s", name, v)
	}
	if u.User != nil {
		return "", fmt.Errorf("%s must not contain a user name or password", name)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return "", fmt.Errorf("%s must use https:// (http:// is only allowed for localhost), got %s", name, v)
	}
	return strings.TrimRight(v, "/"), nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func configDir(env Env) string {
	if dir, ok := env("XDG_CONFIG_HOME"); ok && dir != "" {
		return dir
	}
	return filepath.Join(home(env), ".config")
}

func home(env Env) string {
	h, _ := env("HOME")
	if h == "" {
		h, _ = os.UserHomeDir()
	}
	return h
}

// DefaultKeyFile is where Garmin's own command-line client keeps the key, so a key saved
// for it works here too.
func DefaultKeyFile(env Env) string {
	return filepath.Join(home(env), ".config", "garmin", "connect-personal-api-key")
}

// Load builds the configuration from the environment.
func Load(env Env) (*Config, error) {
	var firstErr error
	get := func(name string) string {
		v, err := read(env, name)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return v
	}
	or := func(v, fallback string) string {
		if v == "" {
			return fallback
		}
		return v
	}

	cfg := &Config{Transport: or(get("MCP_TRANSPORT"), "stdio")}
	if cfg.Transport != "stdio" && cfg.Transport != "http" {
		return nil, fmt.Errorf("MCP_TRANSPORT must be stdio or http, got %q", cfg.Transport)
	}

	var err error
	t := &cfg.Tools
	t.Toolsets = map[string]bool{}
	for _, name := range strings.Split(or(get("GARMIN_TOOLSETS"), "all"), ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		switch {
		case name == "":
		case name == "all":
			for _, ts := range Toolsets {
				if !OptInToolsets[ts] {
					t.Toolsets[ts] = true
				}
			}
		case contains(Toolsets, name):
			t.Toolsets[name] = true
		default:
			return nil, fmt.Errorf("unknown toolset %q in GARMIN_TOOLSETS; valid: all (every toolset except raw), %s", name, strings.Join(Toolsets, ", "))
		}
	}

	g := &cfg.Garmin
	// GARMIN_PERSONAL_API_BASE_URL is the name Garmin's own client uses.
	if g.APIURL, err = checkURL("GARMIN_PERSONAL_API_BASE_URL", or(get("GARMIN_PERSONAL_API_BASE_URL"), DefaultAPIURL)); err != nil {
		return nil, err
	}
	// The key is not read through get(): GARMIN_PERSONAL_API_KEY_FILE is kept as a path
	// and read when a token is needed, so replacing an expired key needs no restart.
	g.APIKey = lookup(env, "GARMIN_PERSONAL_API_KEY")
	if file := lookup(env, "GARMIN_PERSONAL_API_KEY_FILE"); file != "" {
		g.APIKeyFile, g.KeyFileExplicit = file, true
	} else if g.APIKey == "" {
		g.APIKeyFile = DefaultKeyFile(env)
	}
	if g.APIKey != "" && g.KeyFileExplicit {
		return nil, errors.New("set GARMIN_PERSONAL_API_KEY or GARMIN_PERSONAL_API_KEY_FILE, not both")
	}
	g.TokenFile = or(get("GARMIN_TOKEN_FILE"), filepath.Join(configDir(env), "garmin-mcp", "token.json"))
	if strings.EqualFold(g.TokenFile, "none") {
		g.TokenFile = ""
	}
	ms, err := positiveInt("GARMIN_TIMEOUT_MS", get("GARMIN_TIMEOUT_MS"), 30000)
	if err != nil {
		return nil, err
	}
	g.Timeout = time.Duration(ms) * time.Millisecond

	h := &cfg.HTTP
	h.Host = or(get("MCP_HTTP_HOST"), "127.0.0.1")
	if h.Port, err = positiveInt("MCP_HTTP_PORT", get("MCP_HTTP_PORT"), 8080); err != nil {
		return nil, err
	}
	h.AuthToken = get("MCP_AUTH_TOKEN")
	for _, host := range strings.Split(get("MCP_ALLOWED_HOSTS"), ",") {
		if host = strings.TrimSpace(host); host != "" {
			h.AllowedHosts = append(h.AllowedHosts, strings.ToLower(host))
		}
	}
	unauth, err := boolValue("MCP_ALLOW_UNAUTHENTICATED", get("MCP_ALLOW_UNAUTHENTICATED"), false)
	if err != nil {
		return nil, err
	}
	// An HTTP server without a token would hand someone's health data to anyone who can reach the port.
	h.AllowUnauthenticated = unauth
	if cfg.Transport == "http" {
		switch {
		case h.AuthToken == "" && !unauth:
			return nil, errors.New("MCP_AUTH_TOKEN is required for the http transport (generate one with: openssl rand -hex 32); set MCP_ALLOW_UNAUTHENTICATED=true only behind something else that authenticates")
		case h.AuthToken != "" && len(h.AuthToken) < MinAuthTokenLength:
			return nil, fmt.Errorf("MCP_AUTH_TOKEN must be at least %d characters (generate one with: openssl rand -hex 32)", MinAuthTokenLength)
		case h.AuthToken == "" && len(h.AllowedHosts) == 0:
			// Without a token, nothing stops a web page the user visits from reaching the
			// server through DNS rebinding (its own hostname resolving to this address),
			// except checking the Host header against a list.
			return nil, errors.New("MCP_ALLOW_UNAUTHENTICATED=true also requires MCP_ALLOWED_HOSTS (the hostnames clients use), so web pages can't reach the server through DNS rebinding")
		}
	}

	if t.FilesDir, err = filesDir(get("GARMIN_FILES_DIR")); err != nil {
		return nil, err
	}
	if t.RawAllow, err = rawAllow(get("GARMIN_RAW_ALLOWED_PATHS")); err != nil {
		return nil, err
	}
	t.MaxResultChars = DefaultMaxResultChars
	if v := get("GARMIN_MAX_RESULT_CHARS"); v != "" {
		if t.MaxResultChars, err = strconv.Atoi(v); err != nil || t.MaxResultChars < 0 {
			return nil, fmt.Errorf("GARMIN_MAX_RESULT_CHARS must be a number of characters, or 0 for no limit, got %q", v)
		}
	}
	if t.UpdateCheck, err = boolValue("GARMIN_UPDATE_CHECK", get("GARMIN_UPDATE_CHECK"), true); err != nil {
		return nil, err
	}
	return cfg, firstErr
}

var rawPrefixRe = regexp.MustCompile(`^(/[A-Za-z0-9_.-]+)+$`)

// rawAllow parses GARMIN_RAW_ALLOWED_PATHS: comma-separated API path prefixes such as
// /usersummary-service or /sleep-service/sleep.
func rawAllow(v string) ([]string, error) {
	var out []string
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSuffix(strings.TrimSpace(p), "/")
		if p == "" {
			continue
		}
		if !rawPrefixRe.MatchString(p) || strings.Contains(p, "..") {
			return nil, fmt.Errorf("GARMIN_RAW_ALLOWED_PATHS entries must be API paths such as /usersummary-service or /sleep-service/sleep, got %q", p)
		}
		out = append(out, p)
	}
	return out, nil
}

// RawAllowed reports whether the raw API tool may use a clean path under
// GARMIN_RAW_ALLOWED_PATHS. A prefix matches whole segments: /sleep-service allows
// /sleep-service/sleep, not /sleep-service-x.
func (t Tools) RawAllowed(path string) bool {
	if len(t.RawAllow) == 0 {
		return true
	}
	for _, p := range t.RawAllow {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// SecretsDir is where Docker and Kubernetes mount secrets. Tools never write files there.
const SecretsDir = "/run/secrets"

// filesDir resolves GARMIN_FILES_DIR to an absolute path without symlinks. It must be an
// existing directory, and not /run/secrets or inside it.
func filesDir(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("GARMIN_FILES_DIR (%s): %w", dir, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("GARMIN_FILES_DIR (%s) must be an existing directory: %w", dir, err)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", fmt.Errorf("GARMIN_FILES_DIR (%s) must be an existing directory", dir)
	}
	if Within(real, SecretsDir) {
		return "", fmt.Errorf("GARMIN_FILES_DIR (%s) must not be inside %s", dir, SecretsDir)
	}
	return real, nil
}

// Within reports whether path is dir or inside it. Both must be clean and absolute.
func Within(path, dir string) bool {
	if path == dir {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return strings.HasPrefix(path, dir)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
