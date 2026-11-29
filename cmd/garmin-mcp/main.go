// Command garmin-mcp is a Model Context Protocol server for Garmin Connect, built on
// Garmin's official Personal API.
//
//	garmin-mcp              serve MCP (stdio, or Streamable HTTP with MCP_TRANSPORT=http)
//	garmin-mcp setup        ask for a Personal API key, check it, save it and register with Claude Code
//	garmin-mcp status       check the Personal API key by fetching a token and the profile
//	garmin-mcp healthcheck  check the HTTP server is up (for Docker HEALTHCHECK)
//	garmin-mcp version      print the version
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/garmin"
	"github.com/tomkp/garmin-mcp/internal/httpserver"
	"github.com/tomkp/garmin-mcp/internal/tools"
	"github.com/tomkp/garmin-mcp/internal/update"
)

func main() {
	// Logs go to stderr: stdout is the MCP channel in stdio mode.
	log.SetFlags(0)
	log.SetOutput(os.Stderr)
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "setup":
		err = setup()
	case "status":
		err = status()
	case "healthcheck":
		err = healthcheck()
	case "version", "--version", "-v":
		fmt.Println(tools.Version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		err = fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
	}
	if err != nil {
		log.Printf("garmin-mcp: %v", err)
		os.Exit(1)
	}
}

const usage = `Usage: garmin-mcp [command]

Commands:
  serve        Serve MCP (default). stdio, or Streamable HTTP with MCP_TRANSPORT=http
  setup        Set up from scratch: paste in a Personal API key, which is checked and
               saved, and add the server to Claude Code
  status       Check the Personal API key: fetch a token and the profile it belongs to
  healthcheck  Exit 0 if the HTTP server answers /health (for Docker HEALTHCHECK)
  version      Print the version

New here? Run "garmin-mcp setup". Or create a Personal API key yourself at
https://connect.garmin.com/app/settings/personalApiToken and set GARMIN_PERSONAL_API_KEY,
or save it to ~/.config/garmin/connect-personal-api-key.
Configuration is by environment variable; see docs/configuration.md.
`

// load reads the configuration and creates the client. Only serve uses the MCP transport,
// so the other commands ignore MCP_TRANSPORT: `status` works in the http image before
// MCP_AUTH_TOKEN is set.
func load(serving bool) (*config.Config, *garmin.Client, error) {
	env := os.LookupEnv
	if !serving {
		env = func(name string) (string, bool) {
			if name == "MCP_TRANSPORT" || name == "MCP_TRANSPORT_FILE" {
				return "", false
			}
			return os.LookupEnv(name)
		}
	}
	cfg, err := config.Load(env)
	if err != nil {
		return nil, nil, err
	}
	cfg.Garmin.UserAgent = "garmin-mcp/" + tools.Version
	client, err := garmin.New(cfg.Garmin)
	if err != nil {
		return nil, nil, err
	}
	return cfg, client, nil
}

func serve() error {
	cfg, client, err := load(true)
	if err != nil {
		return err
	}
	key := "no Personal API key yet (set GARMIN_PERSONAL_API_KEY or GARMIN_PERSONAL_API_KEY_FILE)"
	if client.Auth.HasKey() {
		key = fmt.Sprint(client.Auth.Status()["api_key_source"])
	}
	files := "off"
	if cfg.Tools.FilesDir != "" {
		files = cfg.Tools.FilesDir
	}
	log.Printf("garmin-mcp %s: %s, key from %s, toolsets %d, files %s, transport %s", tools.Version, cfg.Garmin.APIURL, key, len(cfg.Tools.Toolsets), files, cfg.Transport)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// The first call starts the daily check for a newer release; its answer is in the
	// connection status tool from then on.
	updates := updateChecker(cfg)
	cfg.Tools.UpdateNotice = updates.Notice
	if notice := updates.Notice(); notice != "" {
		log.Print(notice)
	}

	server := tools.NewServer(client, cfg.Tools, nil)
	if cfg.Transport == "stdio" {
		err := server.Run(ctx, &mcp.StdioTransport{})
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	srv := httpserver.NewServer(cfg.HTTP, httpserver.Handler(cfg.HTTP, server))
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	return httpserver.Serve(srv, cfg.HTTP)
}

// status exchanges the key for a token and fetches the profile, so a bad or expired key
// is found before an assistant trips over it.
func status() error {
	cfg, client, err := load(false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, failure := check(ctx, client)
	out["version"] = tools.Version
	if notice := updateChecker(cfg).NoticeNow(ctx); notice != "" {
		out["update_available"] = notice
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
	return failure
}

// updateChecker is the daily check for a newer release, or nil when it is switched off
// or this isn't a release. Its answer is kept beside the token file; with no token file
// (GARMIN_TOKEN_FILE=none) nothing is written and it lasts as long as the process.
func updateChecker(cfg *config.Config) *update.Checker {
	if !cfg.Tools.UpdateCheck {
		return nil
	}
	cache := ""
	if cfg.Garmin.TokenFile != "" {
		cache = filepath.Join(filepath.Dir(cfg.Garmin.TokenFile), "update-check.json")
	}
	return update.New(tools.Version, cache)
}

// check describes the key and token and, when there is a key, tries it by fetching the
// profile. The error says in a few words why the key can't be used; the detail is in the
// result's "problem".
func check(ctx context.Context, client *garmin.Client) (map[string]any, error) {
	out := client.Auth.Status()
	if !client.Auth.HasKey() {
		return out, errors.New("no Personal API key is configured")
	}
	var profile map[string]any
	if err := client.Get(ctx, "/userprofile-service/userprofile/settings", nil, &profile); err != nil {
		out["working"] = false
		out["problem"] = err.Error()
		return out, errors.New("the Personal API key isn't working")
	}
	out = client.Auth.Status()
	out["working"] = true
	for _, k := range []string{"displayName", "timeZone", "measurementSystem"} {
		if v, ok := profile[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out, nil
}

// healthcheck asks the running server for /health. It reads the same settings as serve
// (including _FILE variants), and connects to the listen address, or to loopback when
// the server listens on every interface.
func healthcheck() error {
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}
	if cfg.Transport == "stdio" {
		return nil
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(healthHost(cfg.HTTP.Host), strconv.Itoa(cfg.HTTP.Port)) + "/health")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned %s", resp.Status)
	}
	return nil
}

func healthHost(host string) string {
	switch host {
	case "", "0.0.0.0":
		return "127.0.0.1"
	case "::", "[::]":
		return "::1"
	}
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}
