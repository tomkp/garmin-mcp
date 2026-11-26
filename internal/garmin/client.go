// Package garmin is a client for the Garmin Connect Personal API, Garmin's official
// read-only API for a person's own data.
package garmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/tomkp/garmin-mcp/internal/config"
)

// Error is an API error with its HTTP status.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// Query holds query parameters. Empty values are dropped and slices repeat the key.
type Query map[string]any

// Encode turns the query into a string, without the leading "?".
func (q Query) Encode() string {
	v := url.Values{}
	for k, val := range q {
		switch x := val.(type) {
		case nil:
		case string:
			if x != "" {
				v.Add(k, x)
			}
		case []string:
			for _, s := range x {
				if s != "" {
					v.Add(k, s)
				}
			}
		case *int:
			if x != nil {
				v.Add(k, strconv.Itoa(*x))
			}
		case int:
			v.Add(k, strconv.Itoa(x))
		case bool:
			v.Add(k, strconv.FormatBool(x))
		case []any:
			for _, item := range x {
				v.Add(k, fmt.Sprint(item))
			}
		default:
			v.Add(k, fmt.Sprint(x))
		}
	}
	return v.Encode()
}

// File is a downloaded file.
type File struct {
	Data        []byte
	ContentType string
	Filename    string
}

const (
	// maxBody caps a JSON response; maxFile caps a downloaded activity file.
	maxBody = 32 << 20
	maxFile = 128 << 20
	// maxRetries is how many times a rate-limited or briefly failing request is sent again.
	maxRetries = 2
	// maxRetryWait caps how long one Retry-After is honoured.
	maxRetryWait = 30 * time.Second
)

// Client calls the Personal API.
type Client struct {
	cfg  config.Garmin
	http *http.Client
	Auth *Auth
	// sleep waits between retries; tests replace it.
	sleep func(context.Context, time.Duration) error
}

