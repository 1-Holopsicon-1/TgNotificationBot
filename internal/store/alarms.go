package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// SaveAlarm inserts or replaces the active alarm cycle for a chat_id.
func (s *Store) SaveAlarm(a Alarm) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO alarms (chat_id, day_date, slot, next_fire_at, deadline, ack_token, test)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		a.ChatID, timeText(a.DayDate), a.Slot, timeText(a.NextFireAt), timeText(a.Deadline),
		a.AckToken, boolInt(a.Test),
	)
	if err != nil {
		return fmt.Errorf("save alarm %d: %w", a.ChatID, err)
	}
	return nil
}

// DeleteAlarm removes the active alarm cycle for chatID.
func (s *Store) DeleteAlarm(chatID int64) error {
	if _, err := s.db.Exec(`DELETE FROM alarms WHERE chat_id = ?`, chatID); err != nil {
		return fmt.Errorf("delete alarm %d: %w", chatID, err)
	}
	return nil
}

// AlarmByChat returns the alarm for chatID, or ok=false when absent.
func (s *Store) AlarmByChat(chatID int64) (Alarm, bool, error) {
	row := s.db.QueryRow(
		`SELECT chat_id, day_date, slot, next_fire_at, deadline, ack_token, test
		 FROM alarms WHERE chat_id = ?`,
		chatID,
	)
	a, err := scanAlarm(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Alarm{}, false, nil
	}
	if err != nil {
		return Alarm{}, false, fmt.Errorf("get alarm %d: %w", chatID, err)
	}
	return a, true, nil
}

// Alarms returns all alarms ordered by NextFireAt ascending.
func (s *Store) Alarms() ([]Alarm, error) {
	rows, err := s.db.Query(
		`SELECT chat_id, day_date, slot, next_fire_at, deadline, ack_token, test
		 FROM alarms ORDER BY next_fire_at, chat_id`,
	)
	if err != nil {
		return nil, fmt.Errorf("list alarms: %w", err)
	}
	defer rows.Close()

	var alarms []Alarm
	for rows.Next() {
		a, err := scanAlarm(rows)
		if err != nil {
			return nil, fmt.Errorf("scan alarm: %w", err)
		}
		alarms = append(alarms, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list alarms: %w", err)
	}
	return alarms, nil
}

func scanAlarm(sc scanner) (Alarm, error) {
	var (
		a                Alarm
		dayS, nextS, dlS string
		ackToken         sql.NullString
		testInt          int
	)
	if err := sc.Scan(&a.ChatID, &dayS, &a.Slot, &nextS, &dlS, &ackToken, &testInt); err != nil {
		return Alarm{}, err
	}
	day, err := timeFromText(dayS)
	if err != nil {
		return Alarm{}, fmt.Errorf("alarm %d day_date: %w", a.ChatID, err)
	}
	next, err := timeFromText(nextS)
	if err != nil {
		return Alarm{}, fmt.Errorf("alarm %d next_fire_at: %w", a.ChatID, err)
	}
	deadline, err := timeFromText(dlS)
	if err != nil {
		return Alarm{}, fmt.Errorf("alarm %d deadline: %w", a.ChatID, err)
	}
	a.DayDate = day
	a.NextFireAt = next
	a.Deadline = deadline
	a.AckToken = ackToken.String
	a.Test = testInt != 0
	return a, nil
}
