package stats

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const dateLayout = "2006-01-02"

// Filter narrows down events. Zero fields match everything.
type Filter struct {
	UserID   int64
	Username string
	Since    time.Time // inclusive
	Until    time.Time // exclusive
	Channel  string
	Mode     string
	Text     string
	Caption  bool

	NotUserIDs   []int64
	NotUsernames []string
	NotChannels  []string
}

// ParseFilter parses space-separated filters, such as "@user 7d channel:xqc page:2".
// Users and channels are excluded with a minus, such as "-@user -channel:xqc".
// Dates are in now's time zone. The returned page is 1-based.
func ParseFilter(args string, now time.Time) (Filter, int, error) {
	var f Filter
	page := 1
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	for _, arg := range strings.Fields(strings.ToLower(args)) {
		key, value := arg, ""
		if i := strings.IndexByte(arg, ':'); i >= 0 {
			key, value = arg[:i], arg[i+1:]
		}

		switch {
		case key == "page" && value != "":
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > 1e6 {
				return f, 0, fmt.Errorf("bad page %q", value)
			}
			page = n
		case key == "channel" && value != "":
			f.Channel = strings.TrimPrefix(value, "@")
		case key == "-channel" && strings.TrimPrefix(value, "@") != "":
			f.NotChannels = append(f.NotChannels, strings.TrimPrefix(value, "@"))
		case key == "text" && value != "":
			f.Text = value
		case arg == ModeFuzzy || arg == ModeExact || arg == ModeExactCI:
			f.Mode = arg
		case arg == "caption":
			f.Caption = true
		case arg == "today":
			f.Since, f.Until = today, time.Time{}
		case arg == "yesterday":
			f.Since, f.Until = today.AddDate(0, 0, -1), today
		case len(arg) > 1 && arg[0] == '@':
			f.Username = arg[1:]
		case len(arg) > 2 && strings.HasPrefix(arg, "-@"):
			f.NotUsernames = append(f.NotUsernames, arg[2:])
		default:
			if id, err := strconv.ParseInt(arg, 10, 64); err == nil && id != 0 {
				if id > 0 {
					f.UserID = id
				} else {
					f.NotUserIDs = append(f.NotUserIDs, -id)
				}
				continue
			}
			since, until, ok := parsePeriod(arg, now)
			if !ok {
				return f, 0, fmt.Errorf("unknown filter %q", arg)
			}
			f.Since, f.Until = since, until
		}
	}
	return f, page, nil
}

// parsePeriod parses "24h", "7d", "2026-01-31", and "2026-01-01..2026-01-31"
// where either end can be omitted.
func parsePeriod(s string, now time.Time) (since, until time.Time, ok bool) {
	if n, err := strconv.Atoi(s[:len(s)-1]); err == nil && n > 0 && n <= 1e5 {
		switch s[len(s)-1] {
		case 'h':
			return now.Add(-time.Duration(n) * time.Hour), until, true
		case 'd':
			return now.AddDate(0, 0, -n), until, true
		}
	}

	from, to := s, s
	if i := strings.Index(s, ".."); i >= 0 {
		from, to = s[:i], s[i+2:]
	}
	if from == "" && to == "" {
		return since, until, false
	}
	var err error
	if from != "" {
		if since, err = time.ParseInLocation(dateLayout, from, now.Location()); err != nil {
			return since, until, false
		}
	}
	if to != "" {
		if until, err = time.ParseInLocation(dateLayout, to, now.Location()); err != nil {
			return since, until, false
		}
		until = until.AddDate(0, 0, 1)
	}
	return since, until, true
}

// where returns an SQL condition on the events table and its arguments.
func (f Filter) where() (string, []interface{}) {
	conds := []string{"1"}
	var args []interface{}
	add := func(cond string, arg interface{}) {
		conds = append(conds, cond)
		args = append(args, arg)
	}

	if f.UserID != 0 {
		add("user_id = ?", f.UserID)
	}
	if f.Username != "" {
		add("user_id IN (SELECT id FROM users WHERE username = ? COLLATE NOCASE)", f.Username)
	}
	if !f.Since.IsZero() {
		add("ts >= ?", f.Since.Unix())
	}
	if !f.Until.IsZero() {
		add("ts < ?", f.Until.Unix())
	}
	if f.Channel != "" {
		add("channel = ?", f.Channel)
	}
	if f.Mode != "" {
		add("mode = ?", f.Mode)
	}
	if f.Text != "" {
		add("instr(text, ?) > 0", f.Text)
	}
	if f.Caption {
		add("caption = ?", true)
	}
	for _, id := range f.NotUserIDs {
		add("user_id != ?", id)
	}
	for _, name := range f.NotUsernames {
		add("user_id NOT IN (SELECT id FROM users WHERE username = ? COLLATE NOCASE)", name)
	}
	for _, channel := range f.NotChannels {
		add("channel != ?", channel)
	}
	return strings.Join(conds, " AND "), args
}
