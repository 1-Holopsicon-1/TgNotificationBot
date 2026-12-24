package alarm

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/clock"
	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

const (
	// tickPeriod is the alarm tick cadence, aligned to :00/:30 boundaries.
	tickPeriod = 30 * time.Second
	// staleThreshold is the cache age above which alarm messages carry the
	// stale-schedule warning.
	staleThreshold = 12 * time.Hour
	// fetchGateOpenMinute and fetchGateCloseMinute bound the daily fetch
	// gate, 07:00–22:30 Moscow time, in minutes since midnight. A tick loads
	// a schedule for a user without an active cycle only inside it. Lessons
	// run 09:00–21:40 and the largest offset is 60 minutes, so the first
	// window opens at 08:00 and the last deadline is 21:40; the gate keeps a
	// margin around that and leaves the network alone for the rest of the
	// day.
	fetchGateOpenMinute  = 7 * 60
	fetchGateCloseMinute = 22*60 + 30
)

// cacheSource is the schedule cache surface the Runner needs. *schedule.Cache
// implements it; tests inject a small counting fake.
type cacheSource interface {
	Get(ctx context.Context, group string) (*schedule.Schedule, time.Time, error)
	Age(group string) time.Duration
}

var _ cacheSource = (*schedule.Cache)(nil)

// Runner drives the alarm Engine on a 30-second tick aligned to minute
// boundaries and recovers alarm cycles across restarts.
type Runner struct {
	eng   *Engine
	cache cacheSource
	st    *store.Store
	cl    clock.Clock

	// after is the sleep hook; nil means time.After. Tests override it to make
	// Run deterministic.
	after func(time.Duration) <-chan time.Time

	stopOnce sync.Once
	stopCh   chan struct{}

	mu      sync.Mutex
	started bool
	doneCh  chan struct{}
}

// NewRunner returns a Runner wired to the shared Engine, schedule cache, store
// and clock. The Engine instance is shared with the telegram layer.
func NewRunner(eng *Engine, cache *schedule.Cache, st *store.Store, cl clock.Clock) *Runner {
	return newRunner(eng, cache, st, cl)
}

func newRunner(eng *Engine, cache cacheSource, st *store.Store, cl clock.Clock) *Runner {
	return &Runner{
		eng:    eng,
		cache:  cache,
		st:     st,
		cl:     cl,
		stopCh: make(chan struct{}),
	}
}

// Recover deletes alarm cycles whose deadline has already passed. Active
// cycles are kept untouched so they resume after a restart.
func (r *Runner) Recover(ctx context.Context) error {
	now := r.cl.Now()
	alarms, err := r.st.Alarms()
	if err != nil {
		return fmt.Errorf("recover alarms: %w", err)
	}
	var firstErr error
	for _, a := range alarms {
		if a.Deadline.Before(now) {
			if err := r.st.DeleteAlarm(a.ChatID); err != nil {
				slog.Error("recover alarms: delete expired failed", "chat_id", a.ChatID, "err", err)
				if firstErr == nil {
					firstErr = fmt.Errorf("recover alarm %d: %w", a.ChatID, err)
				}
			}
		}
	}
	return firstErr
}

// effectiveUser reloads the user row right before use so a tick never calls
// TickUser with a row older than the tick snapshot. It returns ok=false when
// the user was removed after the snapshot.
func (r *Runner) effectiveUser(u store.User) (store.User, bool, error) {
	fresh, ok, err := r.st.UserByChatID(u.ChatID)
	if err != nil {
		return store.User{}, false, err
	}
	if !ok {
		return store.User{}, false, nil
	}
	return fresh, true, nil
}

