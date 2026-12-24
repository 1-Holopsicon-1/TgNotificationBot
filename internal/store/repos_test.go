package store

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return st
}

func userColumns(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(users)")
	if err != nil {
		t.Fatalf("PRAGMA table_info(users): %v", err)
	}
	defer rows.Close()

	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info rows: %v", err)
	}
	return cols
}

func TestFreshOpenUsersHasThreadIDColumn(t *testing.T) {
	st := openTestStore(t)
	if !userColumns(t, st.db)["thread_id"] {
		t.Fatal("fresh Open: users table has no thread_id column")
	}
}

func TestFreshOpenUsersHasRepeatSecColumn(t *testing.T) {
	st := openTestStore(t)
	if !userColumns(t, st.db)["repeat_sec"] {
		t.Fatal("fresh Open: users table has no repeat_sec column")
	}
}

func TestLegacyDBMigratesRepeatSec(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-repeat.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open(legacy): %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE users (
		chat_id INTEGER PRIMARY KEY,
		thread_id INTEGER NOT NULL DEFAULT 0,
		group_code TEXT NOT NULL,
		offset_min INTEGER NOT NULL,
		mode TEXT NOT NULL,
		diff_enabled INTEGER NOT NULL,
		created_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create legacy users table: %v", err)
	}
	if _, err := raw.Exec(
		`INSERT INTO users (chat_id, thread_id, group_code, offset_min, mode, diff_enabled, created_at)
		 VALUES (556, 12, '241-337', 5, 'all', 1, '2026-12-23T11:00:00Z')`,
	); err != nil {
		t.Fatalf("insert legacy user: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open(legacy): %v", err)
	}
	defer st.Close()

	if !userColumns(t, st.db)["repeat_sec"] {
		t.Fatal("legacy Open: users table has no repeat_sec column after migration")
	}

	got, ok, err := st.UserByChatID(556)
	if err != nil {
		t.Fatalf("UserByChatID(legacy): %v", err)
	}
	if !ok {
		t.Fatal("UserByChatID(legacy): ok = false, want true")
	}
	wantCreated := time.Date(2026, time.December, 23, 11, 0, 0, 0, time.UTC)
	if got.ChatID != 556 || got.ThreadID != 12 || got.GroupCode != "241-337" ||
		got.OffsetMin != 5 || got.Mode != "all" || !got.DiffEnabled ||
		!got.CreatedAt.Equal(wantCreated) || got.RepeatSec != 60 {
		t.Fatalf("legacy user = %+v, want preserved fields with RepeatSec=60", got)
	}

	// Re-opening the migrated DB must be idempotent.
	if err := st.Close(); err != nil {
		t.Fatalf("close migrated db: %v", err)
	}
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open(legacy): %v", err)
	}
	defer st2.Close()
	if got, ok, err := st2.UserByChatID(556); err != nil || !ok || got.RepeatSec != 60 || got.GroupCode != "241-337" {
		t.Fatalf("UserByChatID after reopen = (%+v, %v, %v), want preserved user with RepeatSec=60", got, ok, err)
	}
}

