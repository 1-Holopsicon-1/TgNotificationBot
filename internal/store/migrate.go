package store

import "database/sql"

// migrations is the idempotent DDL for the schema defined in spec §5.
var migrations = []string{
	`CREATE TABLE IF NOT EXISTS users (
		chat_id INTEGER PRIMARY KEY,
		thread_id INTEGER NOT NULL DEFAULT 0,
		group_code TEXT NOT NULL,
		offset_min INTEGER NOT NULL,
		repeat_sec INTEGER NOT NULL DEFAULT 60,
		mode TEXT NOT NULL,
		diff_enabled INTEGER NOT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS alarms (
		chat_id INTEGER,
		day_date TEXT,
		slot INTEGER,
		next_fire_at TEXT NOT NULL,
		deadline TEXT NOT NULL,
		ack_token TEXT,
		test INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(chat_id)
	)`,
	`CREATE TABLE IF NOT EXISTS schedule_cache (
		group_code TEXT PRIMARY KEY,
		payload_sem TEXT NOT NULL,
		payload_ses TEXT NOT NULL,
		fetched_at TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS diff_state (
		group_code TEXT PRIMARY KEY,
		snapshot TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		last_diff TEXT NOT NULL DEFAULT '',
		last_diff_at TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS dialog_state (
		chat_id INTEGER PRIMARY KEY,
		step TEXT,
		tmp TEXT
	)`,
}

func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, stmt := range migrations {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	if err := ensureColumnUsersThreadID(tx); err != nil {
		return err
	}
	if err := ensureColumnUsersRepeatSec(tx); err != nil {
		return err
	}
	if err := ensureColumnDiffStateLastDiff(tx); err != nil {
		return err
	}
	if err := ensureColumnDiffStateLastDiffAt(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ensureColumnUsersThreadID adds users.thread_id to databases created before
// the column existed. It is a no-op when the column is already present.
func ensureColumnUsersThreadID(tx *sql.Tx) error {
	has, err := usersHasColumn(tx, "thread_id")
	if err != nil || has {
		return err
	}
	_, err = tx.Exec(`ALTER TABLE users ADD COLUMN thread_id INTEGER NOT NULL DEFAULT 0`)
	return err
}

// ensureColumnUsersRepeatSec adds users.repeat_sec to databases created before
// the column existed. It is a no-op when the column is already present.
func ensureColumnUsersRepeatSec(tx *sql.Tx) error {
	has, err := usersHasColumn(tx, "repeat_sec")
	if err != nil || has {
		return err
	}
	_, err = tx.Exec(`ALTER TABLE users ADD COLUMN repeat_sec INTEGER NOT NULL DEFAULT 60`)
	return err
}

// ensureColumnDiffStateLastDiff adds diff_state.last_diff to databases created
// before the column existed. It is a no-op when the column is already present.
func ensureColumnDiffStateLastDiff(tx *sql.Tx) error {
	has, err := tableHasColumn(tx, "diff_state", "last_diff")
	if err != nil || has {
		return err
	}
	_, err = tx.Exec(`ALTER TABLE diff_state ADD COLUMN last_diff TEXT NOT NULL DEFAULT ''`)
	return err
}

// ensureColumnDiffStateLastDiffAt adds diff_state.last_diff_at to databases
// created before the column existed. It is a no-op when already present.
func ensureColumnDiffStateLastDiffAt(tx *sql.Tx) error {
	has, err := tableHasColumn(tx, "diff_state", "last_diff_at")
	if err != nil || has {
		return err
	}
	_, err = tx.Exec(`ALTER TABLE diff_state ADD COLUMN last_diff_at TEXT NOT NULL DEFAULT ''`)
	return err
}

// usersHasColumn reports whether the users table has a column with name.
func usersHasColumn(tx *sql.Tx, column string) (bool, error) {
	return tableHasColumn(tx, "users", column)
}

// tableHasColumn reports whether table has a column with name.
func tableHasColumn(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	has := false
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
			_ = rows.Close()
			return false, err
		}
		if name == column {
			has = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	return has, nil
}
