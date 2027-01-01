package main

import (
	"fmt"
	"html"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

const (
	maxShortcuts     = 50
	maxGroupChannels = 10
	maxChannelLength = 35 // in bytes, as button data is limited to 64

	shortcutsStart = "shortcuts" // parameter of /start
	actionShortcut = "shortcut"  // data is a verb and its argument, see press
)

var shortcutName = regexp.MustCompile(`^[\p{L}\p{N}_]{1,20}$`)

// shortcuts lets users give their own names to channels and groups of channels.
// All of it happens in one message, which is edited after a press or an answer.
type shortcuts struct {
	b     *tb.Bot
	store *stats.Store
	// exists reports whether there is a channel with this name.
	exists func(name string) (bool, error)

	mu     sync.Mutex
	users  map[int64]*sync.Mutex // so that quick presses are applied one after another
	drafts map[int64]*draft
}

// draft is a question that a user has to answer with a message.
type draft struct {
	messageID int   // where it's asked
	id        int64 // the shortcut to change, zero for a new one
	adding    bool  // asks for channels, otherwise for a name
	channels  []string
	name      string // belongs to a real channel, so it has to be confirmed
}

func registerShortcuts(b *tb.Bot, store *stats.Store, exists func(string) (bool, error)) *shortcuts {
	s := &shortcuts{
		b:      b,
		store:  store,
		exists: exists,
		users:  make(map[int64]*sync.Mutex),
		drafts: make(map[int64]*draft),
	}
	b.Handle("/shortcuts", func(m *tb.Message) {
		if m.Sender != nil && m.Private() {
			s.open(int64(m.Sender.ID))
		}
	})
	b.Handle(tb.OnText, s.answer)

	// Like for admins, replies always go to the user's own chat, as updates can be forged.
	b.Handle(&tb.InlineButton{Unique: actionShortcut}, func(c *tb.Callback) {
		if c.Message == nil || c.Sender == nil {
			return
		}
		userID := int64(c.Sender.ID)
		defer s.lock(userID)()

		response := &tb.CallbackResponse{}
		r, err := s.press(userID, c.Message.ID, c.Data)
		if err == nil {
			err = edit(b, tb.StoredMessage{MessageID: strconv.Itoa(c.Message.ID), ChatID: userID}, r)
		}
		if err != nil {
			log.Println("could not handle shortcut button:", err)
			response.Text = "❌ Something went wrong, send /shortcuts again"
		}
		if err := b.Respond(c, response); err != nil {
			log.Println("could not respond to button:", err)
		}
	})
	return s
}

// lock waits for other updates of the user to be handled and returns a function that lets the next one go.
func (s *shortcuts) lock(userID int64) (unlock func()) {
	s.mu.Lock()
	user := s.users[userID]
	if user == nil {
		user = &sync.Mutex{}
		s.users[userID] = user
	}
	s.mu.Unlock()
	user.Lock()
	return user.Unlock
}

func (s *shortcuts) draft(userID int64) *draft {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.drafts[userID]
}

// setDraft replaces the question to the user, or removes it if it's nil.
func (s *shortcuts) setDraft(userID int64, d *draft) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d == nil {
		delete(s.drafts, userID)
	} else {
		s.drafts[userID] = d
	}
}

// open sends a new message with the user's shortcuts.
func (s *shortcuts) open(userID int64) {
	defer s.lock(userID)()
	s.setDraft(userID, nil)
	r, err := s.list(userID)
	if err != nil {
		log.Println("could not read shortcuts:", err)
		r = reply{text: "❌ Something went wrong, try again later."}
	}
	if _, err := s.b.Send(&tb.Chat{ID: userID}, r.text, r.options()...); err != nil {
		log.Println("could not send shortcuts:", err)
	}
}

// answer handles a message with an answer to the last question, if there is one.
func (s *shortcuts) answer(m *tb.Message) {
	if m.Sender == nil || !m.Private() {
		return
	}
	userID := int64(m.Sender.ID)
	defer s.lock(userID)()

	d := s.draft(userID)
	if d == nil {
		return
	}
	r, err := s.fill(userID, d, m.Text)
	if err != nil {
		log.Println("could not save shortcut:", err)
		r = reply{text: "❌ Something went wrong, send /shortcuts to try again."}
	}

	// Keep only the message with buttons in the chat.
	if err := s.b.Delete(tb.StoredMessage{MessageID: strconv.Itoa(m.ID), ChatID: userID}); err != nil {
		log.Println("could not delete the answer:", err)
	}
	if err := edit(s.b, tb.StoredMessage{MessageID: strconv.Itoa(d.messageID), ChatID: userID}, r); err == nil {
		return
	}
	sent, err := s.b.Send(&tb.Chat{ID: userID}, r.text, r.options()...) // the user could have deleted it
	if err != nil {
		log.Println("could not reply:", err)
		return
	}
	d.messageID = sent.ID
}