func TestUserRepeatSecRoundtrip(t *testing.T) {
	st := openTestStore(t)
	created := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	users := []User{
		{ChatID: 10, GroupCode: "241-337", OffsetMin: 10, Mode: "first", DiffEnabled: true, CreatedAt: created, RepeatSec: 120},
		{ChatID: 11, GroupCode: "241-337", OffsetMin: 5, Mode: "all", DiffEnabled: true, CreatedAt: created, RepeatSec: 180},
		{ChatID: 12, GroupCode: "999-000", OffsetMin: 60, Mode: "all", DiffEnabled: false, CreatedAt: created, RepeatSec: 60},
	}
	for _, u := range users {
		if err := st.UpsertUser(u); err != nil {
			t.Fatalf("UpsertUser(%d): %v", u.ChatID, err)
		}
	}

	got, ok, err := st.UserByChatID(10)
	if err != nil {
		t.Fatalf("UserByChatID(10): %v", err)
	}
	if !ok || got.RepeatSec != 120 {
		t.Fatalf("UserByChatID(10) = (%+v, %v), want RepeatSec=120", got, ok)
	}
	got, ok, err = st.UserByChatID(12)
	if err != nil {
		t.Fatalf("UserByChatID(12): %v", err)
	}
	if !ok || got.RepeatSec != 60 {
		t.Fatalf("UserByChatID(12) = (%+v, %v), want RepeatSec=60", got, ok)
	}

	all, err := st.AllUsers()
	if err != nil {
		t.Fatalf("AllUsers: %v", err)
	}
	want := map[int64]int64{10: 120, 11: 180, 12: 60}
	if len(all) != len(want) {
		t.Fatalf("AllUsers len = %d, want %d", len(all), len(want))
	}
	for _, u := range all {
		if u.RepeatSec != want[u.ChatID] {
			t.Fatalf("AllUsers chat %d RepeatSec = %d, want %d", u.ChatID, u.RepeatSec, want[u.ChatID])
		}
	}

	group, err := st.UsersOfGroup("241-337")
	if err != nil {
		t.Fatalf("UsersOfGroup: %v", err)
	}
	if len(group) != 2 {
		t.Fatalf("UsersOfGroup len = %d, want 2: %+v", len(group), group)
	}
	gotRepeats := map[int64]int64{}
	for _, u := range group {
		gotRepeats[u.ChatID] = u.RepeatSec
	}
	if gotRepeats[10] != 120 || gotRepeats[11] != 180 {
		t.Fatalf("UsersOfGroup RepeatSecs = %v, want {10:120, 11:180}", gotRepeats)
	}

	// Upsert replaces RepeatSec along with the other fields.
	users[0].RepeatSec = 180
	if err := st.UpsertUser(users[0]); err != nil {
		t.Fatalf("UpsertUser(update RepeatSec): %v", err)
	}
	got, ok, err = st.UserByChatID(10)
	if err != nil {
		t.Fatalf("UserByChatID(10) after update: %v", err)
	}
	if !ok || got.RepeatSec != 180 {
		t.Fatalf("UserByChatID(10) after update = (%+v, %v), want RepeatSec=180", got, ok)
	}
}

func TestLegacyDBMigratesThreadID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open(legacy): %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE users (
		chat_id INTEGER PRIMARY KEY,
		group_code TEXT NOT NULL,
		offset_min INTEGER NOT NULL,
		mode TEXT NOT NULL,
		diff_enabled INTEGER NOT NULL,
		created_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create legacy users table: %v", err)
	}
	if _, err := raw.Exec(
		`INSERT INTO users (chat_id, group_code, offset_min, mode, diff_enabled, created_at)
		 VALUES (555, '241-337', 10, 'first', 1, '2026-12-23T10:00:00Z')`,
	); err != nil {
		t.Fatalf("insert legacy user: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open(legacy): %v", err)
	}

	if !userColumns(t, st.db)["thread_id"] {
		t.Fatal("legacy Open: users table has no thread_id column after migration")
	}
	if !userColumns(t, st.db)["repeat_sec"] {
		t.Fatal("legacy Open: users table has no repeat_sec column after migration")
	}

	got, ok, err := st.UserByChatID(555)
	if err != nil {
		t.Fatalf("UserByChatID(legacy): %v", err)
	}
	if !ok {
		t.Fatal("UserByChatID(legacy): ok = false, want true")
	}
	wantCreated := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	if got.ChatID != 555 || got.GroupCode != "241-337" || got.OffsetMin != 10 ||
		got.Mode != "first" || !got.DiffEnabled || !got.CreatedAt.Equal(wantCreated) ||
		got.ThreadID != 0 || got.RepeatSec != 60 {
		t.Fatalf("legacy user = %+v, want preserved fields with ThreadID=0 RepeatSec=60", got)
	}

	// Re-opening the migrated DB must be idempotent.
	if err := st.Close(); err != nil {
		t.Fatalf("close migrated db: %v", err)
	}
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open(legacy): %v", err)
	}
	defer st2.Close()
	if got, ok, err := st2.UserByChatID(555); err != nil || !ok || got.GroupCode != "241-337" {
		t.Fatalf("UserByChatID after reopen = (%+v, %v, %v), want preserved user", got, ok, err)
	}
}

