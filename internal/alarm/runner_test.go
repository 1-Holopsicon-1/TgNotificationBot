package alarm

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

// t8Clock is a manually advanced fake clock.
type t8Clock struct{ now time.Time }

func (c *t8Clock) Now() time.Time { return c.now }

// t8Cache is a tiny cacheSource with a Get counter.
type t8Cache struct {
	mu         sync.Mutex
	gets       int
	byGroup    map[string]int
	sched      *schedule.Schedule
	perGroup   map[string]*schedule.Schedule
	errByGroup map[string]error
	fetchedAt  time.Time
	age        time.Duration
	err        error
	// onGet, when set, runs inside Get before returning (tests use it to hold
	// or advance the clock during a tick).
	onGet func()
}

func (c *t8Cache) Get(ctx context.Context, group string) (*schedule.Schedule, time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gets++
	if c.byGroup == nil {
		c.byGroup = map[string]int{}
	}
	c.byGroup[group]++
	if c.onGet != nil {
		c.onGet()
	}
	if err := c.errByGroup[group]; err != nil {
		return nil, time.Time{}, err
	}
	if c.err != nil {
		return nil, time.Time{}, c.err
	}
	if s, ok := c.perGroup[group]; ok {
		return s, c.fetchedAt, nil
	}
	return c.sched, c.fetchedAt, nil
}

func (c *t8Cache) Age(group string) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.age
}

func (c *t8Cache) totalGets() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gets
}

func t8Upsert(t *testing.T, st *store.Store, u store.User) {
	t.Helper()
	if err := st.UpsertUser(u); err != nil {
		t.Fatalf("UpsertUser(%d) error = %v", u.ChatID, err)
	}
}

// (a) Three users of one group -> cache.Get is called once per tick.
func TestRunnerTickOnceFetchesScheduleOncePerGroup(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 10, 0)}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	fc := &t8Cache{sched: sched, fetchedAt: cl.now}

	users := []store.User{
		t7User("first", 10),
		t7User("first", 10),
		t7User("first", 10),
	}
	for i := range users {
		users[i].ChatID = int64(1001 + i)
		t8Upsert(t, st, users[i])
	}

	r := newRunner(eng, fc, st, cl)
	if err := r.tickOnce(context.Background()); err != nil {
		t.Fatalf("tickOnce() error = %v", err)
	}

	if got := fc.totalGets(); got != 1 {
		t.Errorf("cache.Get calls = %d, want 1", got)
	}
	for _, u := range users {
		if n := len(send.forChat(u.ChatID)); n != 1 {
			t.Errorf("chat %d messages = %d, want 1", u.ChatID, n)
		}
	}
}

func TestRunnerTickOnceFetchesOncePerDistinctGroup(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 5, 0)}
	eng := &Engine{St: st, Send: &t7Sender{}, Cl: cl}
	fc := &t8Cache{sched: t7Sched(nil), fetchedAt: cl.now}

	u1 := t7User("first", 10)
	u1.ChatID = 1001
	u1.GroupCode = "241-337"
	u2 := t7User("first", 10)
	u2.ChatID = 1002
	u2.GroupCode = "241-338"
	u3 := t7User("first", 10)
	u3.ChatID = 1003
	u3.GroupCode = "241-337"
	for _, u := range []store.User{u1, u2, u3} {
		t8Upsert(t, st, u)
	}

	r := newRunner(eng, fc, st, cl)
	if err := r.tickOnce(context.Background()); err != nil {
		t.Fatalf("tickOnce() error = %v", err)
	}
	if got := fc.totalGets(); got != 2 {
		t.Errorf("cache.Get calls = %d, want 2", got)
	}
	if got := fc.byGroup["241-337"]; got != 1 {
		t.Errorf("cache.Get(241-337) = %d, want 1", got)
	}
	if got := fc.byGroup["241-338"]; got != 1 {
		t.Errorf("cache.Get(241-338) = %d, want 1", got)
	}
}

