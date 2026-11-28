package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tomkp/garmin-mcp/internal/garmin/garmintest"
)

// setupTest points setup at a mock Personal API and an empty home directory, and records
// what it would have run.
type setupTest struct {
	ui      setupUI
	out     *bytes.Buffer
	keyFile string
	ran     [][]string
	asked   bool
}

// newSetupTest answers the key prompt with key and the yes/no question with answers.
// registered says whether Claude Code already has the server.
func newSetupTest(t *testing.T, key, answers string, claudeInstalled, registered bool) *setupTest {
	t.Helper()
	mock := garmintest.New()
	t.Cleanup(mock.Close)
	mock.JSON("/userprofile-service/userprofile/settings", map[string]any{"displayName": "test-user"})
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": "", "GARMIN_PERSONAL_API_BASE_URL": mock.Server.URL,
		"GARMIN_PERSONAL_API_KEY": "", "GARMIN_PERSONAL_API_KEY_FILE": "", "GARMIN_TOKEN_FILE": "none",
		"GARMIN_TOOLSETS": "", "GARMIN_TIMEOUT_MS": "",
	} {
		t.Setenv(name, value)
	}
	st := &setupTest{out: &bytes.Buffer{}, keyFile: filepath.Join(home, ".config", "garmin", "connect-personal-api-key")}
	st.ui = setupUI{
		in:     bufio.NewReader(strings.NewReader(answers)),
		out:    st.out,
		secret: func() (string, error) { st.asked = true; return key + "\n", nil },
		lookPath: func(string) (string, error) {
			if !claudeInstalled {
				return "", errors.New("not found")
			}
			return "/bin/claude", nil
		},
		run: func(name string, args ...string) (string, error) {
			st.ran = append(st.ran, append([]string{name}, args...))
			if args[1] == "get" && !registered {
				return "", errors.New("no such server")
			}
			return "", nil
		},
		exe: "/opt/bin/garmin-mcp",
	}
	return st
}

func (st *setupTest) added() bool {
	for _, cmd := range st.ran {
		if cmd[2] == "add" {
			return true
		}
	}
	return false
}

func TestSetupSavesAWorkingKeyAndRegisters(t *testing.T) {
	st := newSetupTest(t, "  "+garmintest.APIKey+" ", "\n", true, false)
	if err := runSetup(st.ui); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(st.keyFile)
	if err != nil || strings.TrimSpace(string(b)) != garmintest.APIKey {
		t.Fatalf("key file = %q, %v", b, err)
	}
	if info, _ := os.Stat(st.keyFile); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", info.Mode().Perm())
	}
	want := "/bin/claude mcp add --scope user garmin -- /opt/bin/garmin-mcp"
	if got := strings.Join(st.ran[len(st.ran)-1], " "); got != want {
		t.Errorf("ran %q, want %q", got, want)
	}
	if strings.Contains(st.out.String(), garmintest.APIKey) {
		t.Error("the output contains the key")
	}
}

func TestSetupSavesNothingWhenGarminRefusesTheKey(t *testing.T) {
	st := newSetupTest(t, "wrong-key", "\n", true, false)
	if err := os.MkdirAll(filepath.Dir(st.keyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.keyFile, []byte("expired-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := runSetup(st.ui)
	if err == nil || !strings.Contains(err.Error(), "nothing was saved") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(st.keyFile); string(b) != "expired-key\n" {
		t.Errorf("the key file was changed to %q", b)
	}
	if len(st.ran) != 0 {
		t.Errorf("ran %v", st.ran)
	}
}

func TestSetupKeepsAWorkingKey(t *testing.T) {
	st := newSetupTest(t, "unused", "", false, false)
	if err := os.MkdirAll(filepath.Dir(st.keyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.keyFile, []byte(garmintest.APIKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runSetup(st.ui); err != nil {
		t.Fatal(err)
	}
	if st.asked {
		t.Error("asked for a key although one was working")
	}
	if !strings.Contains(st.out.String(), "claude mcp add --scope user garmin -- /opt/bin/garmin-mcp") {
		t.Errorf("no command to add the server by hand in:\n%s", st.out)
	}
}

func TestSetupLeavesClaudeCodeAloneUnlessToldTo(t *testing.T) {
	for name, tc := range map[string]struct {
		answers    string
		registered bool
	}{
		"declined":           {"n\n", false},
		"no answer":          {"", false},
		"already registered": {"\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			st := newSetupTest(t, garmintest.APIKey, tc.answers, true, tc.registered)
			if err := runSetup(st.ui); err != nil {
				t.Fatal(err)
			}
			if st.added() {
				t.Errorf("ran %v", st.ran)
			}
		})
	}
}

func TestSetupRefusesABrokenKeyInTheEnvironment(t *testing.T) {
	st := newSetupTest(t, garmintest.APIKey, "\n", true, false)
	t.Setenv("GARMIN_PERSONAL_API_KEY", "wrong-key")
	err := runSetup(st.ui)
	if err == nil || !strings.Contains(err.Error(), "GARMIN_PERSONAL_API_KEY") {
		t.Fatalf("err = %v", err)
	}
	if st.asked {
		t.Error("asked for a key that the environment would have overridden")
	}
}
