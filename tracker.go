package main

import (
	"errors"
	"fmt"
	"html"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Sadzeih/bttv-telegram/pkg/emote"
	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

// Telegram sends a query for nearly every keystroke. A search counts as
// finished once the user stops typing for this long or sends an emote.
const typingDelay = 3 * time.Second

// tracker records bot usage and notifies admins about it.
// A nil tracker does nothing, for when there can be no admins.
type tracker struct {
	store  *stats.Store
	notify notifier
	delay  time.Duration

	mu     sync.Mutex
	typing map[int64]*typing
}

// typing is a search that a user has not finished yet.
type typing struct {
	longest stats.Event // the most complete search so far
	current stats.Event // shorter than longest if the user is erasing it
	timer   *time.Timer
}

func newTracker(store *stats.Store, notify notifier) *tracker {
	return &tracker{
		store:  store,
		notify: notify,
		delay:  typingDelay,
		typing: make(map[int64]*typing),
	}
}

func statsUser(u tb.User) stats.User {
	return stats.User{
		ID:       int64(u.ID),
		Username: u.Username,
		Name:     strings.TrimSpace(u.FirstName + " " + u.LastName),
	}
}

// seen must be called on any inline activity, before recording it.
func (t *tracker) seen(from tb.User) {
	if t == nil {
		return
	}
	user := statsUser(from)
	isNew, err := t.store.Touch(user, time.Now())
	if err != nil {
		log.Println("could not save user:", err)
		return
	}
	if isNew {
		t.notifyIf(settingNewUsers, user, fmt.Sprintf("🆕 New user: %s", userLabel(user)))
	}
}

// searched tracks a search made at the given time. results is negative if it failed.
func (t *tracker) searched(from tb.User, at time.Time, raw string, sq searchQuery, results int) {
	if t == nil {
		return
	}
	e := sq.event(stats.KindSearch, raw)
	e.At, e.User, e.Results = at, statsUser(from), results

	t.mu.Lock()
	defer t.mu.Unlock()

	w := t.typing[e.User.ID]
	if w != nil && at.Before(w.current.At) {
		return // answered later than the next keystroke
	}
	if w != nil && !strings.HasPrefix(raw, w.longest.Raw) && !strings.HasPrefix(w.current.Raw, raw) {
		// Neither typing further nor erasing: it's another search.
		t.finish(w, false)
		w = nil
	}
	if w == nil {
		w = &typing{longest: e}
		w.timer = time.AfterFunc(t.delay, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.finish(w, true)
		})
		t.typing[e.User.ID] = w
	}
	if strings.HasPrefix(raw, w.longest.Raw) {
		w.longest = e
	}
	w.current = e
	w.timer.Reset(t.delay)
}

