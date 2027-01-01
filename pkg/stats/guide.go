package stats

import (
	"database/sql"
	"errors"
)

// HideGuide saves whether a user doesn't want to see the guide in inline mode.
func (s *Store) HideGuide(userID int64, hidden bool) error {
	query := `DELETE FROM guide_hidden WHERE user_id = ?`
	if hidden {
		query = `INSERT OR IGNORE INTO guide_hidden VALUES (?)`
	}
	_, err := s.db.Exec(query, userID)
	return err
}

// GuideHidden returns what HideGuide saved.
func (s *Store) GuideHidden(userID int64) (bool, error) {
	var hidden bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM guide_hidden WHERE user_id = ?)`, userID).Scan(&hidden)
	return hidden, err
}

// SaveFileID saves Telegram's ID of an uploaded file.
func (s *Store) SaveFileID(key, fileID string) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO uploads VALUES (?, ?)`, key, fileID)
	return err
}

// FileID returns what SaveFileID saved, or an empty string.
func (s *Store) FileID(key string) (string, error) {
	var fileID string
	err := s.db.QueryRow(`SELECT file_id FROM uploads WHERE key = ?`, key).Scan(&fileID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return fileID, err
}