func TestUserRepoRoundtripAndUpsert(t *testing.T) {
	st := openTestStore(t)
	msk := time.FixedZone("MSK", 3*60*60)
	created := time.Date(2026, time.December, 23, 14, 30, 0, 0, msk)

	u := User{
		ChatID:      1001,
		GroupCode:   "241-337",
		OffsetMin:   10,
		Mode:        "first",
		DiffEnabled: true,
		CreatedAt:   created,
	}
	if err := st.UpsertUser(u); err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}

	got, ok, err := st.UserByChatID(1001)
	if err != nil {
		t.Fatalf("UserByChatID: %v", err)
	}
	if !ok {
		t.Fatal("UserByChatID: ok = false, want true")
	}
	if got.ChatID != u.ChatID || got.GroupCode != u.GroupCode || got.OffsetMin != u.OffsetMin ||
		got.Mode != u.Mode || got.DiffEnabled != u.DiffEnabled || !got.CreatedAt.Equal(u.CreatedAt) {
		t.Fatalf("UserByChatID = %+v, want %+v", got, u)
	}

	// Stored timestamps must be RFC3339 in UTC.
	var rawCreated string
	if err := st.db.QueryRow("SELECT created_at FROM users WHERE chat_id = ?", 1001).Scan(&rawCreated); err != nil {
		t.Fatalf("raw created_at: %v", err)
	}
	const wantRaw = "2026-12-23T11:30:00Z"
	if rawCreated != wantRaw {
		t.Fatalf("created_at stored = %q, want %q", rawCreated, wantRaw)
	}

	// Second upsert replaces all fields for the same chat.
	u2 := User{
		ChatID:      1001,
		GroupCode:   "242-001",
		OffsetMin:   60,
		Mode:        "all",
		DiffEnabled: false,
		CreatedAt:   created.Add(time.Hour),
	}
	if err := st.UpsertUser(u2); err != nil {
		t.Fatalf("second UpsertUser: %v", err)
	}
	got, ok, err = st.UserByChatID(1001)
	if err != nil {
		t.Fatalf("UserByChatID after replace: %v", err)
	}
	if !ok {
		t.Fatal("UserByChatID after replace: ok = false, want true")
	}
	if got.GroupCode != u2.GroupCode || got.OffsetMin != u2.OffsetMin || got.Mode != u2.Mode ||
		got.DiffEnabled != u2.DiffEnabled || !got.CreatedAt.Equal(u2.CreatedAt) {
		t.Fatalf("after replace = %+v, want %+v", got, u2)
	}

	// Absent user reports ok=false.
	_, ok, err = st.UserByChatID(9999)
	if err != nil {
		t.Fatalf("UserByChatID(absent): %v", err)
	}
	if ok {
		t.Fatal("UserByChatID(absent): ok = true, want false")
	}
}

