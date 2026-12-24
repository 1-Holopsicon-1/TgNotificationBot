package diff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

var mskLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Europe/Moscow"); err == nil {
		return loc
	}
	return time.FixedZone("MSK", 3*60*60)
}()

func mskTime(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, mskLoc)
}

type pollerFakeFetcher struct {
	mu    sync.Mutex
	sem   map[string][]byte
	ses   map[string][]byte
	errs  map[string]error
	calls map[string]int
	total int
}

func newPollerFakeFetcher(t *testing.T) *pollerFakeFetcher {
	t.Helper()
	sem, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "semester.json"))
	if err != nil {
		t.Fatalf("read semester fixture: %v", err)
	}
	ses, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "session.json"))
	if err != nil {
		t.Fatalf("read session fixture: %v", err)
	}
	f := &pollerFakeFetcher{
		sem:   make(map[string][]byte),
		ses:   make(map[string][]byte),
		errs:  make(map[string]error),
		calls: make(map[string]int),
	}
	f.set(group, sem, ses)
	return f
}

func (f *pollerFakeFetcher) set(group string, sem, ses []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sem[group] = sem
	f.ses[group] = ses
}

func (f *pollerFakeFetcher) fail(group string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs[group] = err
}

func (f *pollerFakeFetcher) Fetch(_ context.Context, group string) ([]byte, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[group]++
	f.total++
	if err := f.errs[group]; err != nil {
		return nil, nil, err
	}
	sem, ok := f.sem[group]
	if !ok {
		return nil, nil, errors.New("no fixture for group " + group)
	}
	return sem, f.ses[group], nil
}

func (f *pollerFakeFetcher) callCount(group string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[group]
}

type pollerSend struct {
	chatID   int64
	threadID int64
	text     string
}

type pollerFakeNotifier struct {
	mu    sync.Mutex
	sends []pollerSend
	errs  map[int64]error
	// attempts counts every SendPlain call; failuresLeft makes that many
	// upcoming calls fail before errs is consulted.
	attempts     int
	failuresLeft int
}

func newPollerFakeNotifier() *pollerFakeNotifier {
	return &pollerFakeNotifier{errs: make(map[int64]error)}
}

// failNext makes the next k SendPlain calls fail.
func (n *pollerFakeNotifier) failNext(k int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.failuresLeft = k
}

func (n *pollerFakeNotifier) attemptCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.attempts
}

// SendPlain records only delivered messages in sends.
func (n *pollerFakeNotifier) SendPlain(chatID, threadID int64, text string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.attempts++
	if n.failuresLeft > 0 {
		n.failuresLeft--
		return errors.New("telegram unavailable")
	}
	if err := n.errs[chatID]; err != nil {
		return err
	}
	n.sends = append(n.sends, pollerSend{chatID: chatID, threadID: threadID, text: text})
	return nil
}

func (n *pollerFakeNotifier) all() []pollerSend {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]pollerSend(nil), n.sends...)
}

func (n *pollerFakeNotifier) sendsTo(chatID int64) []pollerSend {
	var out []pollerSend
	for _, s := range n.all() {
		if s.chatID == chatID {
			out = append(out, s)
		}
	}
	return out
}

type pollerFakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *pollerFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *pollerFakeClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func openPollerStore(t *testing.T) *store.Store {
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

func seedUser(t *testing.T, st *store.Store, chatID int64, group string, diffEnabled bool) {
	t.Helper()
	seedUserWithThread(t, st, chatID, 0, group, diffEnabled)
}

func seedUserWithThread(t *testing.T, st *store.Store, chatID, threadID int64, group string, diffEnabled bool) {
	t.Helper()
	err := st.UpsertUser(store.User{
		ChatID:      chatID,
		ThreadID:    threadID,
		GroupCode:   group,
		OffsetMin:   10,
		Mode:        "evening",
		DiffEnabled: diffEnabled,
		CreatedAt:   mskTime(2026, time.December, 1, 12, 0),
	})
	if err != nil {
		t.Fatalf("UpsertUser(%d): %v", chatID, err)
	}
}

func fixtureCanon(t *testing.T, sem, ses []byte) string {
	t.Helper()
	s, err := schedule.Parse(group, sem, ses)
	if err != nil {
		t.Fatalf("schedule.Parse: %v", err)
	}
	return Canonicalize(s)
}

func mutatedSession(t *testing.T) []byte {
	t.Helper()
	ses, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "session.json"))
	if err != nil {
		t.Fatalf("read session fixture: %v", err)
	}
	const old = `"sbj":"Проектная деятельность"`
	if !strings.Contains(string(ses), old) {
		t.Fatal("session fixture does not contain the expected subject")
	}
	return []byte(strings.Replace(string(ses), old, `"sbj":"Изменённый предмет"`, 1))
}

