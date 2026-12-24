package schedule

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	dmamiBaseURL   = "https://rasp.dmami.ru"
	dmamiReferer   = "https://rasp.dmami.ru/"
	dmamiUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	defaultTimeout = 10 * time.Second
	maxAttempts    = 3
)

// Client is a pure transport client for the dmami schedule API. It returns
// raw response bodies; decoding is Parse's job.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	// Backoff holds the pauses between retry attempts. The default is
	// 1s then 2s for three total attempts.
	Backoff []time.Duration
}

// NewClient returns a Client configured for the production dmami API with a
// 10 second timeout and 1s/2s retry backoff.
func NewClient() *Client {
	return &Client{
		BaseURL: dmamiBaseURL,
		HTTP:    &http.Client{Timeout: defaultTimeout},
		Backoff: []time.Duration{time.Second, 2 * time.Second},
	}
}

// Fetch loads the semester (session=0) and session (session=1) payloads for
// group. Each request gets its own retry cycle; if the semester request
// fails, Fetch returns immediately without requesting the session payload.
func (c *Client) Fetch(ctx context.Context, group string) (semRaw, sesRaw []byte, err error) {
	semRaw, err = c.doWithRetry(ctx, c.groupURL(group, 0))
	if err != nil {
		return nil, nil, fmt.Errorf("fetch dmami group %q session=0: %w", group, err)
	}
	sesRaw, err = c.doWithRetry(ctx, c.groupURL(group, 1))
	if err != nil {
		return nil, nil, fmt.Errorf("fetch dmami group %q session=1: %w", group, err)
	}
	return semRaw, sesRaw, nil
}

func (c *Client) groupURL(group string, session int) string {
	base := strings.TrimRight(c.BaseURL, "/")
	query := url.Values{}
	query.Set("group", group)
	query.Set("session", strconv.Itoa(session))
	return base + "/site/group?" + query.Encode()
}

// doWithRetry performs GET url up to maxAttempts times, retrying on network
// errors and any non-2xx HTTP status. Backoff is applied only between
// attempts and aborts early if ctx is cancelled.
func (c *Client) doWithRetry(ctx context.Context, url string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := c.doOnce(ctx, url)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if attempt == maxAttempts-1 {
			break
		}
		if err := sleepContext(ctx, c.backoffDelay(attempt)); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("after %d attempts: %w", maxAttempts, lastErr)
}

func (c *Client) doOnce(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", dmamiReferer)
	req.Header.Set("User-Agent", dmamiUserAgent)

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	return body, nil
}

func (c *Client) backoffDelay(failedAttempt int) time.Duration {
	if len(c.Backoff) == 0 {
		return 0
	}
	if failedAttempt < len(c.Backoff) {
		return c.Backoff[failedAttempt]
	}
	return c.Backoff[len(c.Backoff)-1]
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