// New creates a client. Nothing is sent until the first call.
func New(cfg config.Garmin) (*Client, error) {
	if cfg.APIURL == "" {
		cfg.APIURL = config.DefaultAPIURL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	hc := &http.Client{
		Timeout: cfg.Timeout,
		// Never follow redirects: the API key and bearer token must not be sent anywhere
		// but the configured URL.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Client{cfg: cfg, http: hc, Auth: newAuth(cfg, hc), sleep: sleepCtx}, nil
}

// APIURL is the API root requests go to.
func (c *Client) APIURL() string { return c.cfg.APIURL }

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Get fetches a path and decodes its JSON into out. Numbers are kept as json.Number so
// long IDs aren't rounded. An empty body leaves out untouched.
func (c *Client) Get(ctx context.Context, path string, q Query, out any) error {
	resp, err := c.send(ctx, path, q, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := readLimited(resp.Body, maxBody)
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 || out == nil {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("Garmin returned something that isn't JSON for %s", path)
	}
	return nil
}

// GetAny fetches a path and returns its decoded JSON: nil for an empty body.
func (c *Client) GetAny(ctx context.Context, path string, q Query) (any, error) {
	var out any
	if err := c.Get(ctx, path, q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Download fetches a binary file, such as an activity's original file (a ZIP).
func (c *Client) Download(ctx context.Context, path string) (*File, error) {
	resp, err := c.send(ctx, path, nil, "application/zip, application/x-zip-compressed, application/octet-stream")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := readLimited(resp.Body, maxFile)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("Garmin returned an empty file")
	}
	f := &File{Data: data, ContentType: resp.Header.Get("Content-Type")}
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil {
		f.Filename = params["filename"]
	}
	return f, nil
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the response is larger than %d MB; ask for a shorter date range", limit>>20)
	}
	return data, nil
}

// CleanPath checks an API path: it must start with one slash and have no "..", query,
// fragment or host, so a path can only ever reach the configured API.
func CleanPath(path string) (string, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return "", fmt.Errorf("the path must start with a single /, such as /sleep-service/sleep/dailySleep, got %q", path)
	}
	if strings.ContainsAny(path, "?#\\") {
		return "", errors.New("the path must not contain ?, # or \\; put query parameters in query")
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." || seg == "." {
			return "", errors.New("the path must not contain . or .. segments")
		}
	}
	for _, r := range path {
		if r <= ' ' || r == 0x7f || r > unicode.MaxASCII {
			return "", errors.New("the path must be plain ASCII without spaces")
		}
	}
	return path, nil
}

// send performs an authenticated GET. A 401 is retried once with a newly exchanged
// token (a token can stop working before it expires); 429 and brief server errors are
// retried after a wait.
func (c *Client) send(ctx context.Context, path string, q Query, accept string) (*http.Response, error) {
	path, err := CleanPath(path)
	if err != nil {
		return nil, err
	}
	target := c.cfg.APIURL + path
	if enc := q.Encode(); enc != "" {
		target += "?" + enc
	}
	reauthed := false
	for attempt := 0; ; attempt++ {
		tok, err := c.Auth.Token(ctx, false)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("Authorization", "Bearer "+tok)
		if c.cfg.UserAgent != "" {
			req.Header.Set("User-Agent", c.cfg.UserAgent)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("could not reach Garmin: %w", scrub(err))
		}
		if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
			return resp, nil
		}
		data, _ := readLimited(resp.Body, 1<<20)
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized && !reauthed {
			reauthed = true
			if _, err := c.Auth.Token(ctx, true); err != nil {
				return nil, err
			}
			continue
		}
		if retryable(resp.StatusCode) && attempt < maxRetries {
			delay := time.Duration(attempt+1) * 2 * time.Second
			if s, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && s > 0 {
				delay = min(time.Duration(s)*time.Second, maxRetryWait)
			}
			if err := c.sleep(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}
		return nil, &Error{Status: resp.StatusCode, Message: errorMessage(resp.StatusCode, data) + hint(resp.StatusCode)}
	}
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// errorMessage describes a failed response. Text quoted from Garmin is stripped of
// control characters and quotes and cut short, so it can't pass for garmin-mcp's own words.
func errorMessage(status int, data []byte) string {
	msg := fmt.Sprintf("Garmin returned HTTP %d", status)
	if text := http.StatusText(status); text != "" {
		msg += " " + text
	}
	detail := strings.TrimSpace(string(data))
	var obj map[string]any
	if json.Unmarshal(data, &obj) == nil {
		detail = ""
		for _, k := range []string{"message", "error", "errorMessage", "error_description", "detail"} {
			if s, ok := obj[k].(string); ok && s != "" {
				detail = s
				break
			}
		}
	} else if strings.HasPrefix(detail, "<") {
		detail = "" // an HTML error page says nothing useful
	}
	if detail = sanitize(detail); detail != "" {
		msg += " (Garmin said: " + detail + ")"
	}
	return msg + "."
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '"' || r == '`':
			b.WriteRune('\'')
		case unicode.IsControl(r):
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > 300 {
		out = out[:300] + "…"
	}
	return out
}

func hint(status int) string {
	switch status {
	case http.StatusBadRequest:
		return " Check the arguments: dates are YYYY-MM-DD, and some endpoints only accept a few weeks at a time, so try a shorter range."
	case http.StatusUnauthorized:
		return " The Personal API key may have expired or been deleted. Create a new one at https://connect.garmin.com/app/settings/personalApiToken."
	case http.StatusForbidden:
		return " The Personal API doesn't allow this for your key."
	case http.StatusNotFound:
		return " There may be no data for that date or ID, or the endpoint doesn't exist."
	case http.StatusTooManyRequests:
		return " Garmin's rate limit was hit. Wait a minute, and ask for fewer days or fewer calls."
	}
	return ""
}

// scrub removes the URL from a transport error, so an error never repeats query values.
func scrub(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