func TestUserThreadIDRoundtrip(t *testing.T) {
	st := openTestStore(t)
	created := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	users := []User{
		{ChatID: 1, GroupCode: "241-337", OffsetMin: 10, Mode: "first", DiffEnabled: true, CreatedAt: created, ThreadID: 42},
		{ChatID: 2, GroupCode: "241-337", OffsetMin: 5, Mode: "all", DiffEnabled: true, CreatedAt: created, ThreadID: 0},
		{ChatID: 3, GroupCode: "241-337", OffsetMin: 60, Mode: "all", DiffEnabled: false, CreatedAt: created, ThreadID: 7},
	}
	for _, u := range users {
		if err := st.UpsertUser(u); err != nil {
			t.Fatalf("UpsertUser(%d): %v", u.ChatID, err)
		}
	}

	got, ok, err := st.UserByChatID(1)
	if err != nil {
		t.Fatalf("UserByChatID(1): %v", err)
	}
	if !ok || got.ThreadID != 42 {
		t.Fatalf("UserByChatID(1) = (%+v, %v), want ThreadID=42", got, ok)
	}
	got, ok, err = st.UserByChatID(2)
	if err != nil {
		t.Fatalf("UserByChatID(2): %v", err)
	}
	if !ok || got.ThreadID != 0 {
		t.Fatalf("UserByChatID(2) = (%+v, %v), want ThreadID=0", got, ok)
	}

	all, err := st.AllUsers()
	if err != nil {
		t.Fatalf("AllUsers: %v", err)
	}
	wantThreads := map[int64]int64{1: 42, 2: 0, 3: 7}
	if len(all) != len(wantThreads) {
		t.Fatalf("AllUsers len = %d, want %d", len(all), len(wantThreads))
	}
	for _, u := range all {
		if u.ThreadID != wantThreads[u.ChatID] {
			t.Fatalf("AllUsers chat %d ThreadID = %d, want %d", u.ChatID, u.ThreadID, wantThreads[u.ChatID])
		}
	}

	group, err := st.UsersOfGroup("241-337")
	if err != nil {
		t.Fatalf("UsersOfGroup: %v", err)
	}
	if len(group) != 2 {
		t.Fatalf("UsersOfGroup len = %d, want 2: %+v", len(group), group)
	}
	gotThreads := map[int64]int64{}
	for _, u := range group {
		gotThreads[u.ChatID] = u.ThreadID
	}
	if gotThreads[1] != 42 || gotThreads[2] != 0 {
		t.Fatalf("UsersOfGroup ThreadIDs = %v, want {1:42, 2:0}", gotThreads)
	}

	// Upsert replaces ThreadID along with the other fields.
	users[0].ThreadID = 99
	if err := st.UpsertUser(users[0]); err != nil {
		t.Fatalf("UpsertUser(update ThreadID): %v", err)
	}
	got, ok, err = st.UserByChatID(1)
	if err != nil {
		t.Fatalf("UserByChatID(1) after update: %v", err)
	}
	if !ok || got.ThreadID != 99 {
		t.Fatalf("UserByChatID(1) after update = (%+v, %v), want ThreadID=99", got, ok)
	}
}

