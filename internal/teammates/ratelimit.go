package teammates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// MaxWait is the longest one wait for GitHub's rate limit; a reset further
// off fails the build with ErrRateLimited instead.
const MaxWait = 2 * time.Minute

// maxWaits is how many times one call waits before giving up.
const maxWaits = 4

// ErrRateLimited means GitHub's rate limit wouldn't reset soon enough.
var ErrRateLimited = errors.New("GitHub's rate limit won't reset for a while")

// Sleep waits d or until ctx ends. Tests replace it.
var Sleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// now is the clock. Tests replace it.
var now = time.Now

type waitKey struct{}

// withWait tells the calls under ctx how to report a wait: "Waiting for
// GitHub's rate limit, continuing in 40s".
func withWait(ctx context.Context, report func(string)) context.Context {
	return context.WithValue(ctx, waitKey{}, report)
}

var rateLimitRE = regexp.MustCompile(`(?i)rate limit|RATE_LIMITED|abuse detection|HTTP 429|too many requests`)

// IsRateLimit reports whether an error from gh is one of GitHub's rate
// limits, primary or secondary.
func IsRateLimit(err error) bool {
	return err != nil && (errors.Is(err, ErrRateLimited) || rateLimitRE.MatchString(err.Error()))
}

// bucket is the rate-limit bucket a gh call draws on.
func bucket(args []string) string {
	for _, a := range args {
		switch {
		case a == "graphql":
			return "graphql"
		case strings.HasPrefix(a, "search/"):
			return "search"
		}
	}
	return "core"
}

// resetWait asks GitHub when a bucket resets. A secondary limit leaves
// requests to spare: then a minute, as GitHub asks.
func resetWait(ctx context.Context, b string) time.Duration {
	out, err := GH(ctx, "api", "rate_limit")
	if err != nil {
		return time.Minute
	}
	var r struct {
		Resources map[string]struct {
			Remaining int   `json:"remaining"`
			Reset     int64 `json:"reset"`
		} `json:"resources"`
	}
	if json.Unmarshal(out, &r) != nil {
		return time.Minute
	}
	res, ok := r.Resources[b]
	if !ok || res.Remaining > 0 {
		return time.Minute
	}
	d := time.Unix(res.Reset, 0).Sub(now()) + 2*time.Second
	if d < 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

// call runs gh, and when GitHub says to slow down, waits for the limit to
// reset (reporting it) and tries again, so a build keeps what it has.
func call(ctx context.Context, args ...string) ([]byte, error) {
	for waits, flaky := 0, 0; ; waits++ {
		out, err := GH(ctx, args...)
		// GitHub's 502, 503 and 504 pass: try again a little later.
		if err != nil && isTransient(err) && flaky < len(transientBackoff) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(transientBackoff[flaky]):
			}
			flaky++
			waits--
			continue
		}
		if err == nil || !IsRateLimit(err) {
			return out, err
		}
		d := resetWait(ctx, bucket(args))
		if d > MaxWait || waits >= maxWaits {
			return nil, fmt.Errorf("%w: %v", ErrRateLimited, err)
		}
		if report, ok := ctx.Value(waitKey{}).(func(string)); ok {
			report(fmt.Sprintf("Waiting for GitHub's rate limit, continuing in %ds", int(d.Round(time.Second).Seconds())))
		}
		if err := Sleep(ctx, d); err != nil {
			return nil, err
		}
	}
}

var (
	requestID = regexp.MustCompile(`(?i)[\s,(]*(request id|x-github-request-id)[: ]+[A-Za-z0-9:._-]+\)?`)
	timestamp = regexp.MustCompile(`(?i)[\s,(]*timestamp[: ]+[0-9TZ:.+ -]+(UTC)?\)?`)
	userID    = regexp.MustCompile(`(?i) for user id \d+`)
	ghPrefix  = regexp.MustCompile(`^(gh: ?)+`)
)

// Friendly says what went wrong in plain words, for the card: never raw
// gh output, request ids or timestamps.
func Friendly(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case errors.Is(err, context.Canceled):
		return "Stopped. Refresh to build it again."
	case IsRateLimit(err):
		return "GitHub asked Lasagna to slow down. Try again in a few minutes."
	case strings.Contains(low, "no github user") || strings.Contains(low, "could not resolve to a user"):
		return "Couldn't find that GitHub user."
	case strings.Contains(low, "gh auth login") || strings.Contains(low, "not logged") || strings.Contains(low, "authentication") ||
		strings.Contains(low, "bad credentials") || strings.Contains(low, "http 401"):
		return "gh isn't signed in: run gh auth login."
	case strings.Contains(low, "gh is not installed"):
		return "gh isn't installed: install the GitHub CLI and sign in with gh auth login."
	case strings.Contains(low, "claude is not installed"):
		return "Claude Code isn't installed, so the profile can't be summed up."
	case strings.HasPrefix(low, "claude"):
		return "Claude couldn't sum it up this time. Try again."
	case strings.Contains(low, "choose at least one repo") || strings.Contains(low, "learn from their"):
		return msg
	}
	msg = ghPrefix.ReplaceAllString(msg, "")
	msg = requestID.ReplaceAllString(msg, "")
	msg = timestamp.ReplaceAllString(msg, "")
	msg = userID.ReplaceAllString(msg, "")
	msg = strings.TrimRight(strings.TrimSpace(msg), ".,")
	if msg == "" {
		return "Couldn't read from GitHub. Try again."
	}
	return "Couldn't read from GitHub: " + oneLine(msg, 140) + "."
}

// transientBackoff is how long to wait before each retry of a request
// GitHub failed for a moment.
var transientBackoff = []time.Duration{time.Second, 3 * time.Second, 8 * time.Second}

// isTransient reports a GitHub error that's worth trying again.
func isTransient(err error) bool {
	m := err.Error()
	for _, code := range []string{"HTTP 502", "HTTP 503", "HTTP 504"} {
		if strings.Contains(m, code) {
			return true
		}
	}
	return false
}
