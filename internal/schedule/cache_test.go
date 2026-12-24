package schedule

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/store"
)

const (
	cacheSemPayload = `{"status":"ok","grid":{"2026-12-24":{"1":[{"sbj":"Матан"}]}},"group":{"title":"241-337"}}`
	cacheSesPayload = `{"status":"ok","grid":{},"group":{"title":"241-337"},"isSession":true}`
)

type fakeFetcher struct {
	calls  int
	group  string
	semRaw []byte
	sesRaw []byte
	err    error
}

func (f *fakeFetcher) Fetch(_ context.Context, group string) ([]byte, []byte, error) {
	f.calls++
	f.group = group
	if f.err != nil {
		return nil, nil, f.err
	}
	return f.semRaw, f.sesRaw, nil
}

type fakeClock struct {
	t time.Time
}

func (c *fakeClock) Now() time.Time { return c.t }

func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func openCacheTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	return st
}

func TestCacheGetFetchAndRefresh(t *testing.T) {
	st := openCacheTestStore(t)
	base := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	fetcher := &fakeFetcher{semRaw: []byte(cacheSemPayload), sesRaw: []byte(cacheSesPayload)}
	c := NewCache(fetcher, st, clk)
	ctx := context.Background()

	// Unknown group: Age is zero.
	if got := c.Age("241-337"); got != 0 {
		t.Fatalf("Age(unknown) = %v, want 0", got)
	}

	// First Get: one fetch, parsed schedule returned with the fetch time.
	sched, at, err := c.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("first Get error = %v, want nil", err)
	}
	if fetcher.calls != 1 {
		t.Fatalf("fetch calls after first Get = %d, want 1", fetcher.calls)
	}
	if fetcher.group != "241-337" {
		t.Fatalf("fetched group = %q, want %q", fetcher.group, "241-337")
	}
	if sched == nil {
		t.Fatal("first Get schedule = nil, want parsed schedule")
	}
	if sched.Sem.Group.Title != "241-337" {
		t.Fatalf("Sem.Group.Title = %q, want %q", sched.Sem.Group.Title, "241-337")
	}
	if lessons := sched.Sem.Grid["2026-12-24"]["1"]; len(lessons) != 1 || lessons[0].Sbj != "Матан" {
		t.Fatalf("Sem.Grid[2026-12-24][1] = %+v, want one Матан lesson", lessons)
	}
	if !at.Equal(base) {
		t.Fatalf("fetchedAt = %v, want %v", at, base)
	}
	if got := c.Age("241-337"); got != 0 {
		t.Fatalf("Age right after fetch = %v, want 0", got)
	}

	// The raw payloads are persisted in the DB cache for later restarts.
	semRaw, sesRaw, dbAt, ok, err := st.ScheduleCache("241-337")
	if err != nil {
		t.Fatalf("store.ScheduleCache: %v", err)
	}
	if !ok {
		t.Fatal("store.ScheduleCache: ok = false, want true")
	}
	if string(semRaw) != cacheSemPayload || string(sesRaw) != cacheSesPayload {
		t.Fatalf("stored payloads = (%q, %q), want (%q, %q)", semRaw, sesRaw, cacheSemPayload, cacheSesPayload)
	}
	if !dbAt.Equal(base) {
		t.Fatalf("stored fetchedAt = %v, want %v", dbAt, base)
	}

	// Second Get immediately: in-memory hit, no new fetch.
	_, at, err = c.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("second Get error = %v, want nil", err)
	}
	if fetcher.calls != 1 {
		t.Fatalf("fetch calls after immediate second Get = %d, want 1", fetcher.calls)
	}
	if !at.Equal(base) {
		t.Fatalf("second Get fetchedAt = %v, want %v", at, base)
	}

	// +2h: memory and DB cache are older than 1h -> fetch again.
	clk.advance(2 * time.Hour)
	sched, at, err = c.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("Get after +2h error = %v, want nil", err)
	}
	if fetcher.calls != 2 {
		t.Fatalf("fetch calls after +2h = %d, want 2", fetcher.calls)
	}
	if sched == nil {
		t.Fatal("Get after +2h schedule = nil, want parsed schedule")
	}
	if !at.Equal(clk.t) {
		t.Fatalf("fetchedAt after +2h = %v, want %v", at, clk.t)
	}
	if got := c.Age("241-337"); got != 0 {
		t.Fatalf("Age after +2h refresh = %v, want 0", got)
	}

	// +30min: the in-memory entry refreshed above is still fresh -> no fetch.
	clk.advance(30 * time.Minute)
	_, at, err = c.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("Get after +30min error = %v, want nil", err)
	}
	if fetcher.calls != 2 {
		t.Fatalf("fetch calls after +30min = %d, want 2", fetcher.calls)
	}
	if !at.Equal(base.Add(2 * time.Hour)) {
		t.Fatalf("fetchedAt after +30min = %v, want %v", at, base.Add(2*time.Hour))
	}
	if got := c.Age("241-337"); got != 30*time.Minute {
		t.Fatalf("Age after +30min = %v, want %v", got, 30*time.Minute)
	}
}

