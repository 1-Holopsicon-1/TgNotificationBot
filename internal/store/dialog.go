package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// SetDialog upserts the dialog FSM state for chatID.
func (s *Store) SetDialog(chatID int64, step, tmp string) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO dialog_state (chat_id, step, tmp) VALUES (?, ?, ?)`,
		chatID, step, tmp,
	)
	if err != nil {
		return fmt.Errorf("set dialog %d: %w", chatID, err)
	}
	return nil
}

// DialogByChat returns the dialog state for chatID, or ok=false when absent.
func (s *Store) DialogByChat(chatID int64) (step, tmp string, ok bool, err error) {
	var stepS, tmpS sql.NullString
	err = s.db.QueryRow(
		`SELECT step, tmp FROM dialog_state WHERE chat_id = ?`,
		chatID,
	).Scan(&stepS, &tmpS)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("get dialog %d: %w", chatID, err)
	}
	return stepS.String, tmpS.String, true, nil
}

// DeleteDialog removes the dialog state for chatID.
func (s *Store) DeleteDialog(chatID int64) error {
	if _, err := s.db.Exec(`DELETE FROM dialog_state WHERE chat_id = ?`, chatID); err != nil {
		return fmt.Errorf("delete dialog %d: %w", chatID, err)
	}
	return nil
}