func TestUsersListingAndGroupFilter(t *testing.T) {
	st := openTestStore(t)
	created := time.Date(2026, time.December, 23, 10, 0, 0, 0, time.UTC)
	users := []User{
		{ChatID: 1, GroupCode: "241-337", OffsetMin: 10, Mode: "first", DiffEnabled: true, CreatedAt: created},
		{ChatID: 2, GroupCode: "241-337", OffsetMin: 5, Mode: "all", DiffEnabled: false, CreatedAt: created},
		{ChatID: 3, GroupCode: "241-337", OffsetMin: 60, Mode: "all", DiffEnabled: true, CreatedAt: created},
		{ChatID: 4, GroupCode: "999-000", OffsetMin: 10, Mode: "first", DiffEnabled: true, CreatedAt: created},
	}
	for _, u := range users {
		if err := st.UpsertUser(u); err != nil {
			t.Fatalf("UpsertUser(%d): %v", u.ChatID, err)
		}
	}

	all, err := st.AllUsers()
	if err != nil {
		t.Fatalf("AllUsers: %v", err)
	}
	if len(all) != len(users) {
		t.Fatalf("AllUsers len = %d, want %d", len(all), len(users))
	}

	group, err := st.UsersOfGroup("241-337")
	if err != nil {
		t.Fatalf("UsersOfGroup: %v", err)
	}
	if len(group) != 2 {
		t.Fatalf("UsersOfGroup len = %d, want 2: %+v", len(group), group)
	}
	for _, u := range group {
		if u.GroupCode != "241-337" || !u.DiffEnabled {
			t.Fatalf("UsersOfGroup returned %+v, want 241-337 with DiffEnabled", u)
		}
		if u.ChatID == 2 {
			t.Fatal("UsersOfGroup included user with diff_enabled=false")
		}
	}

	none, err := st.UsersOfGroup("000-000")
	if err != nil {
		t.Fatalf("UsersOfGroup(empty): %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("UsersOfGroup(empty) = %+v, want none", none)
	}
}

func TestAlarmRepo(t *testing.T) {
	st := openTestStore(t)
	day := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
	next := time.Date(2026, time.December, 24, 8, 30, 0, 0, time.UTC)
	deadline := time.Date(2026, time.December, 24, 9, 50, 0, 0, time.UTC)

	// Test cycle: zero DayDate, Test=true.
	testAlarm := Alarm{
		ChatID:     10,
		Slot:       0,
		NextFireAt: next.Add(10 * time.Minute),
		Deadline:   deadline.Add(10 * time.Minute),
		AckToken:   "tok-test",
		Test:       true,
	}
	if err := st.SaveAlarm(testAlarm); err != nil {
		t.Fatalf("SaveAlarm(test): %v", err)
	}
	got, ok, err := st.AlarmByChat(10)
	if err != nil {
		t.Fatalf("AlarmByChat(10): %v", err)
	}
	if !ok {
		t.Fatal("AlarmByChat(10): ok = false, want true")
	}
	if !got.Test {
		t.Fatalf("AlarmByChat(10).Test = false, want true")
	}
	if !got.DayDate.IsZero() {
		t.Fatalf("AlarmByChat(10).DayDate = %v, want zero", got.DayDate)
	}
	if got.ChatID != testAlarm.ChatID || got.Slot != testAlarm.Slot ||
		!got.NextFireAt.Equal(testAlarm.NextFireAt) || !got.Deadline.Equal(testAlarm.Deadline) ||
		got.AckToken != testAlarm.AckToken {
		t.Fatalf("AlarmByChat(10) = %+v, want %+v", got, testAlarm)
	}

	// Regular alarm, inserted with an earlier NextFireAt than the test alarm.
	regAlarm := Alarm{
		ChatID:     20,
		DayDate:    day,
		Slot:       3,
		NextFireAt: next,
		Deadline:   deadline,
		AckToken:   "tok-reg",
	}
	if err := st.SaveAlarm(regAlarm); err != nil {
		t.Fatalf("SaveAlarm(reg): %v", err)
	}
	got, ok, err = st.AlarmByChat(20)
	if err != nil {
		t.Fatalf("AlarmByChat(20): %v", err)
	}
	if !ok {
		t.Fatal("AlarmByChat(20): ok = false, want true")
	}
	if got.Test {
		t.Fatal("AlarmByChat(20).Test = true, want false")
	}
	if got.ChatID != regAlarm.ChatID || got.Slot != regAlarm.Slot ||
		!got.DayDate.Equal(regAlarm.DayDate) || !got.NextFireAt.Equal(regAlarm.NextFireAt) ||
		!got.Deadline.Equal(regAlarm.Deadline) || got.AckToken != regAlarm.AckToken {
		t.Fatalf("AlarmByChat(20) = %+v, want %+v", got, regAlarm)
	}

	// Alarms are ordered by NextFireAt ascending.
	alarms, err := st.Alarms()
	if err != nil {
		t.Fatalf("Alarms: %v", err)
	}
	if len(alarms) != 2 {
		t.Fatalf("Alarms len = %d, want 2", len(alarms))
	}
	if alarms[0].ChatID != 20 || alarms[1].ChatID != 10 {
		t.Fatalf("Alarms order = [%d, %d], want [20, 10]", alarms[0].ChatID, alarms[1].ChatID)
	}

	// Upsert overwrites by chat_id.
	regAlarm.Slot = 4
	regAlarm.AckToken = "tok-new"
	if err := st.SaveAlarm(regAlarm); err != nil {
		t.Fatalf("SaveAlarm(overwrite): %v", err)
	}
	got, ok, err = st.AlarmByChat(20)
	if err != nil {
		t.Fatalf("AlarmByChat(20) after overwrite: %v", err)
	}
	if !ok || got.Slot != 4 || got.AckToken != "tok-new" {
		t.Fatalf("AlarmByChat(20) after overwrite = %+v ok=%v, want slot=4 ack=tok-new", got, ok)
	}
	alarms, err = st.Alarms()
	if err != nil {
		t.Fatalf("Alarms after overwrite: %v", err)
	}
	if len(alarms) != 2 {
		t.Fatalf("Alarms after overwrite len = %d, want 2", len(alarms))
	}

	// Delete removes the row.
	if err := st.DeleteAlarm(10); err != nil {
		t.Fatalf("DeleteAlarm(10): %v", err)
	}
	_, ok, err = st.AlarmByChat(10)
	if err != nil {
		t.Fatalf("AlarmByChat(10) after delete: %v", err)
	}
	if ok {
		t.Fatal("AlarmByChat(10) after delete: ok = true, want false")
	}
	alarms, err = st.Alarms()
	if err != nil {
		t.Fatalf("Alarms after delete: %v", err)
	}
	if len(alarms) != 1 || alarms[0].ChatID != 20 {
		t.Fatalf("Alarms after delete = %+v, want only chat 20", alarms)
	}
}

func TestDialogRepo(t *testing.T) {
	st := openTestStore(t)

	_, _, ok, err := st.DialogByChat(77)
	if err != nil {
		t.Fatalf("DialogByChat(absent): %v", err)
	}
	if ok {
		t.Fatal("DialogByChat(absent): ok = true, want false")
	}

	if err := st.SetDialog(77, "await_group", "tmp-payload"); err != nil {
		t.Fatalf("SetDialog: %v", err)
	}
	step, tmp, ok, err := st.DialogByChat(77)
	if err != nil {
		t.Fatalf("DialogByChat: %v", err)
	}
	if !ok || step != "await_group" || tmp != "tmp-payload" {
		t.Fatalf("DialogByChat = (%q, %q, %v), want (await_group, tmp-payload, true)", step, tmp, ok)
	}

	if err := st.SetDialog(77, "menu", ""); err != nil {
		t.Fatalf("SetDialog overwrite: %v", err)
	}
	step, tmp, ok, err = st.DialogByChat(77)
	if err != nil {
		t.Fatalf("DialogByChat after overwrite: %v", err)
	}
	if !ok || step != "menu" || tmp != "" {
		t.Fatalf("DialogByChat after overwrite = (%q, %q, %v), want (menu, \"\", true)", step, tmp, ok)
	}

	if err := st.DeleteDialog(77); err != nil {
		t.Fatalf("DeleteDialog: %v", err)
	}
	_, _, ok, err = st.DialogByChat(77)
	if err != nil {
		t.Fatalf("DialogByChat after delete: %v", err)
	}
	if ok {
		t.Fatal("DialogByChat after delete: ok = true, want false")
	}
}

func TestScheduleCacheRepo(t *testing.T) {
	st := openTestStore(t)
	sem := []byte(`{"status":"ok","grid":{"2026-12-24":{"1":[{"sbj":"Матан"}]}}}`)
	ses := []byte{0x00, 0x01, 0xff, '"', '\n', 'x'}
	msk := time.FixedZone("MSK", 3*60*60)
	fetched := time.Date(2026, time.December, 23, 20, 0, 0, 0, msk)

	_, _, _, ok, err := st.ScheduleCache("241-337")
	if err != nil {
		t.Fatalf("ScheduleCache(absent): %v", err)
	}
	if ok {
		t.Fatal("ScheduleCache(absent): ok = true, want false")
	}

	if err := st.SaveScheduleCache("241-337", sem, ses, fetched); err != nil {
		t.Fatalf("SaveScheduleCache: %v", err)
	}
	gotSem, gotSes, gotAt, ok, err := st.ScheduleCache("241-337")
	if err != nil {
		t.Fatalf("ScheduleCache: %v", err)
	}
	if !ok {
		t.Fatal("ScheduleCache: ok = false, want true")
	}
	if !bytes.Equal(gotSem, sem) {
		t.Fatalf("sem payload = %q, want %q", gotSem, sem)
	}
	if !bytes.Equal(gotSes, ses) {
		t.Fatalf("ses payload = %x, want %x", gotSes, ses)
	}
	if !gotAt.Equal(fetched) {
		t.Fatalf("fetchedAt = %v, want %v", gotAt, fetched)
	}

	// Overwrite by group_code.
	sem2 := []byte(`{"status":"ok","grid":{}}`)
	if err := st.SaveScheduleCache("241-337", sem2, nil, fetched.Add(time.Hour)); err != nil {
		t.Fatalf("SaveScheduleCache overwrite: %v", err)
	}
	gotSem, gotSes, gotAt, ok, err = st.ScheduleCache("241-337")
	if err != nil {
		t.Fatalf("ScheduleCache after overwrite: %v", err)
	}
	if !ok || !bytes.Equal(gotSem, sem2) || len(gotSes) != 0 || !gotAt.Equal(fetched.Add(time.Hour)) {
		t.Fatalf("ScheduleCache after overwrite = (%q, %x, %v, %v)", gotSem, gotSes, gotAt, ok)
	}
}

func TestSnapshotRepo(t *testing.T) {
	st := openTestStore(t)
	at := time.Date(2026, time.December, 23, 22, 0, 0, 0, time.UTC)

	_, _, ok, err := st.Snapshot("241-337")
	if err != nil {
		t.Fatalf("Snapshot(absent): %v", err)
	}
	if ok {
		t.Fatal("Snapshot(absent): ok = true, want false")
	}

	canon := `{"days":[],"sbj":"Матан"}`
	if err := st.SaveSnapshot("241-337", canon, at); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	got, gotAt, ok, err := st.Snapshot("241-337")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !ok || got != canon || !gotAt.Equal(at) {
		t.Fatalf("Snapshot = (%q, %v, %v), want (%q, %v, true)", got, gotAt, ok, canon, at)
	}

	canon2 := `{"days":[{"date":"2026-12-24"}]}`
	if err := st.SaveSnapshot("241-337", canon2, at.Add(time.Hour)); err != nil {
		t.Fatalf("SaveSnapshot overwrite: %v", err)
	}
	got, gotAt, ok, err = st.Snapshot("241-337")
	if err != nil {
		t.Fatalf("Snapshot after overwrite: %v", err)
	}
	if !ok || got != canon2 || !gotAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("Snapshot after overwrite = (%q, %v, %v), want (%q, %v, true)", got, gotAt, ok, canon2, at.Add(time.Hour))
	}
}