func TestCacheUsesFreshDBCacheWithoutFetch(t *testing.T) {
	st := openCacheTestStore(t)
	base := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	if err := st.SaveScheduleCache("241-337", []byte(cacheSemPayload), []byte(cacheSesPayload), base); err != nil {
		t.Fatalf("SaveScheduleCache: %v", err)
	}
	clk := &fakeClock{t: base.Add(30 * time.Minute)}
	fetcher := &fakeFetcher{semRaw: []byte(cacheSemPayload), sesRaw: []byte(cacheSesPayload)}
	c := NewCache(fetcher, st, clk)

	sched, at, err := c.Get(context.Background(), "241-337")
	if err != nil {
		t.Fatalf("Get error = %v, want nil", err)
	}
	if fetcher.calls != 0 {
		t.Fatalf("fetch calls with fresh DB cache = %d, want 0", fetcher.calls)
	}
	if sched == nil || sched.Sem.Group.Title != "241-337" {
		t.Fatalf("Get schedule = %+v, want parsed DB schedule with title 241-337", sched)
	}
	if !at.Equal(base) {
		t.Fatalf("fetchedAt = %v, want %v", at, base)
	}
	if got := c.Age("241-337"); got != 30*time.Minute {
		t.Fatalf("Age = %v, want %v", got, 30*time.Minute)
	}
}

func TestCacheDegradesToDBCacheOnFetchError(t *testing.T) {
	st := openCacheTestStore(t)
	base := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	fetcher := &fakeFetcher{semRaw: []byte(cacheSemPayload), sesRaw: []byte(cacheSesPayload)}
	c := NewCache(fetcher, st, clk)
	ctx := context.Background()

	if _, _, err := c.Get(ctx, "241-337"); err != nil {
		t.Fatalf("initial Get error = %v, want nil", err)
	}
	if fetcher.calls != 1 {
		t.Fatalf("fetch calls after initial Get = %d, want 1", fetcher.calls)
	}

	// Cache is stale after 2h and the fetcher fails: fall back to the DB copy.
	clk.advance(2 * time.Hour)
	fetcher.err = errors.New("dmami unavailable")

	sched, at, err := c.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("Get with failing fetcher and DB cache error = %v, want nil", err)
	}
	if fetcher.calls != 2 {
		t.Fatalf("fetch calls after failed refresh = %d, want 2", fetcher.calls)
	}
	if sched == nil || sched.Sem.Group.Title != "241-337" {
		t.Fatalf("degraded schedule = %+v, want parsed DB schedule with title 241-337", sched)
	}
	if !at.Equal(base) {
		t.Fatalf("degraded fetchedAt = %v, want %v", at, base)
	}
	if got := c.Age("241-337"); got != 2*time.Hour {
		t.Fatalf("Age after degraded Get = %v, want %v", got, 2*time.Hour)
	}

	// A fresh process with empty memory also degrades to the stale DB copy.
	clk2 := &fakeClock{t: base.Add(3 * time.Hour)}
	fetcher2 := &fakeFetcher{err: errors.New("dmami unavailable")}
	c2 := NewCache(fetcher2, st, clk2)

	sched, at, err = c2.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("cold Get with failing fetcher and DB cache error = %v, want nil", err)
	}
	if fetcher2.calls != 1 {
		t.Fatalf("cold fetch calls = %d, want 1", fetcher2.calls)
	}
	if sched == nil || sched.Sem.Group.Title != "241-337" {
		t.Fatalf("cold degraded schedule = %+v, want parsed DB schedule with title 241-337", sched)
	}
	if !at.Equal(base) {
		t.Fatalf("cold degraded fetchedAt = %v, want %v", at, base)
	}
	if got := c2.Age("241-337"); got != 3*time.Hour {
		t.Fatalf("cold Age after degraded Get = %v, want %v", got, 3*time.Hour)
	}
}