// (b) Recover deletes expired alarms and keeps active ones.
func TestRunnerRecoverDeletesExpiredKeepsActive(t *testing.T) {
	st := t7NewStore(t)
	now := t7Time(2026, 12, 23, 12, 0, 0)
	cl := &t8Clock{now: now}
	eng := &Engine{St: st, Send: &t7Sender{}, Cl: cl}
	r := newRunner(eng, &t8Cache{}, st, cl)

	expired := store.Alarm{
		ChatID:     1,
		NextFireAt: now.Add(-10 * time.Minute),
		Deadline:   now.Add(-time.Second),
		AckToken:   "a-1",
	}
	active := store.Alarm{
		ChatID:     2,
		NextFireAt: now.Add(time.Minute),
		Deadline:   now.Add(time.Hour),
		AckToken:   "a-2",
	}
	if err := st.SaveAlarm(expired); err != nil {
		t.Fatalf("SaveAlarm(expired) error = %v", err)
	}
	if err := st.SaveAlarm(active); err != nil {
		t.Fatalf("SaveAlarm(active) error = %v", err)
	}

	if err := r.Recover(context.Background()); err != nil {
		t.Fatalf("Recover() error = %v", err)
	}
	if _, ok, err := st.AlarmByChat(expired.ChatID); err != nil || ok {
		t.Errorf("expired alarm after Recover = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	if _, ok, err := st.AlarmByChat(active.ChatID); err != nil || !ok {
		t.Errorf("active alarm after Recover = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
}

// (c) StartTestCycle delay=60s: after 2 ticks (60s) one test message;
// DeleteAlarm (ack) stops further sends; deadline +3m auto-expires it.
func TestRunnerTestCycleLifecycle(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 0)}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	fc := &t8Cache{sched: t7Sched(nil), fetchedAt: cl.now}
	u := t7User("first", 10)
	t8Upsert(t, st, u)

	r := newRunner(eng, fc, st, cl)
	ctx := context.Background()

	if err := eng.StartTestCycle(u, 60*time.Second, cl.now); err != nil {
		t.Fatalf("StartTestCycle() error = %v", err)
	}

	// Tick 1 at +30s: before NextFireAt, nothing sent.
	cl.now = cl.now.Add(30 * time.Second)
	if err := r.tickOnce(ctx); err != nil {
		t.Fatalf("tickOnce(+30s) error = %v", err)
	}
	if n := len(send.forChat(u.ChatID)); n != 0 {
		t.Fatalf("messages at +30s = %d, want 0", n)
	}

	// Tick 2 at +60s: NextFireAt reached, exactly one test message.
	cl.now = cl.now.Add(30 * time.Second)
	if err := r.tickOnce(ctx); err != nil {
		t.Fatalf("tickOnce(+60s) error = %v", err)
	}
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("messages at +60s = %d, want 1", len(msgs))
	}
	wantTest := "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 3 мин"
	if msgs[0].text != wantTest {
		t.Errorf("test text = %q, want %q", msgs[0].text, wantTest)
	}

	// Ack via DeleteAlarm: no further sends.
	if err := st.DeleteAlarm(u.ChatID); err != nil {
		t.Fatalf("DeleteAlarm() error = %v", err)
	}
	for i := 0; i < 2; i++ {
		cl.now = cl.now.Add(30 * time.Second)
		if err := r.tickOnce(ctx); err != nil {
			t.Fatalf("tickOnce(after ack) error = %v", err)
		}
	}
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after ack = %d, want 1", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after ack = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// New test cycle: deadline at start+60s+3m auto-expires without sending at deadline.
	base := len(send.forChat(u.ChatID))
	start := cl.now
	if err := eng.StartTestCycle(u, 60*time.Second, start); err != nil {
		t.Fatalf("StartTestCycle() second error = %v", err)
	}
	// First fire at start+60s sends.
	cl.now = start.Add(60 * time.Second)
	if err := r.tickOnce(ctx); err != nil {
		t.Fatalf("tickOnce(test fire) error = %v", err)
	}
	if n := len(send.forChat(u.ChatID)); n != base+1 {
		t.Fatalf("messages at test fire = %d, want %d", n, base+1)
	}
	// At deadline start+60s+3m: auto-deleted, no send.
	cl.now = start.Add(60*time.Second + 3*time.Minute)
	if err := r.tickOnce(ctx); err != nil {
		t.Fatalf("tickOnce(test deadline) error = %v", err)
	}
	if n := len(send.forChat(u.ChatID)); n != base+1 {
		t.Fatalf("messages at test deadline = %d, want %d (no send)", n, base+1)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat at test deadline = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

// (d) tickOnce tolerates a DB error: no panic, returns an error.
func TestRunnerTickOnceDBErrorDoesNotPanic(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 0)}
	eng := &Engine{St: st, Send: &t7Sender{}, Cl: cl}
	u := t7User("first", 10)
	t8Upsert(t, st, u)

	r := newRunner(eng, &t8Cache{sched: t7Sched(nil), fetchedAt: cl.now}, st, cl)
	if err := st.Close(); err != nil {
		t.Fatalf("st.Close() error = %v", err)
	}

	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("tickOnce panicked on DB error: %v", p)
			}
		}()
		if err := r.tickOnce(context.Background()); err == nil {
			t.Error("tickOnce() with closed store error = nil, want non-nil")
		}
	}()
}

