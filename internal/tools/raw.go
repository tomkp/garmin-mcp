package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/tomkp/garmin-mcp/internal/garmin"
)

func registerRaw(c *Context) {
	allowed := ""
	if len(c.RawAllow) > 0 {
		allowed = " Only paths under " + strings.Join(c.RawAllow, ", ") + " are allowed here."
	}
	add(c, Def{
		Toolset: "raw", Name: "garmin_api_get", Title: "Call a Personal API endpoint",
		Description: "An escape hatch: GET any endpoint of Garmin's Personal API that the other tools don't cover, such as one Garmin has added since. The API is read-only, so this can't change anything. " +
			"Give the path as Garmin's reference shows it (https://developer.garmin.com/gc-developer-program/personal/swagger-docs/), such as /sleep-service/sleep/dailySleep, and its parameters in query. Prefer the dedicated tools when one fits: they know each endpoint's limits." + allowed,
	}, func(ctx context.Context, a struct {
		Path  string            `json:"path" jsonschema:"The endpoint path, starting with /, without a query string"`
		Query map[string]string `json:"query,omitempty" jsonschema:"Query parameters, such as {\"date\": \"2026-08-24\"}"`
		ShapeArgs
	}) (any, error) {
		path, err := garmin.CleanPath(strings.TrimSpace(a.Path))
		if err != nil {
			return nil, err
		}
		if !c.RawAllowed(path) {
			return nil, fmt.Errorf("%s isn't allowed: this server only allows paths under %s (GARMIN_RAW_ALLOWED_PATHS)", path, strings.Join(c.RawAllow, ", "))
		}
		q := Q{}
		for k, v := range a.Query {
			q[k] = v
		}
		v, err := c.Client.GetAny(ctx, path, q)
		if err != nil {
			return nil, err
		}
		return a.shape(Obj{"path": path}, v, false), nil
	})
}
