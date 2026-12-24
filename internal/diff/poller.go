package diff

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/clock"
	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

// Notifier delivers plain text messages to a chat/thread. threadID > 0
// addresses a forum topic; 0 sends without a topic. The telegram layer
// implements it.
type Notifier interface {
	SendPlain(chatID, threadID int64, text string) error
}

// marks are the fixed daily poll times in Moscow time.
var marks = [...]struct{ hour, minute int }{
	{9, 0},
	{20, 0},
	{22, 0},
	{23, 0},
}

// moscow is the time zone used for poll marks. Moscow is UTC+3 all year, so
// the fixed zone fallback stays correct on systems without tzdata.
var moscow = func() *time.Location {
	if loc, err := time.LoadLocation("Europe/Moscow"); err == nil {
		return loc
	}
	return time.FixedZone("MSK", 3*60*60)
}()

// Poller periodically fetches group schedules, compares them with the stored
// canonical snapshot and notifies subscribed users of changes.
type Poller struct {
	cli   schedule.Fetcher
	st    *store.Store
	notif Notifier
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

// NewPoller returns a Poller wired to the schedule fetcher, store, notifier
// and clock.
func NewPoller(cli schedule.Fetcher, st *store.Store, notif Notifier, cl clock.Clock) *Poller {
	return &Poller{
		cli:    cli,
		st:     st,
		notif:  notif,
		cl:     cl,
		stopCh: make(chan struct{}),
	}
}

// nextMark returns the first fixed Moscow-time mark (09:00, 20:00, 22:00,
// 23:00) strictly after from. After the last mark of the day it rolls over to
// 09:00 the next day, so a suspended process jumps straight to the next future
// mark instead of replaying missed ones.
func (p *Poller) nextMark(from time.Time) time.Time {
	local := from.In(moscow)
	year, month, day := local.Date()
	for _, m := range marks {
		cand := time.Date(year, month, day, m.hour, m.minute, 0, 0, moscow)
		if cand.After(from) {
			return cand
		}
	}
	return time.Date(year, month, day+1, marks[0].hour, marks[0].minute, 0, 0, moscow)
}

// pollOnce runs one poll over every distinct group that has at least one
// diff-enabled user. Group failures are logged and do not abort the other
// groups; all errors are aggregated and returned at the end.
func (p *Poller) pollOnce(ctx context.Context) error {
	now := p.cl.Now()
	users, err := p.st.AllUsers()
	if err != nil {
		slog.Error("diff poll: list users failed", "err", err)
		return fmt.Errorf("list users: %w", err)
	}

	groupSet := make(map[string]struct{})
	for _, u := range users {
		if u.DiffEnabled {
			groupSet[u.GroupCode] = struct{}{}
		}
	}
	groups := make([]string, 0, len(groupSet))
	for g := range groupSet {
		groups = append(groups, g)
	}
	sort.Strings(groups)

	var errs []error
	for _, g := range groups {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if err := p.pollGroup(ctx, g, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (p *Poller) pollGroup(ctx context.Context, group string, now time.Time) error {
	semRaw, sesRaw, err := p.cli.Fetch(ctx, group)
	if err != nil {
		slog.Error("diff poll: fetch failed", "group", group, "err", err)
		return fmt.Errorf("fetch %q: %w", group, err)
	}
	parsed, err := schedule.Parse(group, semRaw, sesRaw)
	if err != nil {
		slog.Error("diff poll: parse failed", "group", group, "err", err)
		return fmt.Errorf("parse %q: %w", group, err)
	}
	if !parsed.Valid() {
		slog.Warn(fmt.Sprintf("schedule for %s is invalid, skipping diff", group), "group", group)
		return fmt.Errorf("invalid schedule for %q: skipping diff", group)
	}
	newCanon := Canonicalize(parsed)

	oldCanon, _, ok, err := p.st.Snapshot(group)
	if err != nil {
		slog.Error("diff poll: read snapshot failed", "group", group, "err", err)
		return fmt.Errorf("snapshot %q: %w", group, err)
	}
	if !ok {
		// First poll: seed the snapshot without notifying anyone.
		return p.saveState(group, newCanon, "", now)
	}

	changes, err := DiffCanon(oldCanon, newCanon)
	if err != nil {
		// An undecodable old snapshot is treated like a first poll: reset the
		// snapshot and stay silent.
		slog.Warn("diff poll: undecodable snapshot, treating as first poll", "group", group, "err", err)
		return p.saveState(group, newCanon, "", now)
	}
	if len(changes) == 0 {
		return p.saveState(group, newCanon, "", now)
	}

	text := Text(group, changes)
	recipients, err := p.st.UsersOfGroup(group)
	if err != nil {
		slog.Error("diff poll: list group users failed", "group", group, "err", err)
		return fmt.Errorf("users of %q: %w", group, err)
	}
	var sendErrs []error
	sent := 0
	for _, u := range recipients {
		if err := p.notif.SendPlain(u.ChatID, u.ThreadID, text); err != nil {
			slog.Error("diff poll: send failed", "group", group, "chat_id", u.ChatID, "thread_id", u.ThreadID, "err", err)
			sendErrs = append(sendErrs, fmt.Errorf("send %q to %d: %w", group, u.ChatID, err))
			continue
		}
		sent++
	}
	// When nobody was reached the old snapshot is kept: storing the new one
	// would drop the change for good, while the next poll re-detects it and
	// attempts the delivery again.
	if sent == 0 && len(sendErrs) > 0 {
		slog.Warn("diff poll: all sends failed, keeping previous snapshot to retry next poll", "group", group)
		return errors.Join(sendErrs...)
	}
	if err := p.saveState(group, newCanon, text, now); err != nil {
		sendErrs = append(sendErrs, err)
	}
	return errors.Join(sendErrs...)
}

// saveState stores the new snapshot and the last diff report text (empty when
// there were no changes) for group.
func (p *Poller) saveState(group, canon, diffText string, now time.Time) error {
	var errs []error
	if err := p.st.SaveSnapshot(group, canon, now); err != nil {
		slog.Error("diff poll: save snapshot failed", "group", group, "err", err)
		errs = append(errs, fmt.Errorf("save snapshot %q: %w", group, err))
	}
	if err := p.st.SaveLastDiff(group, diffText, now); err != nil {
		slog.Error("diff poll: save last diff failed", "group", group, "err", err)
		errs = append(errs, fmt.Errorf("save last diff %q: %w", group, err))
	}
	return errors.Join(errs...)
}

// Run blocks and polls once at every MSK mark until ctx is canceled or Stop is
// called. Polls are sequential, so a slow poll never overlaps the next one.
// Errors inside a poll are logged and never terminate the loop.
func (p *Poller) Run(ctx context.Context) {
	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	p.started = true
	done := make(chan struct{})
	p.doneCh = done
	p.mu.Unlock()
	defer close(done)

	for {
		if !p.sleepUntilMark(ctx) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-p.stopCh:
			return
		default:
		}
		// Errors are already logged inside pollOnce; keep the loop alive.
		_ = p.pollOnce(ctx)
	}
}

// Stop signals the loop to exit (after the current poll, if one is running)
// and waits until Run has returned.
func (p *Poller) Stop() {
	p.stopOnce.Do(func() { close(p.stopCh) })

	p.mu.Lock()
	started, done := p.started, p.doneCh
	p.mu.Unlock()
	if started && done != nil {
		<-done
	}
}

// sleepUntilMark waits until the next MSK mark. It returns false when ctx is
// canceled or Stop was requested.
func (p *Poller) sleepUntilMark(ctx context.Context) bool {
	after := p.after
	if after == nil {
		after = time.After
	}
	now := p.cl.Now()
	timerCh := after(p.nextMark(now).Sub(now))
	select {
	case <-timerCh:
		return true
	case <-ctx.Done():
		return false
	case <-p.stopCh:
		return false
	}
}