func TestNextMark(t *testing.T) {
	cases := []struct {
		name string
		from time.Time
		want time.Time
	}{
		{"after 23:00 rolls to tomorrow 09:00", mskTime(2026, time.December, 23, 23, 0), mskTime(2026, time.December, 24, 9, 0)},
		{"after 23:00:01 rolls to tomorrow 09:00", mskTime(2026, time.December, 23, 23, 0).Add(time.Second), mskTime(2026, time.December, 24, 9, 0)},
		{"after 08:59 same day 09:00", mskTime(2026, time.December, 23, 8, 59), mskTime(2026, time.December, 23, 9, 0)},
		{"exact 09:00 moves to 20:00", mskTime(2026, time.December, 23, 9, 0), mskTime(2026, time.December, 23, 20, 0)},
		{"after 12:00 moves to 20:00", mskTime(2026, time.December, 23, 12, 0), mskTime(2026, time.December, 23, 20, 0)},
		{"exact 20:00 moves to 22:00", mskTime(2026, time.December, 23, 20, 0), mskTime(2026, time.December, 23, 22, 0)},
		{"exact 22:00 moves to 23:00", mskTime(2026, time.December, 23, 22, 0), mskTime(2026, time.December, 23, 23, 0)},
		{"suspended over several days lands on next future mark", mskTime(2026, time.December, 20, 12, 0), mskTime(2026, time.December, 20, 20, 0)},
		{"suspended over weeks lands on next future mark", mskTime(2026, time.November, 5, 23, 30), mskTime(2026, time.November, 6, 9, 0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &Poller{}
			got := p.nextMark(tc.from)
			if !got.Equal(tc.want) {
				t.Fatalf("nextMark(%s) = %s, want %s", tc.from, got, tc.want)
			}
			if _, off := got.Zone(); off != 3*60*60 {
				t.Errorf("nextMark(%s) zone offset = %d, want MSK +10800", tc.from, off)
			}
		})
	}
}

func TestPollOnceFirstPollSavesSnapshotNoSend(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)
	seedUser(t, st, 102, group, true)
	seedUser(t, st, 103, "999-999", false)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	clk := &pollerFakeClock{t: mskTime(2026, time.December, 23, 9, 0)}
	p := NewPoller(fetcher, st, notif, clk)

	if err := p.pollOnce(context.Background()); err != nil {
		t.Fatalf("pollOnce(first) error = %v, want nil", err)
	}
	if got := len(notif.all()); got != 0 {
		t.Fatalf("first poll sent %d messages, want 0", got)
	}
	if got := fetcher.callCount(group); got != 1 {
		t.Fatalf("fetch calls for %q = %d, want 1", group, got)
	}
	if got := fetcher.callCount("999-999"); got != 0 {
		t.Fatalf("fetch calls for diff-disabled group = %d, want 0", got)
	}
	canon, at, ok, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !ok {
		t.Fatal("Snapshot ok = false, want true after first poll")
	}
	sem, ses := fetcher.sem[group], fetcher.ses[group]
	if want := fixtureCanon(t, sem, ses); canon != want {
		t.Errorf("snapshot = %s, want %s", canon, want)
	}
	if !at.Equal(clk.Now()) {
		t.Errorf("snapshot updated_at = %v, want %v", at, clk.Now())
	}
}

// snapshotIs reports whether group's stored snapshot is exactly (canon, at).
func snapshotIs(t *testing.T, st *store.Store, group, canon string, at time.Time) bool {
	t.Helper()
	gotCanon, gotAt, ok, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	return ok && gotCanon == canon && gotAt.Equal(at)
}