// Run waits until the next :00/:30 boundary and Stop exits promptly.
func TestRunnerRunStopsGracefullyAndAlignsToBoundary(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 10)}
	eng := &Engine{St: st, Send: &t7Sender{}, Cl: cl}
	r := newRunner(eng, &t8Cache{sched: t7Sched(nil), fetchedAt: cl.now}, st, cl)

	delays := make(chan time.Duration, 1)
	never := make(chan time.Time)
	r.after = func(d time.Duration) <-chan time.Time {
		select {
		case delays <- d:
		default:
		}
		return never
	}

	done := make(chan struct{})
	go func() {
		r.Run(context.Background())
		close(done)
	}()

	select {
	case d := <-delays:
		if want := 20 * time.Second; d != want {
			t.Errorf("first wait delay = %v, want %v (to 12:00:30)", d, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not schedule first tick")
	}

	stopped := make(chan struct{})
	go func() {
		r.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() did not return")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not exit after Stop()")
	}
}

func TestRunnerRunExitsOnContextCancel(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 30)}
	eng := &Engine{St: st, Send: &t7Sender{}, Cl: cl}
	r := newRunner(eng, &t8Cache{sched: t7Sched(nil), fetchedAt: cl.now}, st, cl)

	delays := make(chan time.Duration, 1)
	never := make(chan time.Time)
	r.after = func(d time.Duration) <-chan time.Time {
		select {
		case delays <- d:
		default:
		}
		return never
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()

	select {
	case d := <-delays:
		if want := 30 * time.Second; d != want {
			t.Errorf("wait delay at exact boundary = %v, want %v", d, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not schedule first tick")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not exit after context cancel")
	}
}

// The concrete *schedule.Cache satisfies cacheSource.
func TestRunnerCacheSourceContract(t *testing.T) {
	var _ cacheSource = (*schedule.Cache)(nil)
}

// Stale propagation: a cache older than 12h adds the warning suffix with the
// fetchedAt timestamp to the sent message.
func TestRunnerTickOnceStaleScheduleWarning(t *testing.T) {
	st := t7NewStore(t)
	now := t7Time(2026, 12, 23, 12, 10, 0)
	cl := &t8Clock{now: now}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	staleFrom := time.Date(2026, 12, 23, 6, 5, 0, 0, time.UTC) // 09:05 MSK
	fc := &t8Cache{sched: sched, fetchedAt: staleFrom, age: 13 * time.Hour}
	u := t7User("first", 10)
	t8Upsert(t, st, u)

	r := newRunner(eng, fc, st, cl)
	if err := r.tickOnce(context.Background()); err != nil {
		t.Fatalf("tickOnce() error = %v", err)
	}
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("messages = %d, want 1", len(msgs))
	}
	base := CycleText(false, true, u.GroupCode, sched.LessonsOn(now)[0], u.OffsetMin, now)
	want := base + " ⚠ данные от 09:05 МСК\n"
	if msgs[0].text != want {
		t.Errorf("stale text = %q, want %q", msgs[0].text, want)
	}
}