func diffStateColumns(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(diff_state)")
	if err != nil {
		t.Fatalf("PRAGMA table_info(diff_state): %v", err)
	}
	defer rows.Close()

	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan diff_state table_info: %v", err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("diff_state table_info rows: %v", err)
	}
	return cols
}

func TestFreshOpenDiffStateHasLastDiffColumns(t *testing.T) {
	st := openTestStore(t)
	cols := diffStateColumns(t, st.db)
	if !cols["last_diff"] {
		t.Fatal("fresh Open: diff_state table has no last_diff column")
	}
	if !cols["last_diff_at"] {
		t.Fatal("fresh Open: diff_state table has no last_diff_at column")
	}
}

func TestLegacyDBMigratesDiffStateLastDiff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-diff.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open(legacy): %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE diff_state (
		group_code TEXT PRIMARY KEY,
		snapshot TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create legacy diff_state table: %v", err)
	}
	if _, err := raw.Exec(
		`INSERT INTO diff_state (group_code, snapshot, updated_at)
		 VALUES ('241-337', '{"sem|2026-12-24|1":[]}', '2026-12-23T11:00:00Z')`,
	); err != nil {
		t.Fatalf("insert legacy diff_state: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open(legacy): %v", err)
	}
	defer st.Close()

	cols := diffStateColumns(t, st.db)
	if !cols["last_diff"] {
		t.Fatal("legacy Open: diff_state table has no last_diff column after migration")
	}
	if !cols["last_diff_at"] {
		t.Fatal("legacy Open: diff_state table has no last_diff_at column after migration")
	}

	canon, at, ok, err := st.Snapshot("241-337")
	if err != nil {
		t.Fatalf("Snapshot(legacy): %v", err)
	}
	wantAt := time.Date(2026, time.December, 23, 11, 0, 0, 0, time.UTC)
	if !ok || canon != `{"sem|2026-12-24|1":[]}` || !at.Equal(wantAt) {
		t.Fatalf("legacy snapshot = (%q, %v, %v), want preserved canonical data and time", canon, at, ok)
	}

	text, diffAt, ok, err := st.LastDiff("241-337")
	if err != nil {
		t.Fatalf("LastDiff(legacy): %v", err)
	}
	if !ok || text != "" || !diffAt.IsZero() {
		t.Fatalf("LastDiff(legacy) = (%q, %v, %v), want empty text, zero time, ok=true", text, diffAt, ok)
	}

	// Re-opening the migrated DB must be idempotent.
	if err := st.Close(); err != nil {
		t.Fatalf("close migrated db: %v", err)
	}
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open(legacy): %v", err)
	}
	defer st2.Close()
	if canon, _, ok, err := st2.Snapshot("241-337"); err != nil || !ok || canon != `{"sem|2026-12-24|1":[]}` {
		t.Fatalf("Snapshot after reopen = (%q, %v, %v), want preserved data", canon, ok, err)
	}
}