// A transient send failure does not lose the change. When every send of a
// group fails the old snapshot is kept, so the next poll detects the same
// change again and redelivers it; once delivered, the new snapshot is
// stored.
func TestPollOnceRedeliversAfterTransientSendFailure(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	oldCanon, oldAt, ok, err := st.Snapshot(group)
	if err != nil || !ok {
		t.Fatalf("Snapshot after first poll: (ok=%v, err=%v), want (true, nil)", ok, err)
	}

	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	notif.failNext(1)
	clk.set(base.Add(11 * time.Hour))

	// The only delivery attempt fails: the snapshot is retained.
	if err := p.pollOnce(ctx); err == nil {
		t.Fatal("pollOnce with a failed send error = nil, want send error")
	}
	if !snapshotIs(t, st, group, oldCanon, oldAt) {
		t.Error("snapshot advanced although the send failed, want previous snapshot retained")
	}
	if got := len(notif.sendsTo(101)); got != 0 {
		t.Errorf("delivered after failed attempt = %d, want 0", got)
	}

	// Next poll: the same change is detected again and delivered once.
	clk.set(base.Add(12 * time.Hour))
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("pollOnce after transient failure: %v, want nil", err)
	}
	sends := notif.sendsTo(101)
	if len(sends) != 1 {
		t.Fatalf("delivered after retry = %d, want 1", len(sends))
	}
	if !strings.Contains(sends[0].text, "Изменённый предмет") {
		t.Errorf("redelivered text = %q, want the mutated subject", sends[0].text)
	}
	newCanon := fixtureCanon(t, fetcher.sem[group], fetcher.ses[group])
	if !snapshotIs(t, st, group, newCanon, clk.Now()) {
		t.Error("snapshot after successful retry = old, want the new snapshot saved")
	}

	// Nothing is left to deliver: a further poll stays silent.
	clk.set(base.Add(13 * time.Hour))
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("pollOnce after redelivery: %v", err)
	}
	if got := len(notif.sendsTo(101)); got != 1 {
		t.Errorf("delivered after redelivery = %d, want still 1 (no duplicate)", got)
	}
}

// When every send fails the snapshot must not advance, otherwise the change
// would be lost for good. Each later poll retries the delivery.
func TestPollOnceAllSendsFailedKeepsSnapshotForRetry(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)
	seedUser(t, st, 102, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	notif.errs[101] = errors.New("telegram unavailable")
	notif.errs[102] = errors.New("telegram unavailable")
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	oldCanon, oldAt, ok, err := st.Snapshot(group)
	if err != nil || !ok {
		t.Fatalf("Snapshot after first poll: (ok=%v, err=%v), want (true, nil)", ok, err)
	}

	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	clk.set(base.Add(11 * time.Hour))
	if err := p.pollOnce(ctx); err == nil {
		t.Fatal("pollOnce with all sends failed error = nil, want send errors")
	}
	if !snapshotIs(t, st, group, oldCanon, oldAt) {
		t.Error("snapshot advanced although all sends failed, want previous snapshot retained")
	}
	if got := notif.attemptCount(); got != 2 {
		t.Errorf("send attempts = %d, want 2 (one per user)", got)
	}
	if got := len(notif.all()); got != 0 {
		t.Errorf("delivered = %d, want 0", got)
	}

	// The next poll over the same schedule attempts the delivery again and
	// still keeps the old snapshot.
	clk.set(base.Add(12 * time.Hour))
	if err := p.pollOnce(ctx); err == nil {
		t.Fatal("second pollOnce with all sends failed error = nil, want send errors")
	}
	if !snapshotIs(t, st, group, oldCanon, oldAt) {
		t.Error("snapshot advanced on second failed poll, want previous snapshot retained")
	}
	if got := notif.attemptCount(); got != 4 {
		t.Errorf("send attempts after second failed poll = %d, want 4 (delivery retried)", got)
	}
}