// A failed group's users are skipped while users of healthy groups still get
// their alarms; the tick returns the fetch error.
func TestRunnerTickOnceFailedGroupIsolated(t *testing.T) {
	st := t7NewStore(t)
	now := t7Time(2026, 12, 23, 12, 10, 0)
	cl := &t8Clock{now: now}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	fetchErr := errors.New("dmami down")
	fc := &t8Cache{
		sched:      sched,
		fetchedAt:  now,
		errByGroup: map[string]error{"bad-group": fetchErr},
	}
	good := t7User("first", 10)
	good.ChatID = 1001
	good.GroupCode = "good-group"
	bad := t7User("first", 10)
	bad.ChatID = 1002
	bad.GroupCode = "bad-group"
	t8Upsert(t, st, good)
	t8Upsert(t, st, bad)

	r := newRunner(eng, fc, st, cl)
	err := r.tickOnce(context.Background())
	if !errors.Is(err, fetchErr) {
		t.Errorf("tickOnce() error = %v, want wrapping %v", err, fetchErr)
	}
	if n := len(send.forChat(good.ChatID)); n != 1 {
		t.Errorf("healthy group messages = %d, want 1", n)
	}
	if n := len(send.forChat(bad.ChatID)); n != 0 {
		t.Errorf("failed group messages = %d, want 0", n)
	}
}

// Run actually executes a tick, and Stop waits for an in-flight tick to finish
// before returning.
func TestRunnerRunExecutesTickAndStopWaitsForInFlightTick(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 10, 10)}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	u := t7User("first", 10)
	t8Upsert(t, st, u)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	fc := &t8Cache{
		sched:     sched,
		fetchedAt: cl.now,
		onGet: func() {
			entered <- struct{}{}
			<-release
		},
	}
	r := newRunner(eng, fc, st, cl)

	fired := make(chan time.Time)
	close(fired)
	never := make(chan time.Time)
	delays := make(chan time.Duration, 4)
	calls := 0
	r.after = func(d time.Duration) <-chan time.Time {
		delays <- d
		calls++
		if calls == 1 {
			return fired
		}
		return never
	}

	done := make(chan struct{})
	go func() {
		r.Run(context.Background())
		close(done)
	}()

	select {
	case d := <-delays:
		if want := 20 * time.Second; d != want {
			t.Errorf("first wait delay = %v, want %v (to 12:10:30)", d, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not schedule first tick")
	}

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not execute tick")
	}

	// Tick is in flight (blocked in cache.Get): Stop must wait for it.
	stopped := make(chan struct{})
	go func() {
		r.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop() returned while tick was still in flight")
	case <-time.After(100 * time.Millisecond):
	}
	if n := len(send.forChat(u.ChatID)); n != 0 {
		t.Fatalf("messages while tick in flight = %d, want 0", n)
	}

	close(release)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() did not return after tick finished")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not exit after Stop()")
	}
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Errorf("messages after tick finished = %d, want 1 (tick executed)", n)
	}
}

