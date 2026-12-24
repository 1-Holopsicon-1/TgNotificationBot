package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// UpsertUser inserts or replaces the user row keyed by chat_id.
func (s *Store) UpsertUser(u User) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO users (chat_id, thread_id, group_code, offset_min, repeat_sec, mode, diff_enabled, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ChatID, u.ThreadID, u.GroupCode, u.OffsetMin, u.RepeatSec, u.Mode, boolInt(u.DiffEnabled), timeText(u.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("upsert user %d: %w", u.ChatID, err)
	}
	return nil
}

// UserByChatID returns the user for chatID, or ok=false when absent.
func (s *Store) UserByChatID(chatID int64) (User, bool, error) {
	row := s.db.QueryRow(
		`SELECT chat_id, thread_id, group_code, offset_min, repeat_sec, mode, diff_enabled, created_at
		 FROM users WHERE chat_id = ?`,
		chatID,
	)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, fmt.Errorf("get user %d: %w", chatID, err)
	}
	return u, true, nil
}

// AllUsers returns every user ordered by chat_id.
func (s *Store) AllUsers() ([]User, error) {
	rows, err := s.db.Query(
		`SELECT chat_id, thread_id, group_code, offset_min, repeat_sec, mode, diff_enabled, created_at
		 FROM users ORDER BY chat_id`,
	)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return users, nil
}

// UsersOfGroup returns users of group with diff_enabled=1, ordered by chat_id.
func (s *Store) UsersOfGroup(group string) ([]User, error) {
	rows, err := s.db.Query(
		`SELECT chat_id, thread_id, group_code, offset_min, repeat_sec, mode, diff_enabled, created_at
		 FROM users WHERE group_code = ? AND diff_enabled = 1 ORDER BY chat_id`,
		group,
	)
	if err != nil {
		return nil, fmt.Errorf("list users of group %q: %w", group, err)
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user of group %q: %w", group, err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users of group %q: %w", group, err)
	}
	return users, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanUser(sc scanner) (User, error) {
	var (
		u        User
		diffInt  int
		createdS string
	)
	if err := sc.Scan(&u.ChatID, &u.ThreadID, &u.GroupCode, &u.OffsetMin, &u.RepeatSec, &u.Mode, &diffInt, &createdS); err != nil {
		return User{}, err
	}
	created, err := timeFromText(createdS)
	if err != nil {
		return User{}, fmt.Errorf("user %d created_at: %w", u.ChatID, err)
	}
	u.DiffEnabled = diffInt != 0
	u.CreatedAt = created
	return u, nil
}
