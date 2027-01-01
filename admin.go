package main

import (
	"crypto/subtle"
	"fmt"
	"html"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

// Settings keys.
const (
	settingSearches = "notify_searches"
	settingSent     = "notify_sent"
	settingNewUsers = "notify_new_users"
)

const listSize = 20

// The settings are toggled with buttons, or commands of the same name as their key.
var settings = []struct{ key, description string }{
	{settingSearches, "Searches for an emote"},
	{settingSent, "Sends an emote"},
	{settingNewUsers, "Uses the bot for the first time"},
}

var adminCommands = []tb.Command{
	{Text: "stats", Description: "Totals and tops"},
	{Text: "searches", Description: "Latest searches"},
	{Text: "sent", Description: "Latest sent emotes"},
	{Text: "users", Description: "All users"},
	{Text: "settings", Description: "Notification settings"},
	{Text: settingSearches, Description: "Toggle search notifications"},
	{Text: settingSent, Description: "Toggle sent emote notifications"},
	{Text: settingNewUsers, Description: "Toggle new user notifications"},
	{Text: "help", Description: "Commands and filters"},
	{Text: "logout", Description: "Stop being an admin"},
}

const filterHelp = `<b>Filters</b> for /stats, /searches and /sent, in any combination. The common ones are also buttons:
<code>@username</code> or <code>123456</code> (user ID)
<code>today</code> <code>yesterday</code> <code>24h</code> <code>7d</code>
<code>2026-01-31</code> <code>2026-01-01..2026-01-31</code>
<code>channel:xqc</code> <code>text:pepe</code>
<code>-@username</code> <code>-123456</code> <code>-channel:xqc</code> to exclude, any number of them
<code>exact</code> <code>exactci</code> <code>fuzzy</code> <code>caption</code>
<code>page:2</code> (lists only)

Example: <code>/searches @someone 7d channel:xqc</code>`

type admin struct {
	store *stats.Store
	now   func() time.Time
}

// reply is a message to an admin.
type reply struct {
	text    string
	buttons *tb.ReplyMarkup

	// State of a panel, if it's one.
	view, args string
}

func (r reply) options() []interface{} {
	options := []interface{}{tb.ModeHTML, tb.NoPreview}
	if r.buttons != nil { // telebot panics on nil
		options = append(options, r.buttons)
	}
	return options
}

// registerAdmin lets users become admins by sending the secret to the bot,
// and adds commands and buttons that only admins can use. Other messages are passed to onText.
func registerAdmin(b *tb.Bot, store *stats.Store, secret string, notify notifier, onLogin func(), onText func(*tb.Message)) error {
	// Changing the secret removes everyone who used the old one.
	if err := store.RevokeAdmins(secret); err != nil {
		return err
	}
	admins, err := store.Admins()
	if err != nil {
		return err
	}
	for _, id := range admins {
		setCommands(b, id, true) // they could have changed since the last deployment
	}

	a := admin{store: store, now: time.Now}

	b.Handle(tb.OnText, func(m *tb.Message) {
		if m.Sender == nil || !m.Private() ||
			subtle.ConstantTimeCompare([]byte(strings.TrimSpace(m.Text)), []byte(secret)) != 1 {
			onText(m)
			return
		}
		a.login(b, m, secret, notify)
		onLogin()
	})

	// The webhook is public, so updates can be forged. That's why replies and edits always
	// go to the admin's own chat, which has their user ID, and not to the chat in the update.
	isAdmin := func(u *tb.User) bool {
		if u == nil {
			return false
		}
		ok, err := store.IsAdmin(int64(u.ID))
		if err != nil {
			log.Println("could not check admin:", err)
		}
		return ok
	}

	handle := func(command string, run func(userID int64, args string) (reply, error)) {
		b.Handle("/"+command, func(m *tb.Message) {
			if !m.Private() || !isAdmin(m.Sender) {
				return
			}
			userID := int64(m.Sender.ID)
			r, err := run(userID, m.Payload)
			if err != nil {
				r = reply{text: "❌ " + html.EscapeString(err.Error())}
			}
			sent, err := b.Send(&tb.Chat{ID: userID}, r.text, r.options()...)
			if err == nil && r.view != "" {
				err = store.SavePanel(userID, sent.ID, r.view, r.args)
			}
			if err != nil {
				log.Println("could not reply to admin:", err)
			}
		})
	}

	var mu sync.Mutex // so that quick presses are applied one after another
	handleButton := func(action string, press func(userID int64, messageID int, data string) (reply, error)) {
		b.Handle(&tb.InlineButton{Unique: action}, func(c *tb.Callback) {
			if c.Message == nil || !isAdmin(c.Sender) {
				return
			}
			mu.Lock()
			defer mu.Unlock()

			userID := int64(c.Sender.ID)
			response := &tb.CallbackResponse{}
			r, err := press(userID, c.Message.ID, c.Data)
			if err == nil {
				err = edit(b, tb.StoredMessage{MessageID: strconv.Itoa(c.Message.ID), ChatID: userID}, r)
			}
			if err == nil && r.view != "" {
				err = store.SavePanel(userID, c.Message.ID, r.view, r.args)
			}
			if err != nil {
				log.Println("could not handle button:", err)
				response.Text = "❌ " + truncate(err.Error(), 150)
			}
			if err := b.Respond(c, response); err != nil {
				log.Println("could not respond to button:", err)
			}
		})
	}

	handle("help", a.help)
	handle("users", a.users)
	for _, v := range viewOptions {
		view := v.value
		handle(view, func(_ int64, args string) (reply, error) { return a.panel(view, args) })
	}
	for _, action := range []string{actionView, actionSet, actionPick, actionExclude, actionClear, actionRefresh} {
		action := action
		handleButton(action, func(userID int64, messageID int, data string) (reply, error) {
			return a.press(userID, messageID, action, data)
		})
	}

	handle("settings", func(userID int64, _ string) (reply, error) { return a.settings(userID) })
	for _, s := range settings {
		key := s.key
		handle(key, func(userID int64, _ string) (reply, error) { return a.toggle(userID, key) })
	}
	handleButton(actionToggle, func(userID int64, _ int, key string) (reply, error) { return a.toggle(userID, key) })

	handle("logout", func(userID int64, _ string) (reply, error) {
		if err := store.RemoveAdmin(userID); err != nil {
			return reply{}, err
		}
		setCommands(b, userID, false)
		return reply{text: "You are no longer an admin."}, nil
	})
	return nil
}

// login makes the sender of the secret an admin.
func (a admin) login(b *tb.Bot, m *tb.Message, secret string, notify notifier) {
	userID := int64(m.Sender.ID)
	others, err := a.store.Admins()
	if err != nil {
		log.Println("could not read admins:", err)
	}
	isNew, err := a.store.AddAdmin(userID, secret)
	if err != nil {
		log.Println("could not add admin:", err)
		return
	}

	// Don't leave the secret in the chat history.
	if err := b.Delete(tb.StoredMessage{MessageID: strconv.Itoa(m.ID), ChatID: userID}); err != nil {
		log.Println("could not delete the message with the secret:", err)
	}
	setCommands(b, userID, true)
	notify(userID, "🔑 You are an admin. Send /help to see the commands.")
	if isNew {
		for _, id := range others {
			notify(id, fmt.Sprintf("🔑 New admin: %s", userLabel(statsUser(*m.Sender))))
		}
	}
}

// setCommands shows or hides the menu with admin commands in the user's chat.
func setCommands(b *tb.Bot, userID int64, show bool) {
	method := "deleteMyCommands"
	params := map[string]interface{}{
		"scope": map[string]interface{}{"type": "chat", "chat_id": userID},
	}
	if show {
		method = "setMyCommands"
		// These replace the commands that everyone has.
		params["commands"] = append(append([]tb.Command{}, adminCommands...), userCommands...)
	}
	if _, err := b.Raw(method, params); err != nil {
		log.Println("could not change admin commands:", err)
	}
}

// edit replaces a message that the bot has sent.
func edit(b *tb.Bot, msg tb.Editable, r reply) error {
	_, err := b.Edit(msg, r.text, r.options()...)
	if err != nil && strings.Contains(err.Error(), "message is not modified") {
		return nil // e.g. nothing new after a refresh
	}
	return err
}

func (a admin) help(int64, string) (reply, error) {
	var sb strings.Builder
	for _, c := range adminCommands {
		fmt.Fprintf(&sb, "/%s - %s\n", c.Text, c.Description)
	}
	return reply{text: sb.String() + "\n" + filterHelp}, nil
}

func (a admin) settings(userID int64) (reply, error) {
	var rows [][]tb.InlineButton
	for _, s := range settings {
		on, err := a.store.Enabled(userID, s.key)
		if err != nil {
			return reply{}, err
		}
		state := "❌"
		if on {
			state = "✅"
		}
		rows = append(rows, []tb.InlineButton{button(actionToggle, state+" "+s.description, s.key)})
	}
	return reply{
		text: "<b>⚙️ Notify me when someone…</b>\n\nTap to turn on or off. " +
			"Your own activity is recorded but never notified.",
		buttons: &tb.ReplyMarkup{InlineKeyboard: rows},
	}, nil
}

func (a admin) toggle(userID int64, key string) (reply, error) {
	for _, s := range settings {
		if s.key == key {
			if _, err := a.store.Toggle(userID, key); err != nil {
				return reply{}, err
			}
			return a.settings(userID)
		}
	}
	return reply{}, fmt.Errorf("unknown setting %q", key)
}

func (a admin) stats(f stats.Filter, args string) (string, error) {
	s, err := a.store.Summary(f, a.now())
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "<b>📊 Stats</b>%s\n\nSearches: %d (%d without results)\nSent: %d\nUsers: %d\n",
		filterLabel(args), s.Searches, s.NoResults, s.Sent, s.Users)

	if len(s.TopUsers) > 0 {
		sb.WriteString("\n<b>Top users</b>\n")
		for _, u := range s.TopUsers {
			fmt.Fprintf(&sb, "%s: 🔍 %d 📤 %d\n", userLabel(u.User), u.Searches, u.Sent)
		}
	}
	for _, top := range []struct {
		title  string
		counts []stats.Count
	}{
		{"Top searches", s.TopSearches},
		{"Top channels", s.TopChannels},
		{"Top sent emotes", s.TopEmotes},
	} {
		if len(top.counts) == 0 {
			continue
		}
		fmt.Fprintf(&sb, "\n<b>%s</b>\n", top.title)
		for _, c := range top.counts {
			fmt.Fprintf(&sb, "<code>%s</code>: %d\n", html.EscapeString(truncate(c.Name, 40)), c.N)
		}
	}
	if len(s.Days) > 0 {
		sb.WriteString("\n<b>By day</b>\n")
		for _, d := range s.Days {
			fmt.Fprintf(&sb, "%s: 🔍 %d 📤 %d\n", d.Date.Format("2006-01-02"), d.Searches, d.Sent)
		}
	}
	return sb.String(), nil
}