// A tick overrunning its boundary advances the clock past the next boundary;
// Run then requests the delay to the following boundary (skipped tick).
func TestRunnerRunOverrunSkipsMissedBoundary(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 30)}
	eng := &Engine{St: st, Send: &t7Sender{}, Cl: cl}
	u := t7User("first", 10)
	t8Upsert(t, st, u)
	fc := &t8Cache{
		sched:     t7Sched(nil),
		fetchedAt: cl.now,
		onGet: func() {
			// Tick runs 45s: 12:00:30 -> 12:01:15, past the 12:01:00 boundary.
			cl.now = cl.now.Add(45 * time.Second)
		},
	}
	r := newRunner(eng, fc, st, cl)

	fired := make(chan time.Time)
	close(fired)
	never := make(chan time.Time)
	delays := make(chan time.Duration, 4)
	calls := 0
	r.after = func(d time.Duration) <-chan time.Time {
		delays <- d
		calls++
		if calls == 1 {
			return fired
		}
		return never
	}

	done := make(chan struct{})
	go func() {
		r.Run(context.Background())
		close(done)
	}()

	select {
	case d := <-delays:
		if want := 30 * time.Second; d != want {
			t.Errorf("first wait delay = %v, want %v", d, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not schedule first tick")
	}
	select {
	case d := <-delays:
		if want := 15 * time.Second; d != want {
			t.Errorf("post-overrun wait delay = %v, want %v (to 12:01:30, skipping 12:01:00)", d, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not request next delay after overrun tick")
	}

	r.Stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not exit after Stop()")
	}
}

// Recover propagates a wrapped error when the store is unavailable.
func TestRunnerRecoverStoreErrorWrapped(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 0)}
	eng := &Engine{St: st, Send: &t7Sender{}, Cl: cl}
	r := newRunner(eng, &t8Cache{}, st, cl)
	if err := st.Close(); err != nil {
		t.Fatalf("st.Close() error = %v", err)
	}
	err := r.Recover(context.Background())
	if err == nil {
		t.Fatal("Recover() with closed store error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "recover alarms") {
		t.Errorf("Recover() error = %q, want wrapped context %q", err, "recover alarms")
	}
}

func TestRunnerEffectiveUserReloadsAndDetectsRemoved(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 10, 0)}
	r := newRunner(&Engine{St: st, Send: &t7Sender{}, Cl: cl}, &t8Cache{}, st, cl)

	stale := t7User("first", 10)
	if _, ok, err := r.effectiveUser(stale); err != nil || ok {
		t.Fatalf("effectiveUser(missing) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	fresh := t7User("first", 60)
	fresh.Mode = "all"
	fresh.DiffEnabled = false
	t8Upsert(t, st, fresh)

	got, ok, err := r.effectiveUser(stale)
	if err != nil || !ok {
		t.Fatalf("effectiveUser(saved) = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	if got.OffsetMin != 60 || got.Mode != "all" || got.DiffEnabled || got.GroupCode != fresh.GroupCode {
		t.Errorf("effectiveUser() = %+v, want fresh row %+v", got, fresh)
	}
}

func TestRunnerTickOnceReloadsUserBeforeTickUser(t *testing.T) {
	st := t7NewStore(t)
	now := t7Time(2026, 12, 23, 12, 10, 0)
	cl := &t8Clock{now: now}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	// Offset 5 opens the window at 12:15, so the snapshot alone would not fire
	// at 12:10. The row is updated to offset 60 during cache.Get, which is
	// between the tick snapshot and TickUser.
	u := t7User("first", 5)
	t8Upsert(t, st, u)
	fc := &t8Cache{
		sched:     sched,
		fetchedAt: now,
		onGet: func() {
			updated := u
			updated.OffsetMin = 60
			if err := st.UpsertUser(updated); err != nil {
				t.Errorf("UpsertUser during fetch: %v", err)
			}
		},
	}

	r := newRunner(eng, fc, st, cl)
	if err := r.tickOnce(context.Background()); err != nil {
		t.Fatalf("tickOnce() error = %v", err)
	}
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("messages = %d, want 1 (fresh user offset 60 opened the window)", len(msgs))
	}
	if !strings.Contains(msgs[0].text, "пара 3 в 12:20") {
		t.Errorf("message text = %q, want slot 3 at 12:20", msgs[0].text)
	}
}

// The engine decides by the time sampled right before TickUser, never by the
// tick-start snapshot: a schedule fetch that blocks past a deadline or past
// a whole alarm window must end or skip the cycle, not send with a time that
// is already expired.
func TestRunnerTickOnceUsesFreshTimeAfterSlowFetch(t *testing.T) {
	t.Run("active cycle deadline crossed during fetch", func(t *testing.T) {
		st := t7NewStore(t)
		now := t7Time(2026, 12, 23, 12, 10, 0)
		cl := &t8Clock{now: now}
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: cl}
		u := t7User("first", 10)
		t8Upsert(t, st, u)
		// A repeat is due now; the cycle ends 20 s later.
		if err := st.SaveAlarm(store.Alarm{
			ChatID:     u.ChatID,
			DayDate:    time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC),
			Slot:       3,
			NextFireAt: now,
			Deadline:   now.Add(20 * time.Second),
			AckToken:   "a-1001-3-1",
		}); err != nil {
			t.Fatalf("SaveAlarm() error = %v", err)
		}
		sched := t7Sched(map[string]map[string]schedule.Lesson{
			"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
		})
		fc := &t8Cache{
			sched:     sched,
			fetchedAt: now,
			onGet: func() {
				// The fetch blocks past the deadline.
				cl.now = cl.now.Add(30 * time.Second)
			},
		}

		r := newRunner(eng, fc, st, cl)
		if err := r.tickOnce(context.Background()); err != nil {
			t.Fatalf("tickOnce() error = %v", err)
		}
		if n := len(send.forChat(u.ChatID)); n != 0 {
			t.Fatalf("messages = %d, want 0 (deadline passed during the fetch)", n)
		}
		if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
			t.Fatalf("alarm after tick = (ok=%v, err=%v), want (false, nil) (cycle expired)", ok, err)
		}
	})

	t.Run("target window missed during fetch", func(t *testing.T) {
		st := t7NewStore(t)
		now := t7Time(2026, 12, 23, 12, 10, 0)
		cl := &t8Clock{now: now}
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: cl}
		u := t7User("first", 10)
		t8Upsert(t, st, u)
		sched := t7Sched(map[string]map[string]schedule.Lesson{
			"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
		})
		fc := &t8Cache{
			sched:     sched,
			fetchedAt: now,
			onGet: func() {
				// The fetch blocks past the lesson end (13:50).
				cl.now = cl.now.Add(2 * time.Hour)
			},
		}

		r := newRunner(eng, fc, st, cl)
		if err := r.tickOnce(context.Background()); err != nil {
			t.Fatalf("tickOnce() error = %v", err)
		}
		if n := len(send.forChat(u.ChatID)); n != 0 {
			t.Fatalf("messages = %d, want 0 (window closed during the fetch)", n)
		}
		if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
			t.Fatalf("alarm after tick = (ok=%v, err=%v), want (false, nil)", ok, err)
		}
	})
}

