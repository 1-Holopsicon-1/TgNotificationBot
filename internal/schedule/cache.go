package schedule

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/clock"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

// cacheTTL is how long a cached schedule is considered fresh. Alarm checks
// require a fetch at most once an hour.
const cacheTTL = time.Hour

// fetchBackoff is how long a failed fetch of a group suppresses further
// fetch attempts for that group. Within the window Get serves the cached
// copy without contacting dmami again, so an outage costs at most one
// (slow, retried) attempt per period.
const fetchBackoff = 5 * time.Minute

// Fetcher retrieves the raw dmami payloads for a group. *Client implements it.
type Fetcher interface {
	Fetch(ctx context.Context, group string) (semRaw, sesRaw []byte, err error)
}

var _ Fetcher = (*Client)(nil)

type memEntry struct {
	sched     *Schedule
	fetchedAt time.Time
}

// Cache keeps parsed schedules in memory and raw payloads in SQLite, fetching
// from dmami only when the cached copy is older than an hour.
type Cache struct {
	cli Fetcher
	st  *store.Store
	cl  clock.Clock

	// failBackoff is the per-group pause after a failed fetch. Zero means
	// fetchBackoff; tests shorten it to keep the fake clock small.
	failBackoff time.Duration

	mu  sync.Mutex
	mem map[string]*memEntry
	// failedAt remembers, per group, when its last fetch failed.
	failedAt map[string]time.Time
}

// NewCache returns a Cache that fetches through cli, persists raw payloads in
// st and reads the current time from cl.
func NewCache(cli Fetcher, st *store.Store, cl clock.Clock) *Cache {
	return &Cache{
		cli:      cli,
		st:       st,
		cl:       cl,
		mem:      make(map[string]*memEntry),
		failedAt: make(map[string]time.Time),
	}
}

// errBackoff is reported when a group's last fetch failed recently and
// there is no cached copy to serve while the backoff lasts.
var errBackoff = errors.New("recent fetch failed, backing off")

// Get returns the parsed schedule for group and the time it was last fetched.
// A fresh in-memory or DB-cached copy is served without fetching; otherwise the
// payloads are fetched, parsed, saved to the DB and cached in memory. If the
// fetch fails but the DB has an older copy, that copy is returned with no
// error (degradation, spec §9); if the DB is empty too, the fetch error is
// returned.
//
// Memory and DB are read under the cache lock, but the fetch runs outside it,
// so a slow dmami never blocks another Get. A failed fetch puts the group on
// a backoff during which Get serves the stale copy (or fails with the fetch
// error when there is none) without contacting dmami again.
func (c *Cache) Get(ctx context.Context, group string) (*Schedule, time.Time, error) {
	now := c.cl.Now()

	c.mu.Lock()
	if e, ok := c.mem[group]; ok && isFresh(now, e.fetchedAt) {
		c.mu.Unlock()
		return e.sched, e.fetchedAt, nil
	}

	semRaw, sesRaw, dbAt, hasDB, err := c.st.ScheduleCache(group)
	if err != nil {
		c.mu.Unlock()
		return nil, time.Time{}, fmt.Errorf("load schedule cache %q: %w", group, err)
	}
	if hasDB && isFresh(now, dbAt) {
		sched, err := Parse(group, semRaw, sesRaw)
		if err != nil {
			c.mu.Unlock()
			return nil, time.Time{}, err
		}
		c.mem[group] = &memEntry{sched: sched, fetchedAt: dbAt}
		c.mu.Unlock()
		return sched, dbAt, nil
	}
	if failedAt, ok := c.failedAt[group]; ok && now.Sub(failedAt) < c.backoff() {
		// Still backing off after a recent failure: no network.
		sched, at, err := c.staleLocked(group, semRaw, sesRaw, dbAt, hasDB, errBackoff)
		c.mu.Unlock()
		return sched, at, err
	}
	c.mu.Unlock()

	fetchedSem, fetchedSes, fetchErr := c.cli.Fetch(ctx, group)

	// Take the lock again and re-check freshness: a concurrent Get may have
	// refreshed the group while this fetch was in flight. The copy stored
	// meanwhile is served as is and never overwritten by this fetch.
	c.mu.Lock()
	defer c.mu.Unlock()

	now = c.cl.Now()
	if e, ok := c.mem[group]; ok && isFresh(now, e.fetchedAt) {
		return e.sched, e.fetchedAt, nil
	}
	if fetchErr != nil {
		c.failedAt[group] = now
		return c.staleLocked(group, semRaw, sesRaw, dbAt, hasDB, fetchErr)
	}

	sched, err := Parse(group, fetchedSem, fetchedSes)
	if err != nil {
		return nil, time.Time{}, err
	}
	fetchedAt := c.cl.Now()
	if err := c.st.SaveScheduleCache(group, fetchedSem, fetchedSes, fetchedAt); err != nil {
		return nil, time.Time{}, err
	}
	delete(c.failedAt, group)
	c.mem[group] = &memEntry{sched: sched, fetchedAt: fetchedAt}
	return sched, fetchedAt, nil
}

// staleLocked serves the offline copy of group's schedule from the payloads
// read from the DB before the fetch attempt, caching it in memory unless a
// newer entry is already there. Without a DB copy cause is returned as the
// error. c.mu must be held.
func (c *Cache) staleLocked(group string, semRaw, sesRaw []byte, dbAt time.Time, hasDB bool, cause error) (*Schedule, time.Time, error) {
	if !hasDB {
		return nil, time.Time{}, fmt.Errorf("fetch schedule %q: %w", group, cause)
	}
	sched, err := Parse(group, semRaw, sesRaw)
	if err != nil {
		return nil, time.Time{}, err
	}
	if e, ok := c.mem[group]; !ok || dbAt.After(e.fetchedAt) {
		c.mem[group] = &memEntry{sched: sched, fetchedAt: dbAt}
	}
	return sched, dbAt, nil
}

// Age reports how long ago group's schedule was fetched, or 0 when the group
// has no in-memory entry.
func (c *Cache) Age(group string) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.mem[group]
	if !ok {
		return 0
	}
	return c.cl.Now().Sub(e.fetchedAt)
}

func isFresh(now, fetchedAt time.Time) bool {
	return now.Sub(fetchedAt) <= cacheTTL
}

// backoff returns the per-group pause after a failed fetch.
func (c *Cache) backoff() time.Duration {
	if c.failBackoff > 0 {
		return c.failBackoff
	}
	return fetchBackoff
}