func TestCacheFetchErrorWithEmptyDB(t *testing.T) {
	st := openCacheTestStore(t)
	base := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	fetcher := &fakeFetcher{err: errors.New("dmami unavailable")}
	c := NewCache(fetcher, st, clk)

	sched, at, err := c.Get(context.Background(), "241-337")
	if err == nil {
		t.Fatal("Get error = nil, want error when fetcher fails and DB is empty")
	}
	if sched != nil {
		t.Fatalf("Get schedule = %+v, want nil on error", sched)
	}
	if !at.IsZero() {
		t.Fatalf("Get fetchedAt = %v, want zero on error", at)
	}
	if fetcher.calls != 1 {
		t.Fatalf("fetch calls = %d, want 1", fetcher.calls)
	}
	if got := c.Age("241-337"); got != 0 {
		t.Fatalf("Age after failed Get = %v, want 0", got)
	}
}

// After a failed refresh Get keeps serving the stale copy and does not
// contact dmami again until the backoff has elapsed.
func TestCacheBackoffAfterFailedFetch(t *testing.T) {
	st := openCacheTestStore(t)
	base := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	fetcher := &fakeFetcher{semRaw: []byte(cacheSemPayload), sesRaw: []byte(cacheSesPayload)}
	c := NewCache(fetcher, st, clk)
	c.failBackoff = time.Minute
	ctx := context.Background()

	if _, _, err := c.Get(ctx, "241-337"); err != nil {
		t.Fatalf("initial Get error = %v, want nil", err)
	}

	// The cache is stale and dmami fails: the stale copy is served with no
	// error.
	clk.advance(2 * time.Hour)
	fetcher.err = errors.New("dmami unavailable")
	sched, at, err := c.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("Get with failing fetcher error = %v, want nil (stale copy served)", err)
	}
	if fetcher.calls != 2 {
		t.Fatalf("fetch calls after failed refresh = %d, want 2", fetcher.calls)
	}
	if sched == nil || sched.Sem.Group.Title != "241-337" || !at.Equal(base) {
		t.Fatalf("degraded Get = (%+v, %v), want cached schedule fetched at %v", sched, at, base)
	}

	// Within the backoff the same stale copy is served without a fetch.
	clk.advance(30 * time.Second)
	sched, at, err = c.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("Get during backoff error = %v, want nil", err)
	}
	if fetcher.calls != 2 {
		t.Fatalf("fetch calls during backoff = %d, want 2 (no new attempt)", fetcher.calls)
	}
	if sched == nil || sched.Sem.Group.Title != "241-337" || !at.Equal(base) {
		t.Fatalf("Get during backoff = (%+v, %v), want cached schedule fetched at %v", sched, at, base)
	}
	if got := c.Age("241-337"); got != 2*time.Hour+30*time.Second {
		t.Fatalf("Age during backoff = %v, want %v", got, 2*time.Hour+30*time.Second)
	}

	// Once the backoff has elapsed dmami is tried again; a new failure
	// restarts it.
	clk.advance(30 * time.Second)
	if _, _, err := c.Get(ctx, "241-337"); err != nil {
		t.Fatalf("Get after backoff error = %v, want nil (stale copy served)", err)
	}
	if fetcher.calls != 3 {
		t.Fatalf("fetch calls after backoff = %d, want 3", fetcher.calls)
	}
	clk.advance(59 * time.Second)
	if _, _, err := c.Get(ctx, "241-337"); err != nil {
		t.Fatalf("Get during second backoff error = %v, want nil", err)
	}
	if fetcher.calls != 3 {
		t.Fatalf("fetch calls during second backoff = %d, want 3", fetcher.calls)
	}
	clk.advance(time.Minute)
	if _, _, err := c.Get(ctx, "241-337"); err != nil {
		t.Fatalf("Get after second backoff error = %v, want nil", err)
	}
	if fetcher.calls != 4 {
		t.Fatalf("fetch calls after second backoff = %d, want 4", fetcher.calls)
	}
}