// A test cycle never depends on the schedule (spec §6): it keeps ticking
// while dmami is unavailable, without a single cache access and without a
// tick error.
func TestRunnerTickOnceTestCycleNeedsNoSchedule(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 0)}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	u := t7User("first", 10)
	t8Upsert(t, st, u)
	// dmami is down and nothing is cached.
	fc := &t8Cache{err: errors.New("dmami down")}
	r := newRunner(eng, fc, st, cl)
	ctx := context.Background()

	if err := eng.StartTestCycle(u, 60*time.Second, cl.now); err != nil {
		t.Fatalf("StartTestCycle() error = %v", err)
	}

	cl.now = cl.now.Add(60 * time.Second)
	if err := r.tickOnce(ctx); err != nil {
		t.Fatalf("tickOnce() error = %v, want nil", err)
	}
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("test messages = %d, want 1", len(msgs))
	}
	wantTest := "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 3 мин"
	if msgs[0].text != wantTest {
		t.Errorf("test text = %q, want %q", msgs[0].text, wantTest)
	}
	if got := fc.totalGets(); got != 0 {
		t.Errorf("cache.Get calls = %d, want 0 (a test cycle needs no schedule)", got)
	}
}

// Outside the daily fetch gate (07:00–22:30 MSK) a user without a cycle is
// skipped without touching the schedule cache; inside it the schedule is
// loaded once per tick.
func TestRunnerTickOnceFetchGate(t *testing.T) {
	cases := []struct {
		name      string
		clock     time.Time
		wantCalls int
	}{
		{"before 07:00 MSK", t7Time(2026, 12, 23, 6, 59, 59), 0},
		{"07:00 MSK opens the gate", t7Time(2026, 12, 23, 7, 0, 0), 1},
		{"midday", t7Time(2026, 12, 23, 12, 10, 0), 1},
		{"22:30 MSK still inside", t7Time(2026, 12, 23, 22, 30, 0), 1},
		{"22:30:59 MSK is the same gate minute", t7Time(2026, 12, 23, 22, 30, 59), 1},
		{"after 22:30 MSK", t7Time(2026, 12, 23, 22, 31, 0), 0},
		{"late night", t7Time(2026, 12, 23, 23, 59, 0), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := t7NewStore(t)
			cl := &t8Clock{now: tc.clock}
			send := &t7Sender{}
			eng := &Engine{St: st, Send: send, Cl: cl}
			u := t7User("first", 60)
			t8Upsert(t, st, u)
			// A first lesson at 09:00 would open its window at 08:00.
			sched := t7Sched(map[string]map[string]schedule.Lesson{
				"3": {"1": t7Lesson("Первая пара", "А")},
			})
			fc := &t8Cache{sched: sched, fetchedAt: cl.now}
			r := newRunner(eng, fc, st, cl)

			if err := r.tickOnce(context.Background()); err != nil {
				t.Fatalf("tickOnce() error = %v", err)
			}
			if got := fc.totalGets(); got != tc.wantCalls {
				t.Errorf("cache.Get calls = %d, want %d", got, tc.wantCalls)
			}
			if n := len(send.forChat(u.ChatID)); n != 0 {
				t.Errorf("messages = %d, want 0 (no window is open at %s)", n, tc.clock)
			}
		})
	}
}