// tickOnce performs one full tick in two phases. Phase A advances every user
// with an active test cycle without touching the schedule cache (spec §6: a
// test never depends on the API), so a test is never delayed by a slow or
// failing schedule fetch. Phase B loads each needed group's schedule exactly
// once and advances the remaining users; outside the daily fetch gate no
// schedule is loaded at all. Errors are logged and do not abort the remaining
// users; the first error is returned.
//
// The time read at the start of the tick only plans the tick; it never
// reaches the engine. Every TickUser call gets the clock sampled right
// before it (tickUser), because a blocking fetch can cross a deadline and
// the engine must then decide by the current time.
func (r *Runner) tickOnce(ctx context.Context) error {
	gateOpen := fetchGateOpen(r.cl.Now())
	users, err := r.st.AllUsers()
	if err != nil {
		slog.Error("alarm tick: list users failed", "err", err)
		return err
	}

	groups := make(map[string]*groupState, len(users))
	var firstErr error

	// reload returns the user's row re-read right before use, so a tick never
	// calls TickUser with a row older than the current step. ok=false when
	// the user was removed after the snapshot or the row cannot be read.
	reload := func(snap store.User) (store.User, bool) {
		u, ok, uerr := r.effectiveUser(snap)
		if uerr != nil {
			slog.Error("alarm tick: reload user failed", "chat_id", snap.ChatID, "err", uerr)
			if firstErr == nil {
				firstErr = uerr
			}
		}
		return u, ok
	}

	// alarmOf reads the user's alarm row. ok=false when the row cannot be read.
	alarmOf := func(u store.User) (a store.Alarm, hasAlarm, ok bool) {
		var err error
		a, hasAlarm, err = r.st.AlarmByChat(u.ChatID)
		if err != nil {
			slog.Error("alarm tick: read alarm failed", "chat_id", u.ChatID, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			return store.Alarm{}, false, false
		}
		return a, hasAlarm, true
	}

	// advance ticks one user with a freshly sampled time and records the
	// first failure.
	advance := func(u store.User, g *groupState) {
		if err := r.tickUser(ctx, u, g); err != nil {
			slog.Error("alarm tick: tick user failed", "chat_id", u.ChatID, "group", u.GroupCode, "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	loadGroup := func(group string) *groupState {
		if g, ok := groups[group]; ok {
			return g
		}
		g := &groupState{}
		sched, fetchedAt, gerr := r.cache.Get(ctx, group)
		if gerr != nil {
			g.failed = true
			slog.Error("alarm tick: schedule fetch failed", "group", group, "err", gerr)
			if firstErr == nil {
				firstErr = gerr
			}
		} else {
			g.sched = sched
			g.fetchedAt = fetchedAt
			g.stale = r.cache.Age(group) > staleThreshold
		}
		groups[group] = g
		return g
	}

	// Phase A: test cycles never touch the schedule and must not wait behind
	// a slow or failing fetch, so they are advanced first.
	for _, snap := range users {
		u, ok := reload(snap)
		if !ok {
			continue
		}
		a, hasAlarm, ok := alarmOf(u)
		if !ok {
			continue
		}
		if hasAlarm && a.Test {
			advance(u, nil)
		}
	}

	// Phase B: everyone else. A schedule is loaded only for users who can
	// start a cycle (no active row, inside the gate) or whose active real
	// cycle still repeats (the message needs the lesson).
	for _, snap := range users {
		u, ok := reload(snap)
		if !ok {
			continue
		}
		a, hasAlarm, ok := alarmOf(u)
		if !ok {
			continue
		}
		if hasAlarm && a.Test {
			// Advanced in phase A.
			continue
		}
		if !gateOpen {
			// No window can open outside the gate and no real cycle can
			// outlive the last lesson end: a user without a cycle is skipped
			// without any network access, and an active real cycle is
			// advanced without a schedule so that only its expiry runs.
			if hasAlarm {
				advance(u, nil)
			}
			continue
		}
		g := loadGroup(u.GroupCode)
		if g.failed {
			continue
		}

		// Re-read immediately before TickUser so settings saved while the
		// schedule was fetched are applied in this tick and a user removed
		// meanwhile is skipped.
		fresh, ok := reload(u)
		if !ok {
			continue
		}
		if fresh.GroupCode != u.GroupCode {
			g = loadGroup(fresh.GroupCode)
			if g.failed {
				continue
			}
		}
		advance(fresh, g)
	}
	return firstErr
}

// groupState is one group's schedule as loaded by a tick. A group whose
// schedule could not be obtained is marked failed and its users are skipped.
type groupState struct {
	sched     *schedule.Schedule
	fetchedAt time.Time
	stale     bool
	failed    bool
}

// tickUser advances one user by the clock sampled right here, immediately
// before the engine call. g carries the group's schedule; nil runs the tick
// without one (test cycles, expiry outside the fetch gate).
func (r *Runner) tickUser(ctx context.Context, u store.User, g *groupState) error {
	var (
		sched     *schedule.Schedule
		fetchedAt time.Time
		stale     bool
	)
	if g != nil {
		sched, fetchedAt, stale = g.sched, g.fetchedAt, g.stale
	}
	return r.eng.TickUser(ctx, u, sched, stale, fetchedAt, r.cl.Now())
}

// fetchGateOpen reports whether t lies inside the daily fetch gate,
// 07:00–22:30 Moscow time, inclusive down to the whole minute.
func fetchGateOpen(t time.Time) bool {
	local := t.In(moscow)
	minutes := local.Hour()*60 + local.Minute()
	return fetchGateOpenMinute <= minutes && minutes <= fetchGateCloseMinute
}

// Run blocks and runs a tick at every :00/:30 boundary until ctx is canceled
// or Stop is called. Ticks are sequential, so a slow tick never overlaps the
// next one; the loop simply waits for the following boundary. Errors inside a
// tick are logged and never terminate the loop.
func (r *Runner) Run(ctx context.Context) {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return
	}
	r.started = true
	done := make(chan struct{})
	r.doneCh = done
	r.mu.Unlock()
	defer close(done)

	for {
		if !r.sleepUntilBoundary(ctx) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-r.stopCh:
			return
		default:
		}
		// Errors are already logged inside tickOnce; keep the loop alive.
		_ = r.tickOnce(ctx)
	}
}

// Stop signals the loop to exit (after the current tick, if one is running)
// and waits until Run has returned.
func (r *Runner) Stop() {
	r.stopOnce.Do(func() { close(r.stopCh) })

	r.mu.Lock()
	started, done := r.started, r.doneCh
	r.mu.Unlock()
	if started && done != nil {
		<-done
	}
}

// sleepUntilBoundary waits until the next 30-second boundary. It returns false
// when ctx is canceled or Stop was requested.
func (r *Runner) sleepUntilBoundary(ctx context.Context) bool {
	after := r.after
	if after == nil {
		after = time.After
	}
	timerCh := after(nextBoundaryDelay(r.cl.Now()))
	select {
	case <-timerCh:
		return true
	case <-ctx.Done():
		return false
	case <-r.stopCh:
		return false
	}
}

// nextBoundaryDelay returns the duration until the next :00/:30 boundary
// strictly after now. Truncate works on absolute time, and 30 seconds divides
// every whole-minute timezone offset, so the boundary is :00/:30 local too.
func nextBoundaryDelay(now time.Time) time.Duration {
	next := now.Truncate(tickPeriod).Add(tickPeriod)
	return next.Sub(now)
}