// sent tracks an emote sent by a user.
func (t *tracker) sent(r *tb.ChosenInlineResult) {
	if t == nil {
		return
	}
	t.seen(r.From)
	if r.ResultID == guideResultID {
		return // not an emote
	}

	e := parseQuery(r.Query).expand(t.store, int64(r.From.ID)).event(stats.KindSent, r.Query)
	e.At, e.User = time.Now(), statsUser(r.From)
	if i := strings.IndexByte(r.ResultID, ':'); i >= 0 {
		id, err := strconv.ParseInt(r.ResultID[i+1:], 10, 64)
		if err == nil {
			e.Emote, err = t.store.Emote(id)
		}
		if err != nil {
			log.Printf("could not find emote for result %q: %v", r.ResultID, err)
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if w := t.typing[e.User.ID]; w != nil {
		t.finish(w, true)
	}
	t.record(e)
}

// finish records a search that is no longer being typed. If the user erased a part of it,
// the rest is also recorded, but only if they settled on it. t.mu must be held.
func (t *tracker) finish(w *typing, settled bool) {
	id := w.current.User.ID
	if t.typing[id] != w {
		return // already finished
	}
	delete(t.typing, id)
	w.timer.Stop()

	t.record(w.longest)
	if settled && w.current.Raw != w.longest.Raw {
		t.record(w.current)
	}
}

func (t *tracker) record(e stats.Event) {
	if err := t.store.Add(e); err != nil {
		log.Println("could not save event:", err)
	}
	if e.Kind == stats.KindSent {
		t.notifyIf(settingSent, e.User, fmt.Sprintf("📤 %s sent %s", userLabel(e.User), sentLabel(e)))
	} else {
		t.notifyIf(settingSearches, e.User, fmt.Sprintf("🔍 %s searched %s", userLabel(e.User), searchLabel(e)))
	}
}

// notifyIf notifies admins who have the setting on, except about themselves.
func (t *tracker) notifyIf(setting string, user stats.User, text string) {
	admins, err := t.store.AdminsWith(setting)
	if err != nil {
		log.Println("could not read settings:", err)
	}
	for _, id := range admins {
		if id != user.ID {
			t.notify(id, text)
		}
	}
}

// resultIDs returns unique IDs for inline results that start at the given offset.
// They let sent find the emote.
func (t *tracker) resultIDs(offset int, emotes []emote.Emote) []string {
	ids := make([]string, len(emotes))
	for i := range emotes {
		ids[i] = strconv.Itoa(offset + i + 1)
	}
	if t == nil {
		return ids
	}

	refs := make([]stats.Emote, len(emotes))
	for i, e := range emotes {
		refs[i] = stats.Emote{Name: e.Name, URL: e.URL}
	}
	emoteIDs, err := t.store.EmoteIDs(refs)
	if err != nil {
		log.Println("could not save emotes:", err)
		return ids
	}
	for i, id := range emoteIDs {
		ids[i] += ":" + strconv.FormatInt(id, 10)
	}
	return ids
}

// notifier sends HTML to a user.
type notifier func(userID int64, html string)

// newNotifier returns a notifier that queues messages and sends them in order.
func newNotifier(b *tb.Bot) notifier {
	type message struct {
		to   *tb.Chat
		text string
	}
	queue := make(chan message, 100)
	go func() {
		for m := range queue {
			_, err := b.Send(m.to, m.text, tb.ModeHTML)
			var flood tb.FloodError
			if errors.As(err, &flood) {
				time.Sleep(time.Duration(flood.RetryAfter) * time.Second)
				_, err = b.Send(m.to, m.text, tb.ModeHTML)
			}
			if err != nil {
				log.Printf("could not notify %d: %v", m.to.ID, err)
			}
		}
	}()
	return func(userID int64, text string) {
		select {
		case queue <- message{&tb.Chat{ID: userID}, text}:
		default:
			log.Println("too many notifications, dropped:", text)
		}
	}
}

// userLabel returns HTML that identifies the user.
func userLabel(u stats.User) string {
	if u.Username != "" {
		return "@" + html.EscapeString(u.Username)
	}
	return fmt.Sprintf("%s (<code>%d</code>)", html.EscapeString(truncate(u.Name, 32)), u.ID)
}

// searchLabel returns HTML that describes a search.
func searchLabel(e stats.Event) string {
	results := strconv.Itoa(e.Results)
	switch {
	case e.Results < 0:
		results = "failed"
	case e.Results == 0:
		results = "nothing found"
	}
	return fmt.Sprintf("<code>%s</code> (%s)", html.EscapeString(truncate(e.Raw, 60)), results)
}

// sentLabel returns HTML that describes a sent emote.
func sentLabel(e stats.Event) string {
	name := "something unknown"
	if e.Emote.Name != "" {
		name = fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(e.Emote.URL), html.EscapeString(truncate(e.Emote.Name, 40)))
	}
	return fmt.Sprintf("%s via <code>%s</code>", name, html.EscapeString(truncate(e.Raw, 60)))
}

func truncate(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}