// An active real cycle found outside the gate can only have expired (the
// last lesson ends at 21:40): the tick removes it without loading a schedule.
func TestRunnerTickOnceOutsideGateExpiresActiveCycleWithoutFetch(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 23, 0, 0)}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	u := t7User("first", 10)
	t8Upsert(t, st, u)
	if err := st.SaveAlarm(store.Alarm{
		ChatID:     u.ChatID,
		DayDate:    time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC),
		Slot:       7,
		NextFireAt: t7Time(2026, 12, 23, 21, 39, 0),
		Deadline:   t7Time(2026, 12, 23, 21, 40, 0),
		AckToken:   "a-1001-7-1",
	}); err != nil {
		t.Fatalf("SaveAlarm() error = %v", err)
	}
	// dmami is down: a load would fail and skip the user.
	fc := &t8Cache{err: errors.New("dmami down")}
	r := newRunner(eng, fc, st, cl)

	if err := r.tickOnce(context.Background()); err != nil {
		t.Fatalf("tickOnce() error = %v, want nil", err)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("alarm after tick = (ok=%v, err=%v), want (false, nil) (expired)", ok, err)
	}
	if got := fc.totalGets(); got != 0 {
		t.Errorf("cache.Get calls = %d, want 0", got)
	}
	if n := len(send.forChat(u.ChatID)); n != 0 {
		t.Errorf("messages = %d, want 0", n)
	}
}