// list returns a page of events and the number of pages.
func (a admin) list(kind, title string, label func(stats.Event) string, f stats.Filter, page int, args string) (string, int, error) {
	events, total, err := a.store.List(kind, f, listSize, (page-1)*listSize)
	if err != nil {
		return "", 0, err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "<b>%s</b>%s\n\n", title, filterLabel(args))
	for _, e := range events {
		fmt.Fprintf(&sb, "%s %s: %s\n", a.format(e.At), userLabel(e.User), label(e))
	}
	sb.WriteString(pageLabel(page, total))
	return sb.String(), pageCount(total), nil
}

func (a admin) users(_ int64, args string) (reply, error) {
	_, page, err := stats.ParseFilter(args, a.now())
	if err != nil {
		return reply{}, err
	}
	if setArg(strings.ToLower(args), argPage, "") != "" {
		return reply{}, fmt.Errorf("only page:N works here, use /stats to filter")
	}
	users, total, err := a.store.Users(listSize, (page-1)*listSize)
	if err != nil {
		return reply{}, err
	}

	var sb strings.Builder
	sb.WriteString("<b>👥 Users</b>, recently active first\n\n")
	for _, u := range users {
		id := ""
		if u.Username != "" {
			id = fmt.Sprintf(" (<code>%d</code>)", u.ID)
		}
		fmt.Fprintf(&sb, "%s%s: 🔍 %d 📤 %d, first %s, last %s\n",
			userLabel(u.User), id, u.Searches, u.Sent, a.format(u.FirstSeen), a.format(u.LastSeen))
	}
	sb.WriteString(pageLabel(page, total))
	if page < pageCount(total) {
		fmt.Fprintf(&sb, ". Next: <code>/users page:%d</code>", page+1)
	}
	return reply{text: sb.String()}, nil
}

func (a admin) format(t time.Time) string {
	return t.In(a.now().Location()).Format("2006-01-02 15:04")
}

func filterLabel(args string) string {
	if args = strings.TrimSpace(args); args == "" {
		return ""
	}
	return ": " + html.EscapeString(truncate(args, 100))
}

func pageCount(total int) int {
	return (total + listSize - 1) / listSize
}

func pageLabel(page, total int) string {
	if total == 0 {
		return "Nothing here yet."
	}
	return fmt.Sprintf("\nPage %d of %d, %d total", page, pageCount(total), total)
}