// A partial outage does not hold the snapshot back: once at least one
// subscriber of the group is reached the new snapshot is stored.
func TestPollOncePartialSendFailureSavesSnapshot(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)
	seedUser(t, st, 102, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	notif.errs[102] = errors.New("telegram unavailable")
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}

	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	clk.set(base.Add(11 * time.Hour))
	if err := p.pollOnce(ctx); err == nil {
		t.Fatal("pollOnce with one failed send error = nil, want send error")
	}
	if got := len(notif.sendsTo(101)); got != 1 {
		t.Errorf("delivered to reachable user = %d, want 1", got)
	}
	if got := len(notif.sendsTo(102)); got != 0 {
		t.Errorf("delivered to unreachable user = %d, want 0", got)
	}
	newCanon := fixtureCanon(t, fetcher.sem[group], fetcher.ses[group])
	if !snapshotIs(t, st, group, newCanon, clk.Now()) {
		t.Error("snapshot after partial delivery = old, want the new snapshot saved")
	}

	// The change is considered delivered: no re-send on the next poll.
	clk.set(base.Add(12 * time.Hour))
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("pollOnce after partial delivery: %v, want nil", err)
	}
	if got := notif.attemptCount(); got != 2 {
		t.Errorf("send attempts after partial delivery = %d, want 2 (no re-send)", got)
	}
}

func TestPollOnceUnchangedRefreshesSnapshotNoSend(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	firstCanon, _, _, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot after first poll: %v", err)
	}
	later := base.Add(4 * time.Hour)
	clk.set(later)
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("second pollOnce: %v", err)
	}
	if got := len(notif.all()); got != 0 {
		t.Fatalf("unchanged poll sent %d messages, want 0", got)
	}
	if got := fetcher.callCount(group); got != 2 {
		t.Fatalf("fetch calls = %d, want 2", got)
	}
	canon, at, ok, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot after second poll: %v", err)
	}
	if !ok || canon != firstCanon {
		t.Errorf("snapshot changed on unchanged poll: ok=%v canon=%s want=%s", ok, canon, firstCanon)
	}
	if !at.Equal(later) {
		t.Errorf("snapshot updated_at = %v, want refreshed %v", at, later)
	}
}

func TestPollOnceMutationSendsOncePerGroupUser(t *testing.T) {
	const otherGroup = "242-338"
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)
	seedUser(t, st, 102, group, true)
	seedUser(t, st, 103, group, false)
	seedUser(t, st, 201, otherGroup, true)
	seedUser(t, st, 202, otherGroup, false)

	fetcher := newPollerFakeFetcher(t)
	fetcher.set(otherGroup, fetcher.sem[group], fetcher.ses[group])
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	if got := len(notif.all()); got != 0 {
		t.Fatalf("first poll sent %d messages, want 0", got)
	}

	// Mutate only group's session fixture; other group stays unchanged.
	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	clk.set(base.Add(11 * time.Hour))
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("second pollOnce: %v", err)
	}

	if got := len(notif.all()); got != 2 {
		t.Fatalf("total sends = %d, want 2: %+v", got, notif.all())
	}
	for _, chatID := range []int64{101, 102} {
		sends := notif.sendsTo(chatID)
		if len(sends) != 1 {
			t.Fatalf("user %d got %d sends, want exactly 1", chatID, len(sends))
		}
		text := sends[0].text
		if !strings.Contains(text, "Изменения в расписании\nГруппа "+group) {
			t.Errorf("message to %d missing header: %q", chatID, text)
		}
		if !strings.Contains(text, "Изменённый предмет") {
			t.Errorf("message to %d missing mutated subject: %q", chatID, text)
		}
	}
	if sends := notif.sendsTo(103); len(sends) != 0 {
		t.Errorf("diff-disabled user in mutated group got %d sends, want 0", len(sends))
	}
	if sends := notif.sendsTo(201); len(sends) != 0 {
		t.Errorf("unchanged other group's user got %d sends, want 0", len(sends))
	}
	if sends := notif.sendsTo(202); len(sends) != 0 {
		t.Errorf("diff-disabled user got %d sends, want 0", len(sends))
	}
	if got := fetcher.callCount(group); got != 2 {
		t.Errorf("fetch calls for %q = %d, want 2 (one per poll)", group, got)
	}
	if got := fetcher.callCount(otherGroup); got != 2 {
		t.Errorf("fetch calls for %q = %d, want 2 (one per poll)", otherGroup, got)
	}
	canon, _, ok, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !ok {
		t.Fatal("Snapshot ok = false, want true")
	}
	sem, ses := fetcher.sem[group], fetcher.ses[group]
	if want := fixtureCanon(t, sem, ses); canon != want {
		t.Errorf("snapshot = %s, want mutated %s", canon, want)
	}
}