func (s *shortcuts) fill(userID int64, d *draft, text string) (reply, error) {
	if d.adding {
		return s.addChannels(userID, d, text)
	}
	return s.setName(userID, d, text)
}

// press handles a button.
func (s *shortcuts) press(userID int64, messageID int, data string) (reply, error) {
	parts := append(strings.SplitN(data, " ", 3), "", "")
	verb, arg, channel := parts[0], parts[1], parts[2]
	d := s.draft(userID)

	// These continue the current question.
	if verb == "name" || verb == "anyway" {
		if d == nil || d.adding || d.messageID != messageID {
			return s.list(userID) // it was asked before a restart, or in another message
		}
		if verb == "name" {
			return s.setName(userID, d, arg)
		}
		if d.name == "" {
			return s.askName(userID, d, "")
		}
		return s.save(userID, d, d.name, true)
	}

	s.setDraft(userID, nil)
	if verb == "new" {
		all, err := s.store.Shortcuts(userID)
		if err != nil || len(all) >= maxShortcuts {
			return s.list(userID)
		}
		d = &draft{messageID: messageID, adding: true}
		s.setDraft(userID, d)
		return s.askChannels(d, ""), nil
	}

	id, _ := strconv.ParseInt(arg, 10, 64)
	sc, err := s.find(userID, id)
	if err != nil || sc == nil {
		return s.list(userID) // also if it's already deleted
	}
	switch verb {
	case "open":
		return s.show(*sc, ""), nil
	case "add", "rename":
		d = &draft{messageID: messageID, id: id, adding: verb == "add", channels: sc.Channels}
		s.setDraft(userID, d)
		if d.adding {
			return s.askChannels(d, ""), nil
		}
		return s.askName(userID, d, "")
	case "remove":
		var kept []string
		for _, c := range sc.Channels {
			if c != channel {
				kept = append(kept, c)
			}
		}
		if len(kept) > 0 {
			sc.Channels = kept
			if _, err := s.store.SaveShortcut(userID, *sc); err != nil {
				return reply{}, err
			}
		}
		return s.show(*sc, ""), nil
	case "delete":
		return reply{
			text: fmt.Sprintf("🗑 Delete <b>@%s</b>?", sc.Name),
			buttons: &tb.ReplyMarkup{InlineKeyboard: [][]tb.InlineButton{{
				shortcutButton("🗑 Delete", "deleted", id), shortcutButton("Keep it", "open", id),
			}}},
		}, nil
	case "deleted":
		if err := s.store.DeleteShortcut(userID, id); err != nil {
			return reply{}, err
		}
	}
	return s.list(userID)
}

func (s *shortcuts) find(userID, id int64) (*stats.Shortcut, error) {
	all, err := s.store.Shortcuts(userID)
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, err
}

func shortcutButton(label, verb string, id int64) tb.InlineButton {
	return button(actionShortcut, label, fmt.Sprint(verb, " ", id))
}

// list shows all shortcuts.
func (s *shortcuts) list(userID int64) (reply, error) {
	all, err := s.store.Shortcuts(userID)
	if err != nil {
		return reply{}, err
	}

	var sb strings.Builder
	sb.WriteString("<b>⚡ Your shortcuts</b>\n\n")
	var rows [][]tb.InlineButton
	for i, sc := range all {
		warning := ""
		if sc.Shadows {
			warning = " ⚠️"
		}
		fmt.Fprintf(&sb, "<b>@%s</b> → %s%s\n", sc.Name, html.EscapeString(strings.Join(sc.Channels, ", ")), warning)
		if i%3 == 0 {
			rows = append(rows, nil)
		}
		last := len(rows) - 1
		rows[last] = append(rows[last], shortcutButton(shortcutIcon(sc)+" @"+sc.Name, "open", sc.ID))
	}
	if len(all) == 0 {
		fmt.Fprintf(&sb, "Give a channel a short name, or put several channels in one group:\n\n"+
			"<b>@mel</b> → melharucos\n<b>@team</b> → xqc, lirik, shroud\n\n"+
			"Then search with <code>@%s @team pepe</code>. Only you see your shortcuts.", s.b.Me.Username)
	} else {
		sb.WriteString("\nTap one to change it.")
	}
	if len(all) < maxShortcuts {
		rows = append(rows, []tb.InlineButton{button(actionShortcut, "➕ New shortcut or group", "new")})
	}
	return reply{text: sb.String(), buttons: &tb.ReplyMarkup{InlineKeyboard: rows}}, nil
}

