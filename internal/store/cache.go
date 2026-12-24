package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SaveScheduleCache upserts the raw schedule payloads and fetch time for group.
func (s *Store) SaveScheduleCache(group string, semRaw, sesRaw []byte, fetchedAt time.Time) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO schedule_cache (group_code, payload_sem, payload_ses, fetched_at)
		 VALUES (?, ?, ?, ?)`,
		group, string(semRaw), string(sesRaw), timeText(fetchedAt),
	)
	if err != nil {
		return fmt.Errorf("save schedule cache %q: %w", group, err)
	}
	return nil
}

// ScheduleCache returns the cached payloads and fetch time for group, or
// ok=false when absent.
func (s *Store) ScheduleCache(group string) (semRaw, sesRaw []byte, fetchedAt time.Time, ok bool, err error) {
	var semS, sesS, atS string
	err = s.db.QueryRow(
		`SELECT payload_sem, payload_ses, fetched_at FROM schedule_cache WHERE group_code = ?`,
		group,
	).Scan(&semS, &sesS, &atS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, nil, time.Time{}, false, fmt.Errorf("get schedule cache %q: %w", group, err)
	}
	at, err := timeFromText(atS)
	if err != nil {
		return nil, nil, time.Time{}, false, fmt.Errorf("schedule cache %q fetched_at: %w", group, err)
	}
	return []byte(semS), []byte(sesS), at, true, nil
}

// SaveSnapshot upserts the canonical schedule snapshot and update time for group.
func (s *Store) SaveSnapshot(group, canon string, at time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO diff_state (group_code, snapshot, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(group_code) DO UPDATE SET
		     snapshot = excluded.snapshot,
		     updated_at = excluded.updated_at`,
		group, canon, timeText(at),
	)
	if err != nil {
		return fmt.Errorf("save snapshot %q: %w", group, err)
	}
	return nil
}

// SaveLastDiff stores the text of the last delivered diff report and its time
// for group. Existing snapshot columns are preserved; when no diff_state row
// exists yet one is created with an empty snapshot.
func (s *Store) SaveLastDiff(group, text string, at time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO diff_state (group_code, snapshot, updated_at, last_diff, last_diff_at)
		 VALUES (?, '', ?, ?, ?)
		 ON CONFLICT(group_code) DO UPDATE SET
		     last_diff = excluded.last_diff,
		     last_diff_at = excluded.last_diff_at`,
		group, timeText(at), text, timeText(at),
	)
	if err != nil {
		return fmt.Errorf("save last diff %q: %w", group, err)
	}
	return nil
}

// LastDiff returns the stored last diff report and its time for group, or
// ok=false when no diff_state row exists.
func (s *Store) LastDiff(group string) (text string, at time.Time, ok bool, err error) {
	var textS, atS string
	err = s.db.QueryRow(
		`SELECT last_diff, last_diff_at FROM diff_state WHERE group_code = ?`,
		group,
	).Scan(&textS, &atS)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("get last diff %q: %w", group, err)
	}
	if atS != "" {
		at, err = timeFromText(atS)
		if err != nil {
			return "", time.Time{}, false, fmt.Errorf("last diff %q last_diff_at: %w", group, err)
		}
	}
	return textS, at, true, nil
}

// Snapshot returns the canonical schedule snapshot and update time for group,
// or ok=false when absent.
func (s *Store) Snapshot(group string) (string, time.Time, bool, error) {
	var canon, atS string
	err := s.db.QueryRow(
		`SELECT snapshot, updated_at FROM diff_state WHERE group_code = ?`,
		group,
	).Scan(&canon, &atS)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("get snapshot %q: %w", group, err)
	}
	at, err := timeFromText(atS)
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("snapshot %q updated_at: %w", group, err)
	}
	return canon, at, true, nil
}