// Review Focus #4: the fan-out passes each user's thread_id to SendPlain so
// a group forum chat receives the diff in its bound topic and a private chat
// stays thread-less.
func TestPollOnceFanOutPassesUserThreadID(t *testing.T) {
	const groupChat = int64(-100200)
	const privateChat = int64(123)
	st := openPollerStore(t)
	seedUserWithThread(t, st, groupChat, 7, group, true)
	seedUserWithThread(t, st, privateChat, 0, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	clk.set(base.Add(11 * time.Hour))
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("second pollOnce: %v", err)
	}

	all := notif.all()
	if len(all) != 2 {
		t.Fatalf("total sends = %d, want 2: %+v", len(all), all)
	}
	byChat := make(map[int64]pollerSend, len(all))
	for _, s := range all {
		byChat[s.chatID] = s
	}
	groupSend, ok := byChat[groupChat]
	if !ok {
		t.Fatalf("group chat %d got no diff message: %+v", groupChat, all)
	}
	if groupSend.threadID != 7 {
		t.Errorf("group send threadID = %d, want 7", groupSend.threadID)
	}
	if !strings.Contains(groupSend.text, "Изменённый предмет") {
		t.Errorf("group diff text = %q, want mutated subject", groupSend.text)
	}
	privateSend, ok := byChat[privateChat]
	if !ok {
		t.Fatalf("private chat %d got no diff message: %+v", privateChat, all)
	}
	if privateSend.threadID != 0 {
		t.Errorf("private send threadID = %d, want 0", privateSend.threadID)
	}
}

func TestPollOnceFetchFailureIsolated(t *testing.T) {
	const otherGroup = "242-338"
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)
	seedUser(t, st, 201, otherGroup, true)

	fetcher := newPollerFakeFetcher(t)
	fetcher.set(otherGroup, fetcher.sem[group], fetcher.ses[group])
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	oldCanon, _, _, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	mutated := mutatedSession(t)
	fetcher.set(group, fetcher.sem[group], mutated)
	fetcher.set(otherGroup, fetcher.sem[otherGroup], mutated)
	fetcher.fail(group, errors.New("dmami down"))
	clk.set(base.Add(11 * time.Hour))

	err = p.pollOnce(ctx)
	if err == nil {
		t.Fatal("pollOnce error = nil, want fetch failure error")
	}
	sends := notif.sendsTo(201)
	if len(sends) != 1 {
		t.Fatalf("other group's user got %d sends, want 1", len(sends))
	}
	if !strings.Contains(sends[0].text, otherGroup) {
		t.Errorf("other group message missing group header: %q", sends[0].text)
	}
	if got := len(notif.sendsTo(101)); got != 0 {
		t.Errorf("failed group's user got %d sends, want 0", got)
	}
	canon, _, _, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot after failed poll: %v", err)
	}
	if canon != oldCanon {
		t.Errorf("failed group's snapshot changed: got %s, want %s", canon, oldCanon)
	}
	otherCanon, _, _, err := st.Snapshot(otherGroup)
	if err != nil {
		t.Fatalf("Snapshot other: %v", err)
	}
	if want := fixtureCanon(t, fetcher.sem[otherGroup], fetcher.ses[otherGroup]); otherCanon != want {
		t.Errorf("other group snapshot = %s, want %s", otherCanon, want)
	}
}

func TestPollOnceInvalidScheduleTreatedAsFetchFailure(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	oldCanon, oldAt, ok, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot after first poll: %v", err)
	}
	if !ok {
		t.Fatal("Snapshot ok = false, want true after first poll")
	}

	invalid := []byte(`{"status":"err","grid":{},"group":{"title":"241-337"}}`)
	fetcher.set(group, invalid, invalid)
	later := base.Add(11 * time.Hour)
	clk.set(later)

	err = p.pollOnce(ctx)
	if err == nil {
		t.Fatal("pollOnce with invalid schedule error = nil, want aggregated error")
	}
	if got := len(notif.all()); got != 0 {
		t.Fatalf("invalid schedule sent %d messages, want 0", got)
	}
	canon, at, ok, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot after invalid poll: %v", err)
	}
	if !ok {
		t.Fatal("Snapshot ok = false, want true")
	}
	if canon != oldCanon {
		t.Errorf("snapshot changed on invalid schedule: got %s, want old %s", canon, oldCanon)
	}
	if !at.Equal(oldAt) {
		t.Errorf("snapshot updated_at changed on invalid schedule: got %v, want old %v", at, oldAt)
	}
}

