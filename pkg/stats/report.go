package stats

import (
	"time"
)

const (
	topSize     = 10
	summaryDays = 7
)

// Count is how many times something happened.
type Count struct {
	Name string
	N    int
}

// UserCount is a user's activity.
type UserCount struct {
	User
	FirstSeen time.Time
	LastSeen  time.Time
	Searches  int
	Sent      int
}

// DayCount is a day's activity.
type DayCount struct {
	Date     time.Time
	Searches int
	Sent     int
}

// Summary aggregates events.
type Summary struct {
	Searches  int
	NoResults int
	Sent      int
	Users     int

	TopUsers    []UserCount
	TopSearches []Count
	TopChannels []Count
	TopEmotes   []Count
	Days        []DayCount // latest first, at most a week
}

// Summary aggregates the events matching the filter.
func (s *Store) Summary(f Filter, now time.Time) (Summary, error) {
	var sum Summary
	where, args := f.where()

	err := s.db.QueryRow(`SELECT
		COALESCE(SUM(kind = 'search'), 0), COALESCE(SUM(kind = 'search' AND results <= 0), 0),
		COALESCE(SUM(kind = 'sent'), 0), COUNT(DISTINCT user_id)
		FROM events WHERE `+where, args...).Scan(&sum.Searches, &sum.NoResults, &sum.Sent, &sum.Users)
	if err != nil {
		return sum, err
	}

	sum.TopUsers, err = s.users(`SELECT u.*, SUM(kind = 'search'), SUM(kind = 'sent')
		FROM events JOIN users u ON u.id = user_id WHERE `+where+`
		GROUP BY u.id ORDER BY COUNT(*) DESC, u.id LIMIT ?`, append(args, topSize)...)
	if err != nil {
		return sum, err
	}
	if sum.TopSearches, err = s.top("text", KindSearch, where, args); err != nil {
		return sum, err
	}
	if sum.TopChannels, err = s.top("channel", KindSearch, where, args); err != nil {
		return sum, err
	}
	if sum.TopEmotes, err = s.top("emote_name", KindSent, where, args); err != nil {
		return sum, err
	}

	end := now
	if !f.Until.IsZero() && f.Until.Before(end) {
		end = f.Until.Add(-time.Second)
	}
	for i := 0; i < summaryDays; i++ {
		date := time.Date(end.Year(), end.Month(), end.Day()-i, 0, 0, 0, 0, end.Location())
		next := date.AddDate(0, 0, 1)
		if !f.Since.IsZero() && !next.After(f.Since) {
			break
		}
		day := DayCount{Date: date}
		err := s.db.QueryRow(`SELECT COALESCE(SUM(kind = 'search'), 0), COALESCE(SUM(kind = 'sent'), 0)
			FROM events WHERE `+where+` AND ts >= ? AND ts < ?`,
			append(args, date.Unix(), next.Unix())...).Scan(&day.Searches, &day.Sent)
		if err != nil {
			return sum, err
		}
		sum.Days = append(sum.Days, day)
	}
	return sum, nil
}

// List returns a page of events of a kind, latest first, and the total number of them.
func (s *Store) List(kind string, f Filter, limit, offset int) ([]Event, int, error) {
	where, args := f.where()
	where += " AND kind = ?"
	args = append(args, kind)

	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.Query(`SELECT ts, kind, u.id, u.username, u.name,
		raw, text, channel, mode, caption, results, emote_name, emote_url
		FROM events JOIN users u ON u.id = user_id WHERE `+where+`
		ORDER BY ts DESC, events.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var events []Event
	for rows.Next() {
		var e Event
		var ts int64
		if err := rows.Scan(&ts, &e.Kind, &e.User.ID, &e.User.Username, &e.User.Name,
			&e.Raw, &e.Text, &e.Channel, &e.Mode, &e.Caption, &e.Results, &e.Emote.Name, &e.Emote.URL); err != nil {
			return nil, 0, err
		}
		e.At = time.Unix(ts, 0)
		events = append(events, e)
	}
	return events, total, rows.Err()
}

// Users returns a page of users, the most recently active first, and the total number of them.
func (s *Store) Users(limit, offset int) ([]UserCount, int, error) {
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return nil, 0, err
	}
	users, err := s.users(`SELECT u.*, COALESCE(SUM(kind = 'search'), 0), COALESCE(SUM(kind = 'sent'), 0)
		FROM users u LEFT JOIN events ON u.id = user_id
		GROUP BY u.id ORDER BY last_seen DESC, u.id LIMIT ? OFFSET ?`, limit, offset)
	return users, total, err
}

func (s *Store) users(query string, args ...interface{}) ([]UserCount, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []UserCount
	for rows.Next() {
		var u UserCount
		var first, last int64
		if err := rows.Scan(&u.ID, &u.Username, &u.Name, &first, &last, &u.Searches, &u.Sent); err != nil {
			return nil, err
		}
		u.FirstSeen, u.LastSeen = time.Unix(first, 0), time.Unix(last, 0)
		users = append(users, u)
	}
	return users, rows.Err()
}

// top counts the most common non-empty values of a column.
func (s *Store) top(column, kind, where string, args []interface{}) ([]Count, error) {
	rows, err := s.db.Query(`SELECT `+column+`, COUNT(*) FROM events
		WHERE `+where+` AND kind = ? AND `+column+` != ''
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT ?`, append(args, kind, topSize)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var counts []Count
	for rows.Next() {
		var c Count
		if err := rows.Scan(&c.Name, &c.N); err != nil {
			return nil, err
		}
		counts = append(counts, c)
	}
	return counts, rows.Err()
}
