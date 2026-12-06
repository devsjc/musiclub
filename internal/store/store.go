package store

import (
	"database/sql"
	"time"
)

// sqliteTime is the layout produced by SQLite's datetime('now'); values are UTC.
const sqliteTime = "2006-01-02 15:04:05"

func parseTime(s string) (time.Time, error) {
	return time.ParseInLocation(sqliteTime, s, time.UTC)
}

func parseNullTime(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := parseTime(s.String)
	return &t, err
}

// notFoundIfUnchanged returns ErrNotFound if the statement matched no row.
func notFoundIfUnchanged(res sql.Result) error {
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNotFound
}