func TestLastDiffRepoRoundtripAndOverwrite(t *testing.T) {
	st := openTestStore(t)
	at := time.Date(2026, time.December, 23, 22, 0, 0, 0, time.UTC)

	if _, _, ok, err := st.LastDiff("241-337"); err != nil || ok {
		t.Fatalf("LastDiff(absent) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	text := "📋 Изменения в расписании\nГруппа 241-337\n\ntext"
	if err := st.SaveLastDiff("241-337", text, at); err != nil {
		t.Fatalf("SaveLastDiff: %v", err)
	}
	got, gotAt, ok, err := st.LastDiff("241-337")
	if err != nil {
		t.Fatalf("LastDiff: %v", err)
	}
	if !ok || got != text || !gotAt.Equal(at) {
		t.Fatalf("LastDiff = (%q, %v, %v), want (%q, %v, true)", got, gotAt, ok, text, at)
	}

	// Saving a snapshot must not wipe the stored last diff and must preserve
	// the snapshot when the diff is later updated.
	canon := `{"sem|2026-12-24|1":[]}`
	snapAt := at.Add(time.Minute)
	if err := st.SaveSnapshot("241-337", canon, snapAt); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	if got, gotAt, ok, err := st.LastDiff("241-337"); err != nil || !ok || got != text || !gotAt.Equal(at) {
		t.Fatalf("LastDiff after SaveSnapshot = (%q, %v, %v, %v), want preserved diff", got, gotAt, ok, err)
	}

	// Overwrite with empty text clears the diff.
	later := at.Add(2 * time.Hour)
	if err := st.SaveLastDiff("241-337", "", later); err != nil {
		t.Fatalf("SaveLastDiff(overwrite empty): %v", err)
	}
	got, gotAt, ok, err = st.LastDiff("241-337")
	if err != nil {
		t.Fatalf("LastDiff after overwrite: %v", err)
	}
	if !ok || got != "" || !gotAt.Equal(later) {
		t.Fatalf("LastDiff after overwrite = (%q, %v, %v), want (\"\", %v, true)", got, gotAt, ok, later)
	}
	if gotCanon, gotSnapAt, ok, err := st.Snapshot("241-337"); err != nil || !ok || gotCanon != canon || !gotSnapAt.Equal(snapAt) {
		t.Fatalf("Snapshot after SaveLastDiff = (%q, %v, %v, %v), want preserved snapshot", gotCanon, gotSnapAt, ok, err)
	}
}
