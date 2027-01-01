// Package stats persists bot usage and admin settings in SQLite.
package stats

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go driver, works without CGO
)

// Kinds of recorded events.
const (
	KindSearch = "search"
	KindSent   = "sent"
)

// Search modes.
const (
	ModeFuzzy   = "fuzzy"
	ModeExact   = "exact"
	ModeExactCI = "exactci"
)

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id         INTEGER PRIMARY KEY,
	username   TEXT NOT NULL,
	name       TEXT NOT NULL,
	first_seen INTEGER NOT NULL,
	last_seen  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS events (
	id         INTEGER PRIMARY KEY,
	ts         INTEGER NOT NULL,
	kind       TEXT NOT NULL,
	user_id    INTEGER NOT NULL,
	raw        TEXT NOT NULL,
	text       TEXT NOT NULL, -- lowercased
	channel    TEXT NOT NULL, -- lowercased
	mode       TEXT NOT NULL,
	caption    INTEGER NOT NULL,
	results    INTEGER NOT NULL, -- searches only, -1 if the search failed
	emote_name TEXT NOT NULL, -- sent only
	emote_url  TEXT NOT NULL  -- sent only
);
CREATE INDEX IF NOT EXISTS events_ts ON events (ts);
CREATE INDEX IF NOT EXISTS events_user ON events (user_id, ts);
CREATE TABLE IF NOT EXISTS emotes (
	id   INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	url  TEXT NOT NULL,
	UNIQUE (name, url)
);
CREATE TABLE IF NOT EXISTS admins (
	user_id     INTEGER PRIMARY KEY,
	secret_hash TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS admin_settings (
	user_id INTEGER NOT NULL,
	key     TEXT NOT NULL,
	value   INTEGER NOT NULL,
	PRIMARY KEY (user_id, key)
);
CREATE TABLE IF NOT EXISTS admin_panels (
	user_id    INTEGER NOT NULL,
	message_id INTEGER NOT NULL,
	view       TEXT NOT NULL,
	args       TEXT NOT NULL,
	PRIMARY KEY (user_id, message_id)
);
CREATE TABLE IF NOT EXISTS guide_hidden (
	user_id INTEGER PRIMARY KEY
);
CREATE TABLE IF NOT EXISTS shortcuts (
	id       INTEGER PRIMARY KEY,
	user_id  INTEGER NOT NULL,
	name     TEXT NOT NULL, -- lowercased
	channels TEXT NOT NULL, -- space-separated
	shadows  INTEGER NOT NULL,
	UNIQUE (user_id, name)
);
CREATE TABLE IF NOT EXISTS uploads (
	key     TEXT PRIMARY KEY,
	file_id TEXT NOT NULL
);`

// User is somebody who used the bot.
type User struct {
	ID       int64
	Username string
	Name     string
}

// Event is a search or a sent emote.
type Event struct {
	At      time.Time
	Kind    string
	User    User // only ID is stored with the event
	Raw     string
	Text    string
	Channel string
	Mode    string
	Caption bool
	Results int
	Emote   Emote
}

// Emote is an emote offered as an inline result.
type Emote struct {
	Name string
	URL  string
}

// Store is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// Open opens the database at path, creating it and its directory if needed.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	// SQLite allows a single writer; one connection avoids lock errors.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("could not open stats database %q: %w", path, err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Touch saves the user's current name and reports whether they are new.
func (s *Store) Touch(u User, at time.Time) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO users VALUES (?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.Name, at.Unix(), at.Unix())
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return n == 1, err
	}
	_, err = s.db.Exec(`UPDATE users SET username = ?, name = ?, last_seen = ? WHERE id = ?`,
		u.Username, u.Name, at.Unix(), u.ID)
	return false, err
}

// Add records an event.
func (s *Store) Add(e Event) error {
	_, err := s.db.Exec(`INSERT INTO events
		(ts, kind, user_id, raw, text, channel, mode, caption, results, emote_name, emote_url)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.At.Unix(), e.Kind, e.User.ID, e.Raw, strings.ToLower(e.Text), strings.ToLower(e.Channel),
		e.Mode, e.Caption, e.Results, e.Emote.Name, e.Emote.URL)
	return err
}

// EmoteIDs returns a stable ID for each emote, to look it up later with Emote.
func (s *Store) EmoteIDs(emotes []Emote) ([]int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	ids := make([]int64, len(emotes))
	for i, e := range emotes {
		// The no-op update makes RETURNING work for existing rows.
		err := tx.QueryRow(`INSERT INTO emotes (name, url) VALUES (?, ?)
			ON CONFLICT (name, url) DO UPDATE SET name = excluded.name RETURNING id`, e.Name, e.URL).Scan(&ids[i])
		if err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

// Emote returns the emote with an ID given by EmoteIDs.
func (s *Store) Emote(id int64) (Emote, error) {
	var e Emote
	err := s.db.QueryRow(`SELECT name, url FROM emotes WHERE id = ?`, id).Scan(&e.Name, &e.URL)
	return e, err
}
