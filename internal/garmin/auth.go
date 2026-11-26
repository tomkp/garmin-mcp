package garmin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tomkp/garmin-mcp/internal/config"
)

// tokenPath exchanges a Personal API key for a bearer token.
const tokenPath = "/personalapitoken-service/personal-api/personal-api-key/token"

// refreshWindow is how long before it expires a token is replaced. Tokens last 24 hours
// (or until the key expires, if that is sooner) and can't be refreshed: the key is
// exchanged again.
const refreshWindow = time.Hour

// ErrNoKey means no Personal API key is configured.
var ErrNoKey = errors.New("no Garmin Personal API key is configured. Create one at https://connect.garmin.com/app/settings/personalApiToken, then set GARMIN_PERSONAL_API_KEY or save it to ~/.config/garmin/connect-personal-api-key (mode 600)")

// token is a bearer token and when it stops being used.
type token struct {
	Fingerprint string `json:"fingerprint"`
	AccessToken string `json:"access_token"`
	ExpiresAt   int64  `json:"expires_at"`
	ObtainedAt  int64  `json:"obtained_at"`
}

// fresh reports whether the token can still be used: an hour before it expires it is
// replaced. A token that was issued with less than two hours to run (the key itself is
// about to expire) is used for the first half of its life instead, so it isn't replaced
// on every request.
func (t *token) fresh(now time.Time) bool {
	if t == nil || t.AccessToken == "" {
		return false
	}
	window := refreshWindow
	if life := time.Duration(t.ExpiresAt-t.ObtainedAt) * time.Second; life < 2*window {
		window = life / 2
	}
	return now.Before(time.Unix(t.ExpiresAt, 0).Add(-window))
}

// Auth exchanges the Personal API key for bearer tokens and caches them.
type Auth struct {
	cfg  config.Garmin
	http *http.Client
	now  func() time.Time

	mu  sync.Mutex
	tok *token
}

func newAuth(cfg config.Garmin, hc *http.Client) *Auth {
	return &Auth{cfg: cfg, http: hc, now: time.Now}
}

// key returns the configured key and a description of where it came from.
func (a *Auth) key() (key, source string, err error) {
	if a.cfg.APIKey != "" {
		return a.cfg.APIKey, "GARMIN_PERSONAL_API_KEY", nil
	}
	if a.cfg.APIKeyFile == "" {
		return "", "", ErrNoKey
	}
	b, err := os.ReadFile(a.cfg.APIKeyFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !a.cfg.KeyFileExplicit {
			return "", "", ErrNoKey
		}
		return "", "", fmt.Errorf("could not read the Personal API key file %s: %w", a.cfg.APIKeyFile, err)
	}
	key = strings.TrimSpace(string(b))
	if key == "" {
		return "", "", fmt.Errorf("the Personal API key file %s is empty", a.cfg.APIKeyFile)
	}
	return key, "key file " + a.cfg.APIKeyFile, nil
}

// HasKey reports whether a key is configured.
func (a *Auth) HasKey() bool {
	_, _, err := a.key()
	return err == nil
}

// fingerprint ties a cached token to the key and API it was issued for, without storing the key.
func (a *Auth) fingerprint(key string) string {
	sum := sha256.Sum256([]byte(a.cfg.APIURL + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

// Token returns a bearer token, exchanging the key when there is none or it is about to expire.
func (a *Auth) Token(ctx context.Context, force bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key, _, err := a.key()
	if err != nil {
		return "", err
	}
	fp := a.fingerprint(key)
	if !force {
		if a.tok == nil || a.tok.Fingerprint != fp {
			a.tok = a.readCache(fp)
		}
		if a.tok != nil && a.tok.Fingerprint == fp && a.tok.fresh(a.now()) {
			return a.tok.AccessToken, nil
		}
	}
	tok, err := a.exchange(ctx, key)
	if err != nil {
		return "", err
	}
	tok.Fingerprint = fp
	a.tok = tok
	a.writeCache(tok)
	return tok.AccessToken, nil
}

func (a *Auth) exchange(ctx context.Context, key string) (*token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.APIURL+tokenPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Authorization", "ApiKey "+key)
	if a.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", a.cfg.UserAgent)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach Garmin to exchange the Personal API key: %w", scrub(err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := errorMessage(resp.StatusCode, data)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			msg += " Garmin did not accept the Personal API key: it may have expired or been deleted. Create a new one at https://connect.garmin.com/app/settings/personalApiToken."
		}
		return nil, &Error{Status: resp.StatusCode, Message: msg}
	}
	// The body is the token itself (a JWT); a JSON object with access_token is accepted too.
	access := strings.TrimSpace(string(data))
	if strings.HasPrefix(access, "{") {
		var obj struct {
			AccessToken string `json:"access_token"`
		}
		if json.Unmarshal(data, &obj) == nil {
			access = obj.AccessToken
		}
	}
	access = strings.Trim(access, `"`)
	exp, err := jwtExpiry(access)
	if err != nil {
		return nil, err
	}
	return &token{AccessToken: access, ExpiresAt: exp, ObtainedAt: a.now().Unix()}, nil
}

// jwtExpiry reads the exp claim of a JWT without verifying it: Garmin checks the token,
// this only decides when to ask for a new one.
func jwtExpiry(jwt string) (int64, error) {
	bad := errors.New("Garmin's token endpoint did not return a token with an expiry time")
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return 0, bad
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return 0, bad
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp <= 0 {
		return 0, bad
	}
	return int64(claims.Exp), nil
}

func (a *Auth) readCache(fp string) *token {
	if a.cfg.TokenFile == "" {
		return nil
	}
	b, err := os.ReadFile(a.cfg.TokenFile)
	if err != nil {
		return nil
	}
	var t token
	if json.Unmarshal(b, &t) != nil || t.Fingerprint != fp || t.AccessToken == "" {
		return nil
	}
	return &t
}

// writeCache saves the token atomically with mode 0600. Failing to save isn't fatal: the
// token is still held in memory.
func (a *Auth) writeCache(t *token) {
	path := a.cfg.TokenFile
	if path == "" {
		return
	}
	b, _ := json.Marshal(t)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".token-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return
	}
	if tmp.Close() != nil {
		return
	}
	_ = os.Rename(tmp.Name(), path)
}

// Status describes the key and token without revealing either.
func (a *Auth) Status() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]any{"api_url": a.cfg.APIURL}
	key, source, err := a.key()
	if err != nil {
		out["has_api_key"] = false
		out["problem"] = err.Error()
		return out
	}
	out["has_api_key"] = true
	out["api_key_source"] = source
	if a.cfg.APIKeyFile != "" && a.cfg.APIKey == "" {
		if st, err := os.Stat(a.cfg.APIKeyFile); err == nil && st.Mode().Perm()&0o077 != 0 {
			out["warning"] = fmt.Sprintf("%s is readable by other users; restrict it with chmod 600", a.cfg.APIKeyFile)
		}
	}
	fp := a.fingerprint(key)
	tok := a.tok
	if tok == nil || tok.Fingerprint != fp {
		tok = a.readCache(fp)
	}
	if tok != nil {
		exp := time.Unix(tok.ExpiresAt, 0)
		out["has_token"] = a.now().Before(exp)
		out["token_expires_at"] = exp.UTC().Format(time.RFC3339)
	} else {
		out["has_token"] = false
	}
	if a.cfg.TokenFile != "" {
		out["token_file"] = a.cfg.TokenFile
	}
	return out
}
