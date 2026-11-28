package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/tomkp/garmin-mcp/internal/config"
	"github.com/tomkp/garmin-mcp/internal/garmin"
)

const keyPage = "https://connect.garmin.com/app/settings/personalApiToken"

// setupUI is what setup needs from the outside world, so tests can stand in for the
// terminal and for other programs.
type setupUI struct {
	in  *bufio.Reader
	out io.Writer
	// secret reads one line without showing it on the terminal.
	secret func() (string, error)
	// lookPath finds a program, as exec.LookPath does.
	lookPath func(string) (string, error)
	// run runs a program and returns what it printed.
	run func(name string, args ...string) (string, error)
	// exe is the path to register with MCP clients.
	exe string
}

// setup takes someone from a fresh install to a working server: it asks for a Personal
// API key unless a working one is already configured, checks it with Garmin before saving
// it, and offers to register the server with Claude Code.
func setup() error {
	in := bufio.NewReader(os.Stdin)
	return runSetup(setupUI{
		in:       in,
		out:      os.Stdout,
		secret:   func() (string, error) { return readSecret(in, os.Stdout) },
		lookPath: exec.LookPath,
		run: func(name string, args ...string) (string, error) {
			b, err := exec.Command(name, args...).CombinedOutput()
			return string(b), err
		},
		exe: stablePath(),
	})
}

// say prints to the terminal. A failed write there has nowhere better to be reported.
func (ui setupUI) say(format string, args ...any) {
	_, _ = fmt.Fprintf(ui.out, format, args...)
}

func runSetup(ui setupUI) error {
	cfg, client, err := load(false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	out, failure := check(ctx, client)
	switch {
	case failure == nil:
		ui.say("A Personal API key is already set up (%v) and working.\n", out["api_key_source"])
	case cfg.Garmin.APIKey != "":
		return fmt.Errorf("GARMIN_PERSONAL_API_KEY is set but isn't working: %v\nCorrect or unset it, then run setup again", out["problem"])
	default:
		if client.Auth.HasKey() {
			ui.say("The saved Personal API key isn't working: %v\nLet's replace it.\n\n", out["problem"])
		}
		if out, err = askForKey(ctx, ui, cfg.Garmin); err != nil {
			return err
		}
	}
	if name, ok := out["displayName"]; ok {
		ui.say("Connected to Garmin Connect as %v.\n", name)
	}
	ui.say("\n")
	register(ui, cfg.Garmin.APIKey != "")
	return nil
}

// askForKey prompts for a key, checks that Garmin accepts it and only then saves it, so a
// mistyped key never replaces a file that was there before.
func askForKey(ctx context.Context, ui setupUI, g config.Garmin) (map[string]any, error) {
	ui.say(`garmin-mcp reads your data with a Garmin Personal API key.

  1. Open %s
  2. Choose Create Key, accept the terms and pick how long it should last
  3. Copy the key (Garmin shows it only once)

Paste the key here and press Enter (it won't be shown): `, keyPage)
	key, err := ui.secret()
	if err != nil {
		return nil, fmt.Errorf("could not read the key: %w", err)
	}
	if key = strings.TrimSpace(key); key == "" {
		return nil, errors.New("no key was entered")
	}

	file := g.APIKeyFile
	trial := g
	trial.APIKey, trial.APIKeyFile, trial.KeyFileExplicit = key, "", false
	client, err := garmin.New(trial)
	if err != nil {
		return nil, err
	}
	out, failure := check(ctx, client)
	if failure != nil {
		return nil, fmt.Errorf("Garmin didn't accept that key, so nothing was saved: %v", out["problem"])
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(file, []byte(key+"\n"), 0o600); err != nil {
		return nil, err
	}
	// WriteFile keeps the mode of a file that already existed.
	if err := os.Chmod(file, 0o600); err != nil {
		return nil, err
	}
	ui.say("The key works. Saved it to %s (readable only by you).\n", file)
	return out, nil
}

// register offers to add the server to Claude Code, and says how to add it elsewhere.
func register(ui setupUI, keyFromEnv bool) {
	add := []string{"mcp", "add", "--scope", "user", "garmin", "--", ui.exe}
	manual := "claude " + strings.Join(add, " ")
	claude, err := ui.lookPath("claude")
	switch {
	case err != nil:
		ui.say("Claude Code isn't installed here. If you install it, add the server with:\n\n  %s\n", manual)
	case func() bool { _, err := ui.run(claude, "mcp", "get", "garmin"); return err == nil }():
		ui.say("Claude Code already has a server named garmin, so it was left as it is.\n")
	case !confirm(ui, "Add garmin-mcp to Claude Code, for every project? [Y/n] "):
		ui.say("Left Claude Code alone. To add it later:\n\n  %s\n", manual)
	default:
		if msg, err := ui.run(claude, add...); err != nil {
			ui.say("Claude Code wouldn't add it (%v):\n%s\nTry it yourself with:\n\n  %s\n", err, strings.TrimSpace(msg), manual)
		} else {
			ui.say("Added to Claude Code. Start a new session and ask \"How did I sleep last night?\"\n")
		}
	}
	ui.say(`
For Claude Desktop, Cursor and other MCP clients, add this to the client's MCP settings:

  {"mcpServers": {"garmin": {"command": %q}}}
`, ui.exe)
	if keyFromEnv {
		ui.say("\nThe key came from GARMIN_PERSONAL_API_KEY, which a client won't have unless you give it the same variable.\n")
	}
}

// confirm asks a yes/no question. Enter means yes; no answer at all (input ran out, as it
// does when the key was piped in) means no, so nothing is changed without being asked.
func confirm(ui setupUI, question string) bool {
	ui.say("%s", question)
	line, err := ui.in.ReadString('\n')
	if err != nil && line == "" {
		ui.say("\n")
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true
	}
	return false
}

// readSecret reads a line from the terminal with echo switched off, so the key doesn't
// stay on screen or in the scrollback. Input that isn't a terminal is read as it is.
func readSecret(in *bufio.Reader, out io.Writer) (string, error) {
	restore := hideInput()
	line, err := in.ReadString('\n')
	if restore != nil {
		restore()
		_, _ = fmt.Fprintln(out)
	}
	if err != nil && line == "" {
		return "", err
	}
	return line, nil
}

// hideInput turns terminal echo off with stty and returns a function that turns it back
// on, or nil when stdin isn't a terminal or there is no stty (Windows), in which case the
// key is echoed. An interrupt restores echo before exiting.
func hideInput() func() {
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	stty := func(arg string) error {
		c := exec.Command("stty", arg)
		c.Stdin = os.Stdin
		return c.Run()
	}
	if stty("-echo") != nil {
		return nil
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		if _, ok := <-sig; ok {
			_ = stty("echo")
			_, _ = fmt.Fprintln(os.Stderr)
			os.Exit(130)
		}
	}()
	return func() {
		signal.Stop(sig)
		close(sig)
		_ = stty("echo")
	}
}

// stablePath is the path to give MCP clients for this program. When the program on PATH
// is this one, its PATH location is used: a package manager's link (such as Homebrew's
// bin/garmin-mcp) survives upgrades, where the versioned file it points to does not.
func stablePath() string {
	exe, err := os.Executable()
	if err != nil {
		return "garmin-mcp"
	}
	if onPath, err := exec.LookPath("garmin-mcp"); err == nil {
		a, errA := filepath.EvalSymlinks(onPath)
		b, errB := filepath.EvalSymlinks(exe)
		if abs, err := filepath.Abs(onPath); errA == nil && errB == nil && a == b && err == nil {
			return abs
		}
	}
	return exe
}
