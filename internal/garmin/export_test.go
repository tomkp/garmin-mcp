package garmin

import (
	"context"
	"time"
)

// SetSleep replaces the wait between retries, so tests don't wait.
func SetSleep(c *Client, fn func(context.Context, time.Duration) error) { c.sleep = fn }
