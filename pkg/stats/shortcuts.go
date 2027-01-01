package stats

import (
	"database/sql"
	"errors"
	"strings"
)

// Shortcut is a user's own name for a channel or a group of channels.
type Shortcut struct {
	ID       int64
	Name     string // lowercase, without @
	Channels []string
	Shadows  bool // there is a real channel with this name
}

// Shortcuts returns all shortcuts of a user by name.
func (s *Store) Shortcuts(userID int64) ([]Shortcut, error) {
	rows, err := s.db.Query(`SELECT id, name, channels, shadows FROM shortcuts WHERE user_id = ? ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var all []Shortcut
	for rows.Next() {
		var sc Shortcut
		var channels string
		if err := rows.Scan(&sc.ID, &sc.Name, &channels, &sc.Shadows); err != nil {
			return nil, err
		}
		sc.Channels = strings.Fields(channels)
		all = append(all, sc)
	}
	return all, rows.Err()
}

// ShortcutChannels returns channels of the user's shortcut with the name in any case, or nil if there is none.
func (s *Store) ShortcutChannels(userID int64, name string) ([]string, error) {
	var channels string
	err := s.db.QueryRow(`SELECT channels FROM shortcuts WHERE user_id = ? AND name = ?`,
		userID, strings.ToLower(name)).Scan(&channels)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return strings.Fields(channels), err
}

// SaveShortcut adds a shortcut if its ID is zero, or changes an existing one. It returns the ID.
func (s *Store) SaveShortcut(userID int64, sc Shortcut) (int64, error) {
	channels := strings.Join(sc.Channels, " ")
	if sc.ID != 0 {
		_, err := s.db.Exec(`UPDATE shortcuts SET name = ?, channels = ?, shadows = ? WHERE id = ? AND user_id = ?`,
			sc.Name, channels, sc.Shadows, sc.ID, userID)
		return sc.ID, err
	}
	res, err := s.db.Exec(`INSERT INTO shortcuts (user_id, name, channels, shadows) VALUES (?, ?, ?, ?)`,
		userID, sc.Name, channels, sc.Shadows)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeleteShortcut deletes a user's shortcut.
func (s *Store) DeleteShortcut(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM shortcuts WHERE id = ? AND user_id = ?`, id, userID)
	return err
}