// With nothing cached a failed fetch is not repeated during the backoff:
// Get fails fast instead of blocking on dmami retries again.
func TestCacheBackoffWithoutCachedCopyDoesNotFetch(t *testing.T) {
	st := openCacheTestStore(t)
	base := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	fetcher := &fakeFetcher{err: errors.New("dmami unavailable")}
	c := NewCache(fetcher, st, clk)
	c.failBackoff = time.Minute

	for i := 1; i <= 2; i++ {
		sched, at, err := c.Get(context.Background(), "241-337")
		if err == nil {
			t.Fatalf("Get #%d error = nil, want error (nothing cached, dmami down)", i)
		}
		if sched != nil || !at.IsZero() {
			t.Fatalf("Get #%d = (%+v, %v), want (nil, zero time) on error", i, sched, at)
		}
	}
	if fetcher.calls != 1 {
		t.Fatalf("fetch calls = %d, want 1 (second Get backed off)", fetcher.calls)
	}

	clk.advance(time.Minute)
	if _, _, err := c.Get(context.Background(), "241-337"); err == nil {
		t.Fatal("Get after backoff error = nil, want error (dmami still down)")
	}
	if fetcher.calls != 2 {
		t.Fatalf("fetch calls after backoff = %d, want 2", fetcher.calls)
	}
}

// concurrentFetcher counts calls safely and parks its first call until
// release is closed.
type concurrentFetcher struct {
	mu      sync.Mutex
	calls   int
	entered chan struct{}
	release chan struct{}
}

func (f *concurrentFetcher) Fetch(_ context.Context, _ string) ([]byte, []byte, error) {
	f.mu.Lock()
	f.calls++
	first := f.calls == 1
	f.mu.Unlock()
	if first {
		close(f.entered)
		<-f.release
	}
	return []byte(cacheSemPayload), []byte(cacheSesPayload), nil
}

func (f *concurrentFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// The fetch runs outside the cache lock: while one Get is parked inside
// Fetch, Gets for another group and for the same group still complete. The
// parked Get then adopts the copy stored meanwhile instead of overwriting it.
func TestCacheGetFetchRunsOutsideLock(t *testing.T) {
	st := openCacheTestStore(t)
	base := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	fetcher := &concurrentFetcher{entered: make(chan struct{}), release: make(chan struct{})}
	c := NewCache(fetcher, st, clk)
	ctx := context.Background()

	type result struct {
		at  time.Time
		err error
	}
	start := func(group string) <-chan result {
		ch := make(chan result, 1)
		go func() {
			_, at, err := c.Get(ctx, group)
			ch <- result{at: at, err: err}
		}()
		return ch
	}
	await := func(ch <-chan result, what string) result {
		t.Helper()
		select {
		case res := <-ch:
			return res
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not return while another Get is inside Fetch (fetch holds the cache lock)", what)
			return result{}
		}
	}

	parked := start("241-337")
	select {
	case <-fetcher.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first Get did not reach Fetch")
	}

	other := await(start("242-338"), "Get of another group")
	if other.err != nil || !other.at.Equal(base) {
		t.Errorf("Get of another group = (err=%v, at=%v), want (nil, %v)", other.err, other.at, base)
	}
	same := await(start("241-337"), "Get of the same group")
	if same.err != nil || !same.at.Equal(base) {
		t.Errorf("Get of the same group = (err=%v, at=%v), want (nil, %v)", same.err, same.at, base)
	}

	// The parked fetch completes later (it would stamp a newer time) but
	// must keep the copy stored while it was in flight.
	clk.advance(time.Minute)
	close(fetcher.release)
	res := await(parked, "parked Get")
	if res.err != nil {
		t.Fatalf("parked Get error = %v, want nil", res.err)
	}
	if !res.at.Equal(base) {
		t.Errorf("parked Get fetchedAt = %v, want %v (copy stored by the concurrent Get kept)", res.at, base)
	}
	if got := fetcher.callCount(); got != 3 {
		t.Errorf("fetch calls = %d, want 3", got)
	}
	if _, _, dbAt, ok, err := st.ScheduleCache("241-337"); err != nil || !ok || !dbAt.Equal(base) {
		t.Errorf("stored copy = (at=%v, ok=%v, err=%v), want (%v, true, nil)", dbAt, ok, err, base)
	}
}
