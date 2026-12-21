package stats

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// AddAdmin makes the user an admin and reports whether they were not one before.
func (s *Store) AddAdmin(userID int64, secret string) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO admins VALUES (?, ?)`, userID, hashSecret(secret))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RemoveAdmin makes the user a regular user.
func (s *Store) RemoveAdmin(userID int64) error {
	_, err := s.db.Exec(`DELETE FROM admins WHERE user_id = ?`, userID)
	return err
}

// RevokeAdmins removes admins who were added with a different secret.
func (s *Store) RevokeAdmins(secret string) error {
	_, err := s.db.Exec(`DELETE FROM admins WHERE secret_hash != ?`, hashSecret(secret))
	return err
}

// IsAdmin reports whether the user is an admin.
func (s *Store) IsAdmin(userID int64) (bool, error) {
	var ok bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM admins WHERE user_id = ?)`, userID).Scan(&ok)
	return ok, err
}

// Admins returns the user IDs of all admins.
func (s *Store) Admins() ([]int64, error) {
	return s.userIDs(`SELECT user_id FROM admins ORDER BY user_id`)
}

// AdminsWith returns the user IDs of admins who have a setting on.
func (s *Store) AdminsWith(key string) ([]int64, error) {
	return s.userIDs(`SELECT user_id FROM admins JOIN admin_settings USING (user_id)
		WHERE key = ? AND value = 1 ORDER BY user_id`, key)
}

func (s *Store) userIDs(query string, args ...interface{}) ([]int64, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Enabled reports whether an admin has a setting on. Settings are off by default.
func (s *Store) Enabled(userID int64, key string) (bool, error) {
	var on bool
	err := s.db.QueryRow(`SELECT value FROM admin_settings WHERE user_id = ? AND key = ?`, userID, key).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return on, err
}

// Toggle flips an admin's setting and returns its new value.
func (s *Store) Toggle(userID int64, key string) (bool, error) {
	var on bool
	err := s.db.QueryRow(`INSERT INTO admin_settings VALUES (?, ?, 1)
		ON CONFLICT (user_id, key) DO UPDATE SET value = 1 - value RETURNING value`, userID, key).Scan(&on)
	return on, err
}

// SavePanel saves what a message with buttons in an admin's chat shows.
func (s *Store) SavePanel(userID int64, messageID int, view, args string) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO admin_panels VALUES (?, ?, ?, ?)`, userID, messageID, view, args)
	return err
}

// Panel returns what SavePanel saved.
func (s *Store) Panel(userID int64, messageID int) (view, args string, err error) {
	err = s.db.QueryRow(`SELECT view, args FROM admin_panels WHERE user_id = ? AND message_id = ?`,
		userID, messageID).Scan(&view, &args)
	return view, args, err
}