func shortcutIcon(sc stats.Shortcut) string {
	if len(sc.Channels) > 1 {
		return "👥"
	}
	return "👤"
}

// show shows one shortcut.
func (s *shortcuts) show(sc stats.Shortcut, note string) reply {
	var sb strings.Builder
	sb.WriteString(note)
	fmt.Fprintf(&sb, "%s <b>@%s</b>\n\n", shortcutIcon(sc), sc.Name)
	for _, c := range sc.Channels {
		fmt.Fprintf(&sb, "• %s\n", html.EscapeString(c))
	}
	fmt.Fprintf(&sb, "\nSearch with <code>@%s @%s pepe</code>", s.b.Me.Username, sc.Name)
	if sc.Shadows {
		fmt.Fprintf(&sb, "\n\n⚠️ 7TV also has a channel called <b>%s</b>. You can't search it while this shortcut has its name.", sc.Name)
	}

	rows := [][]tb.InlineButton{{{Text: "🔍 Try it here", InlineQueryChat: "@" + sc.Name + " "}}}
	if len(sc.Channels) > 1 {
		for i, c := range sc.Channels {
			if i%2 == 0 {
				rows = append(rows, nil)
			}
			last := len(rows) - 1
			rows[last] = append(rows[last], button(actionShortcut, "✖️ "+c, fmt.Sprint("remove ", sc.ID, " ", c)))
		}
	}
	change := []tb.InlineButton{shortcutButton("✏️ Rename", "rename", sc.ID)}
	if len(sc.Channels) < maxGroupChannels {
		change = append([]tb.InlineButton{shortcutButton("➕ Add channels", "add", sc.ID)}, change...)
	}
	rows = append(rows, change, []tb.InlineButton{
		button(actionShortcut, "⬅️ Back", "list"), shortcutButton("🗑 Delete", "delete", sc.ID),
	})
	return reply{text: sb.String(), buttons: &tb.ReplyMarkup{InlineKeyboard: rows}}
}

func cancelButton(d *draft) []tb.InlineButton {
	if d.id != 0 {
		return []tb.InlineButton{shortcutButton("⬅️ Cancel", "open", d.id)}
	}
	return []tb.InlineButton{button(actionShortcut, "⬅️ Cancel", "list")}
}

func (s *shortcuts) askChannels(d *draft, problem string) reply {
	text := "<b>Which channel?</b>\n\nSend me its name, for example <code>melharucos</code>.\n\n" +
		"To make a group, send several: <code>xqc lirik shroud</code>"
	if d.id != 0 {
		text = "<b>Which channels to add?</b>\n\nSend me one or several names, for example <code>xqc lirik</code>."
	}
	return reply{text: problem + text, buttons: &tb.ReplyMarkup{InlineKeyboard: [][]tb.InlineButton{cancelButton(d)}}}
}

// addChannels takes channels that the user has sent.
func (s *shortcuts) addChannels(userID int64, d *draft, text string) (reply, error) {
	all, err := s.store.Shortcuts(userID)
	if err != nil {
		return reply{}, err
	}
	own := make(map[string][]string)
	for _, sc := range all {
		if sc.ID != d.id { // in its own group, the name means the real channel
			own[sc.Name] = sc.Channels
		}
	}

	channels := append([]string{}, d.channels...)
	known := make(map[string]bool)
	for _, c := range channels {
		known[c] = true
	}
	var added []string // need a check
	for _, name := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return strings.ContainsRune(" ,;\n\t", r) }) {
		name = strings.TrimRight(name, "/")
		name = strings.TrimPrefix(name[strings.LastIndexByte(name, '/')+1:], "@") // links work too
		names := own[name]
		if names == nil {
			names = []string{name}
		}
		for _, c := range names {
			if c == "" || known[c] {
				continue
			}
			known[c] = true
			channels = append(channels, c)
			if own[name] == nil {
				added = append(added, c)
			}
		}
	}
	if len(channels) == len(d.channels) {
		return s.askChannels(d, "❌ There are no new channels in that message.\n\n"), nil
	}
	if len(channels) > maxGroupChannels {
		return s.askChannels(d, fmt.Sprintf("❌ A group can have up to %d channels.\n\n", maxGroupChannels)), nil
	}

	found, errs := make([]bool, len(added)), make([]error, len(added))
	var wg sync.WaitGroup
	for i, c := range added {
		if len(c) > maxChannelLength {
			continue
		}
		wg.Add(1)
		go func(i int, c string) {
			defer wg.Done()
			found[i], errs[i] = s.exists(c)
		}(i, c)
	}
	wg.Wait()
	var missing []string
	for i, c := range added {
		if errs[i] != nil {
			log.Println("could not check a channel:", errs[i])
			return s.askChannels(d, "❌ 7TV isn't responding, send it again a bit later.\n\n"), nil
		}
		if !found[i] {
			missing = append(missing, html.EscapeString(truncate(c, 40)))
		}
	}
	if len(missing) > 0 {
		return s.askChannels(d, fmt.Sprintf("❌ Not found on 7TV: <b>%s</b>\n\n", strings.Join(missing, ", "))), nil
	}

	if d.id == 0 {
		d.channels, d.adding = channels, false
		return s.askName(userID, d, "")
	}
	sc, err := s.find(userID, d.id)
	if err != nil {
		return reply{}, err
	}
	s.setDraft(userID, nil)
	if sc == nil {
		return s.list(userID)
	}
	sc.Channels = channels
	if _, err := s.store.SaveShortcut(userID, *sc); err != nil {
		return reply{}, err
	}
	return s.show(*sc, "✅ Added.\n\n"), nil
}