func TestPollOnceUndecodableOldSnapshotTreatedAsFirstPoll(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	if err := st.SaveSnapshot(group, "{broken json", base); err != nil {
		t.Fatalf("SaveSnapshot broken: %v", err)
	}
	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	clk.set(base.Add(11 * time.Hour))

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("pollOnce with undecodable snapshot error = %v, want nil", err)
	}
	if got := len(notif.all()); got != 0 {
		t.Fatalf("undecodable snapshot sent %d messages, want 0", got)
	}
	canon, at, ok, err := st.Snapshot(group)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !ok {
		t.Fatal("Snapshot ok = false, want true")
	}
	if want := fixtureCanon(t, fetcher.sem[group], fetcher.ses[group]); canon != want {
		t.Errorf("snapshot = %s, want new %s", canon, want)
	}
	if !at.Equal(clk.Now()) {
		t.Errorf("snapshot updated_at = %v, want %v", at, clk.Now())
	}
}

func TestDiffCanonMatchesDiffAndRejectsUndecodable(t *testing.T) {
	sem, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "semester.json"))
	if err != nil {
		t.Fatalf("read semester fixture: %v", err)
	}
	ses, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "session.json"))
	if err != nil {
		t.Fatalf("read session fixture: %v", err)
	}
	oldS, err := schedule.Parse(group, sem, ses)
	if err != nil {
		t.Fatalf("parse old: %v", err)
	}
	newS, err := schedule.Parse(group, sem, mutatedSession(t))
	if err != nil {
		t.Fatalf("parse new: %v", err)
	}
	wantChanges := Diff(oldS, newS)
	gotChanges, err := DiffCanon(Canonicalize(oldS), Canonicalize(newS))
	if err != nil {
		t.Fatalf("DiffCanon: %v", err)
	}
	if got, want := Text(group, gotChanges), Text(group, wantChanges); got != want {
		t.Errorf("DiffCanon text = %q, want %q", got, want)
	}
	if len(gotChanges) == 0 || len(gotChanges) != len(wantChanges) {
		t.Fatalf("DiffCanon returned %d changes, want %d", len(gotChanges), len(wantChanges))
	}
	if _, err := DiffCanon("not json", Canonicalize(newS)); err == nil {
		t.Error("DiffCanon with undecodable old canon: error = nil, want non-nil")
	}
	if _, err := DiffCanon(Canonicalize(oldS), "not json"); err == nil {
		t.Error("DiffCanon with undecodable new canon: error = nil, want non-nil")
	}
}

func TestRunFiresAtMarkAndPolls(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)
	base := mskTime(2026, time.December, 23, 10, 0)
	if err := st.SaveSnapshot(group, "{}", base); err != nil {
		t.Fatalf("SaveSnapshot empty: %v", err)
	}

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)

	fired := make(chan time.Time)
	close(fired)
	never := make(chan time.Time)
	delays := make(chan time.Duration, 4)
	calls := 0
	p.after = func(d time.Duration) <-chan time.Time {
		delays <- d
		calls++
		if calls == 1 {
			return fired
		}
		return never
	}

	done := make(chan struct{})
	go func() {
		p.Run(context.Background())
		close(done)
	}()

	select {
	case d := <-delays:
		if want := 10 * time.Hour; d != want {
			t.Errorf("first wait delay = %v, want %v (to 20:00)", d, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not schedule first poll")
	}

	deadline := time.After(2 * time.Second)
	for len(notif.sendsTo(101)) == 0 {
		select {
		case <-deadline:
			t.Fatal("Run did not execute pollOnce at the fired mark")
		default:
		}
		time.Sleep(time.Millisecond)
	}
	if sends := notif.sendsTo(101); len(sends) != 1 {
		t.Errorf("user got %d sends after fired mark, want 1", len(sends))
	}

	p.Stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit after Stop")
	}
}