// Inside the gate an active real cycle is ticked with its schedule, so its
// repeat message still renders the lesson and the cycle keeps running.
func TestRunnerTickOnceActiveCycleInsideGateUsesSchedule(t *testing.T) {
	st := t7NewStore(t)
	now := t7Time(2026, 12, 23, 12, 11, 0)
	cl := &t8Clock{now: now}
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: cl}
	u := t7User("first", 10)
	t8Upsert(t, st, u)
	// A cycle created at 12:10 whose repeat is due now.
	if err := st.SaveAlarm(store.Alarm{
		ChatID:     u.ChatID,
		DayDate:    time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC),
		Slot:       3,
		NextFireAt: now,
		Deadline:   t7Time(2026, 12, 23, 13, 50, 0),
		AckToken:   "a-1001-3-1",
	}); err != nil {
		t.Fatalf("SaveAlarm() error = %v", err)
	}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	fc := &t8Cache{sched: sched, fetchedAt: now}
	r := newRunner(eng, fc, st, cl)

	if err := r.tickOnce(context.Background()); err != nil {
		t.Fatalf("tickOnce() error = %v", err)
	}
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("repeat messages = %d, want 1", len(msgs))
	}
	if !strings.Contains(msgs[0].text, "пара 3 в 12:20") {
		t.Errorf("repeat text = %q, want the slot 3 lesson", msgs[0].text)
	}
	if got := fc.totalGets(); got != 1 {
		t.Errorf("cache.Get calls = %d, want 1 (schedule loaded for the active cycle)", got)
	}
	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("alarm after tick = (ok=%v, err=%v), want (true, nil) (cycle kept)", ok, err)
	}
	if !a.NextFireAt.Equal(now.Add(time.Minute)) {
		t.Errorf("NextFireAt after tick = %v, want %v", a.NextFireAt, now.Add(time.Minute))
	}
}

// syncSender is a mutex-protected sender for ticks that run in a goroutine.
type syncSender struct {
	mu   sync.Mutex
	msgs []t7Sent
}

func (s *syncSender) SendAlarm(chatID, threadID int64, text, ackToken, ackLabel string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, t7Sent{chatID: chatID, threadID: threadID, text: text, token: ackToken, label: ackLabel})
	return nil
}

func (s *syncSender) forChat(chatID int64) []t7Sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []t7Sent
	for _, m := range s.msgs {
		if m.chatID == chatID {
			out = append(out, m)
		}
	}
	return out
}

// A test cycle is advanced before any schedule fetch: a slow fetch for
// another user's group must not delay the test message.
func TestRunnerTickOnceTestCycleDoesNotWaitForSlowFetch(t *testing.T) {
	st := t7NewStore(t)
	cl := &t8Clock{now: t7Time(2026, 12, 23, 12, 0, 0)}
	send := &syncSender{}
	eng := &Engine{St: st, Send: send, Cl: cl}

	// A regular user (lower chat id, so it is listed first) whose group's
	// schedule fetch blocks until released.
	slow := t7User("first", 10)
	slow.GroupCode = "241-337"
	t8Upsert(t, st, slow)
	// A test user whose test cycle fires on this tick.
	tester := t7User("first", 10)
	tester.ChatID = 1002
	tester.GroupCode = "241-338"
	t8Upsert(t, st, tester)
	if err := eng.StartTestCycle(tester, 0, cl.now); err != nil {
		t.Fatalf("StartTestCycle() error = %v", err)
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	fc := &t8Cache{
		sched:     t7Sched(nil),
		fetchedAt: cl.now,
		onGet: func() {
			entered <- struct{}{}
			<-release
		},
	}
	r := newRunner(eng, fc, st, cl)

	tickDone := make(chan error, 1)
	go func() { tickDone <- r.tickOnce(context.Background()) }()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("tick did not start the schedule fetch")
	}
	// The fetch is still blocked: the test message must already be there.
	if msgs := send.forChat(tester.ChatID); len(msgs) != 1 {
		t.Fatalf("test messages while the fetch is blocked = %d, want 1 (test cycle advanced first)", len(msgs))
	}
	close(release)
	select {
	case err := <-tickDone:
		if err != nil {
			t.Fatalf("tickOnce() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tick did not finish after the fetch was released")
	}
	if got := fc.totalGets(); got != 1 {
		t.Errorf("cache.Get calls = %d, want 1 (only the regular user's group)", got)
	}
	if got := fc.byGroup[tester.GroupCode]; got != 0 {
		t.Errorf("cache.Get calls for the test user's group = %d, want 0", got)
	}
}