func (s *shortcuts) askName(userID int64, d *draft, problem string) (reply, error) {
	d.name = ""
	what := "<b>" + html.EscapeString(strings.Join(d.channels, ", ")) + "</b>"
	rows := [][]tb.InlineButton{cancelButton(d)}
	if d.id == 0 && len(d.channels) == 1 {
		// Offer the beginning of the channel's name.
		all, err := s.store.Shortcuts(userID)
		if err != nil {
			return reply{}, err
		}
		taken := make(map[string]bool)
		for _, sc := range all {
			taken[sc.Name] = true
		}
		var offers []tb.InlineButton
		channel := []rune(d.channels[0])
		for _, n := range []int{1, 3, 4} {
			if n < len(channel) && shortcutName.MatchString(string(channel[:n])) && !taken[string(channel[:n])] {
				offers = append(offers, button(actionShortcut, "@"+string(channel[:n]), "name "+string(channel[:n])))
			}
		}
		if len(offers) > 0 {
			rows = append([][]tb.InlineButton{offers}, rows...)
		}
	}
	return reply{
		text:    problem + "<b>What to call it?</b>\n\nSend me a short name for " + what + ", for example <code>mel</code>.",
		buttons: &tb.ReplyMarkup{InlineKeyboard: rows},
	}, nil
}

// setName takes a name that the user has sent or picked.
func (s *shortcuts) setName(userID int64, d *draft, text string) (reply, error) {
	name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(text)), "@")
	if !shortcutName.MatchString(name) {
		return s.askName(userID, d, "❌ A name can have up to 20 letters, digits and underscores, without spaces.\n\n")
	}
	if len(d.channels) == 1 && d.channels[0] == name {
		return s.askName(userID, d, "❌ The channel already has this name.\n\n")
	}
	all, err := s.store.Shortcuts(userID)
	if err != nil {
		return reply{}, err
	}
	for _, sc := range all {
		if sc.Name == name && sc.ID != d.id {
			return s.askName(userID, d, fmt.Sprintf("❌ You already have <b>@%s</b>.\n\n", name))
		}
	}

	shadows, err := s.exists(name)
	if err != nil {
		log.Println("could not check a name:", err)
		return s.askName(userID, d, "❌ 7TV isn't responding, send the name again a bit later.\n\n")
	}
	if !shadows {
		return s.save(userID, d, name, false)
	}
	d.name = name
	return reply{
		text: fmt.Sprintf("⚠️ <b>@%[1]s is a real channel on 7TV</b>\n\nWith this name, <code>@%[1]s</code> will search %[2]s, "+
			"and you won't be able to search the real %[1]s.\n\nUse it anyway, or send me another name.",
			name, "<b>"+html.EscapeString(strings.Join(d.channels, ", "))+"</b>"),
		buttons: &tb.ReplyMarkup{InlineKeyboard: [][]tb.InlineButton{
			{button(actionShortcut, "⚠️ Use it anyway", "anyway")}, cancelButton(d),
		}},
	}, nil
}

func (s *shortcuts) save(userID int64, d *draft, name string, shadows bool) (reply, error) {
	sc := stats.Shortcut{ID: d.id, Name: name, Channels: d.channels, Shadows: shadows}
	id, err := s.store.SaveShortcut(userID, sc)
	if err != nil {
		return reply{}, err
	}
	s.setDraft(userID, nil)
	sc.ID = id
	return s.show(sc, "✅ Saved.\n\n"), nil
}