func TestRunStopsOnStopAndContextCancel(t *testing.T) {
	t.Run("Stop", func(t *testing.T) {
		st := openPollerStore(t)
		fetcher := newPollerFakeFetcher(t)
		notif := newPollerFakeNotifier()
		clk := &pollerFakeClock{t: mskTime(2026, time.December, 23, 10, 0)}
		p := NewPoller(fetcher, st, notif, clk)
		never := make(chan time.Time)
		p.after = func(time.Duration) <-chan time.Time { return never }

		done := make(chan struct{})
		go func() {
			p.Run(context.Background())
			close(done)
		}()
		p.Stop()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after Stop")
		}
	})

	t.Run("context cancel", func(t *testing.T) {
		st := openPollerStore(t)
		fetcher := newPollerFakeFetcher(t)
		notif := newPollerFakeNotifier()
		clk := &pollerFakeClock{t: mskTime(2026, time.December, 23, 10, 0)}
		p := NewPoller(fetcher, st, notif, clk)
		never := make(chan time.Time)
		p.after = func(time.Duration) <-chan time.Time { return never }

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			p.Run(ctx)
			close(done)
		}()
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after context cancel")
		}
	})
}

func TestPollOnceSavesLastDiffOnDeliveredChange(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	later := base.Add(11 * time.Hour)
	clk.set(later)
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("second pollOnce: %v", err)
	}

	sends := notif.sendsTo(101)
	if len(sends) != 1 {
		t.Fatalf("delivered messages = %d, want 1", len(sends))
	}
	got, at, ok, err := st.LastDiff(group)
	if err != nil {
		t.Fatalf("LastDiff: %v", err)
	}
	if !ok {
		t.Fatal("LastDiff ok = false, want true after delivered change")
	}
	if got != sends[0].text {
		t.Errorf("LastDiff text = %q, want sent text %q", got, sends[0].text)
	}
	if !at.Equal(later) {
		t.Errorf("LastDiff at = %v, want %v", at, later)
	}
}

func TestPollOnceEmptyDiffClearsLastDiff(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	clk.set(base.Add(11 * time.Hour))
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("second pollOnce: %v", err)
	}
	if got, _, ok, err := st.LastDiff(group); err != nil || !ok || got == "" {
		t.Fatalf("LastDiff after change = (%q, %v, %v), want non-empty text", got, ok, err)
	}

	later := base.Add(12 * time.Hour)
	clk.set(later)
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("third pollOnce: %v", err)
	}
	got, at, ok, err := st.LastDiff(group)
	if err != nil {
		t.Fatalf("LastDiff after unchanged poll: %v", err)
	}
	if !ok || got != "" {
		t.Errorf("LastDiff after unchanged poll = (%q, %v), want empty text", got, ok)
	}
	if !at.Equal(later) {
		t.Errorf("LastDiff at after unchanged poll = %v, want %v", at, later)
	}
}

func TestPollOnceSendFailureKeepsPreviousLastDiff(t *testing.T) {
	st := openPollerStore(t)
	seedUser(t, st, 101, group, true)

	fetcher := newPollerFakeFetcher(t)
	notif := newPollerFakeNotifier()
	base := mskTime(2026, time.December, 23, 9, 0)
	clk := &pollerFakeClock{t: base}
	p := NewPoller(fetcher, st, notif, clk)
	ctx := context.Background()

	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	fetcher.set(group, fetcher.sem[group], mutatedSession(t))
	firstAt := base.Add(11 * time.Hour)
	clk.set(firstAt)
	if err := p.pollOnce(ctx); err != nil {
		t.Fatalf("second pollOnce: %v", err)
	}
	prevText, prevAt, ok, err := st.LastDiff(group)
	if err != nil || !ok || prevText == "" {
		t.Fatalf("LastDiff after first change = (%q, %v, %v, %v), want non-empty", prevText, prevAt, ok, err)
	}

	// Mutate again, but fail every delivery: the stored last diff must stay.
	second := []byte(strings.Replace(
		string(mutatedSession(t)),
		`"sbj":"Изменённый предмет"`,
		`"sbj":"Ещё один предмет"`, 1,
	))
	fetcher.set(group, fetcher.sem[group], second)
	notif.failNext(1)
	clk.set(base.Add(12 * time.Hour))
	if err := p.pollOnce(ctx); err == nil {
		t.Fatal("pollOnce with failed send error = nil, want send error")
	}
	got, at, ok, err := st.LastDiff(group)
	if err != nil {
		t.Fatalf("LastDiff after failed send: %v", err)
	}
	if !ok || got != prevText || !at.Equal(prevAt) {
		t.Errorf("LastDiff after failed send = (%q, %v, %v), want previous (%q, %v)", got, at, ok, prevText, prevAt)
	}
}
