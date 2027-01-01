package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sadzeih/bttv-telegram/pkg/emote"
	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

const (
	testAdmin  = 100
	testSecret = "correct horse battery"
)

var htmlTag = regexp.MustCompile(`<[^>]*>`)

type apiCall struct {
	method string
	params map[string]interface{}
}

// fakeTelegram records calls to the Bot API.
type fakeTelegram struct {
	fail  string // method that fails
	mu    sync.Mutex
	calls []apiCall
	total int
}

func (f *fakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := apiCall{method: path.Base(r.URL.Path)}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		r.ParseMultipartForm(10 << 20)
		c.params = make(map[string]interface{})
		for k, v := range r.MultipartForm.Value {
			c.params[k] = v[0]
		}
		for k, v := range r.MultipartForm.File {
			c.params[k] = v[0].Size
		}
	} else {
		json.NewDecoder(r.Body).Decode(&c.params)
	}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.total++
	id := f.total
	failed := c.method == f.fail
	f.mu.Unlock()
	if failed {
		fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: test"}`)
		return
	}
	fmt.Fprintf(w, `{"ok":true,"result":{"id":1,"username":"testbot","message_id":%d,"chat":{"id":1},"animation":{"file_id":"file%d"}}}`, id, id)
}

// take returns and forgets calls of a method.
func (f *fakeTelegram) take(method string) []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	var taken []map[string]interface{}
	var rest []apiCall
	for _, c := range f.calls {
		if c.method == method {
			taken = append(taken, c.params)
		} else {
			rest = append(rest, c)
		}
	}
	f.calls = rest
	return taken
}

func newTestBot(t *testing.T) (*tb.Bot, *fakeTelegram, *stats.Store) {
	t.Helper()
	api := &fakeTelegram{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	b, err := tb.NewBot(tb.Settings{URL: srv.URL, Token: "t", Synchronous: true})
	if err != nil {
		t.Fatal(err)
	}
	store, err := stats.Open(filepath.Join(t.TempDir(), "stats.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return b, api, store
}

// newTestAdmin is like newTestBot, but with testAdmin logged in.
func newTestAdmin(t *testing.T) (*tb.Bot, *fakeTelegram, *stats.Store) {
	t.Helper()
	b, api, store := newTestBot(t)
	if err := registerAdmin(b, store, testSecret, func(int64, string) {}, func() {}, func(*tb.Message) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddAdmin(testAdmin, testSecret); err != nil {
		t.Fatal(err)
	}
	return b, api, store
}

func TestLogin(t *testing.T) {
	b, api, store := newTestBot(t)
	var got []string
	logins := 0
	notify := func(id int64, text string) { got = append(got, fmt.Sprint(id, " ", text)) }
	if err := registerAdmin(b, store, testSecret, notify, func() { logins++ }, func(*tb.Message) {}); err != nil {
		t.Fatal(err)
	}
	send := func(id int, chat tb.ChatType, text string) {
		b.ProcessUpdate(tb.Update{Message: &tb.Message{ID: 5, Sender: &tb.User{ID: id, Username: fmt.Sprint("u", id)},
			Chat: &tb.Chat{ID: 77, Type: chat}, Text: text}})
	}
	expect := func(want ...int64) {
		t.Helper()
		if ids, err := store.Admins(); err != nil || !reflect.DeepEqual(ids, want) {
			t.Errorf("admins are %v, %v, want %v", ids, err, want)
		}
	}

	for _, text := range []string{"hi", testSecret + "x", testSecret[1:], strings.ToUpper(testSecret), "/start " + testSecret} {
		send(1, tb.ChatPrivate, text)
	}
	send(1, tb.ChatGroup, testSecret)
	expect()
	if len(api.take("sendMessage")) != 0 || len(got) != 0 {
		t.Error("answered to a stranger")
	}

	send(1, tb.ChatPrivate, " "+testSecret+"\n")
	expect(1)
	if d := api.take("deleteMessage"); len(d) != 1 || d[0]["chat_id"] != "1" || d[0]["message_id"] != "5" {
		t.Errorf("bad deletion of the secret: %v", d)
	}
	send(2, tb.ChatPrivate, testSecret)
	send(2, tb.ChatPrivate, testSecret)
	expect(1, 2)
	you := " 🔑 You are an admin. Send /help to see the commands."
	if want := []string{"1" + you, "2" + you, "1 🔑 New admin: @u2", "2" + you}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	if logins != 3 {
		t.Errorf("%d logins", logins)
	}

	// Each admin gets replies in their own chat and has their own settings.
	send(2, tb.ChatPrivate, "/notify_sent")
	if m := api.take("sendMessage"); len(m) != 1 || m[0]["chat_id"] != "2" {
		t.Errorf("bad reply to the second admin: %v", m)
	}
	if ids, _ := store.AdminsWith(settingSent); !reflect.DeepEqual(ids, []int64{2}) {
		t.Errorf("setting is on for %v", ids)
	}

	send(1, tb.ChatPrivate, "/logout")
	expect(2)
	api.take("sendMessage")
	send(1, tb.ChatPrivate, "/stats")
	if len(api.take("sendMessage")) != 0 {
		t.Error("answered after logging out")
	}

	// Admins survive a restart, but not a new secret.
	registerAdmin(b, store, testSecret, notify, func() { logins++ }, func(*tb.Message) {})
	expect(2)
	registerAdmin(b, store, testSecret+"2", notify, func() {}, func(*tb.Message) {})
	expect()
	if ids, _ := store.AdminsWith(settingSent); len(ids) != 0 {
		t.Errorf("removed admins %v are still notified", ids)
	}
}

func TestAdminCommands(t *testing.T) {
	b, api, store := newTestAdmin(t)

	command := func(sender int, chat tb.Chat, text string) []map[string]interface{} {
		b.ProcessUpdate(tb.Update{Message: &tb.Message{Sender: &tb.User{ID: sender}, Chat: &chat, Text: text}})
		return api.take("sendMessage")
	}
	private := tb.Chat{ID: testAdmin, Type: tb.ChatPrivate}

	var commands []string
	for _, c := range adminCommands {
		if c.Text != "logout" {
			commands = append(commands, "/"+c.Text)
		}
	}
	for _, c := range commands {
		if got := command(5, tb.Chat{ID: 5, Type: tb.ChatPrivate}, c); len(got) != 0 {
			t.Errorf("%s answered a stranger", c)
		}
		if got := command(testAdmin, tb.Chat{ID: -7, Type: tb.ChatGroup}, c); len(got) != 0 {
			t.Errorf("%s answered in a group", c)
		}
		if got := command(testAdmin, private, c); len(got) != 1 {
			t.Errorf("%s gave %d replies", c, len(got))
		}
		// An update forged with the admin as sender must not leak stats to another chat.
		for _, m := range command(testAdmin, tb.Chat{ID: 5, Type: tb.ChatPrivate}, c) {
			if m["chat_id"] != fmt.Sprint(testAdmin) {
				t.Errorf("%s replied to chat %v", c, m["chat_id"])
			}
		}
	}

	// Each toggle was sent twice above, so everything is off again.
	for _, s := range settings {
		if on, _ := store.Enabled(testAdmin, s.key); on {
			t.Errorf("%s should be off", s.key)
		}
	}
	if got := command(testAdmin, private, "/notify_sent")[0]["reply_markup"].(string); strings.Count(got, "✅") != 1 {
		t.Errorf("bad settings after a toggle: %s", got)
	}
	if got := command(testAdmin, private, "/stats <b>")[0]["text"].(string); !strings.Contains(got, "&lt;b&gt;") {
		t.Errorf("unescaped error: %s", got)
	}

	// Long names and queries still fit in a message, which is limited after parsing HTML.
	long := strings.Repeat("Ы", 200)
	for i := 1; i <= 25; i++ {
		u := stats.User{ID: 7000000000 + int64(i), Name: long}
		store.Touch(u, time.Now())
		for _, kind := range []string{stats.KindSearch, stats.KindSent} {
			store.Add(stats.Event{At: time.Now(), Kind: kind, User: u, Raw: long, Text: fmt.Sprint(i, long),
				Channel: fmt.Sprint(i, long), Emote: stats.Emote{Name: fmt.Sprint(i, long)}})
		}
	}
	for _, c := range []string{"/stats", "/searches", "/sent", "/users"} {
		got := command(testAdmin, private, c)[0]["text"].(string)
		if n := len([]rune(htmlTag.ReplaceAllString(got, ""))); n > 4096 {
			t.Errorf("%s reply has %d characters", c, n)
		}
	}
	if got := command(testAdmin, private, "/sent page:2")[0]["text"].(string); !strings.Contains(got, "Page 2 of 2, 25 total") {
		t.Errorf("bad page 2: %s", got)
	}
}

func TestAdminButtons(t *testing.T) {
	b, api, store := newTestAdmin(t)

	now := time.Now()
	ann := stats.User{ID: 7000000001, Username: "Ann", Name: "A"}
	bob := stats.User{ID: 7000000002, Name: "Bob <b>"}
	for i, u := range []stats.User{ann, bob} {
		store.Touch(u, now)
		for j := 0; j < 25; j++ {
			raw := fmt.Sprintf("q%d-%d", i, j)
			e := stats.Event{At: now, Kind: stats.KindSearch, User: u, Raw: raw, Text: raw, Mode: stats.ModeFuzzy, Results: 1}
			if i == 1 {
				e.At, e.Channel, e.Mode = now.AddDate(0, 0, -20), "xqc", stats.ModeExact
			}
			store.Add(e)
		}
	}
	store.Add(stats.Event{At: now, Kind: stats.KindSearch, User: ann, Raw: "@long", Channel: strings.Repeat("ы", 100)})

	var msg int
	var text string
	var buttons []tb.InlineButton
	show := func(c map[string]interface{}) {
		t.Helper()
		if c["chat_id"] != fmt.Sprint(testAdmin) {
			t.Errorf("sent to chat %v", c["chat_id"])
		}
		text, _ = c["text"].(string)
		var markup tb.ReplyMarkup
		json.Unmarshal([]byte(c["reply_markup"].(string)), &markup)
		buttons = nil
		for _, row := range markup.InlineKeyboard {
			for _, button := range row {
				if len(button.Data) == 0 || len(button.Data) > 64 || button.Text == "" {
					t.Errorf("bad button %+v", button)
				}
				buttons = append(buttons, button)
			}
		}
	}
	open := func(command string) {
		t.Helper()
		b.ProcessUpdate(tb.Update{Message: &tb.Message{Sender: &tb.User{ID: testAdmin},
			Chat: &tb.Chat{ID: testAdmin, Type: tb.ChatPrivate}, Text: command}})
		msg = api.total
		show(api.take("sendMessage")[0])
	}
	callback := func(sender int, data string) []map[string]interface{} {
		b.ProcessUpdate(tb.Update{Callback: &tb.Callback{ID: "c", Sender: &tb.User{ID: sender},
			Message: &tb.Message{ID: msg, Chat: &tb.Chat{ID: 5}}, Data: data}})
		return api.take("editMessageText")
	}
	press := func(label string) {
		t.Helper()
		for _, button := range buttons {
			if strings.TrimPrefix(button.Text, "✅ ") == label {
				edits := callback(testAdmin, button.Data)
				answers := api.take("answerCallbackQuery")
				if len(edits) != 1 || edits[0]["message_id"] != fmt.Sprint(msg) || len(answers) != 1 || answers[0]["text"] != nil {
					t.Fatalf("pressing %q: edits %v, answers %v", label, edits, answers)
				}
				show(edits[0])
				return
			}
		}
		t.Fatalf("no button %q in %+v", label, buttons)
	}
	expect := func(wantText string, marked ...string) {
		t.Helper()
		if !strings.Contains(text, wantText) {
			t.Errorf("no %q in %s", wantText, text)
		}
		var got []string
		for _, button := range buttons {
			if strings.HasPrefix(button.Text, "✅ ") {
				got = append(got, strings.TrimPrefix(button.Text, "✅ "))
			}
		}
		if !reflect.DeepEqual(got, marked) {
			t.Errorf("marked buttons %q, want %q", got, marked)
		}
	}

	open("/stats")
	expect("Searches: 51 ", "📊 Stats", "All", "Any mode")
	press("7d")
	expect("Searches: 26 ", "📊 Stats", "7d", "Any mode")
	press("30d")
	press("Exact")
	expect("Searches: 25 ", "📊 Stats", "30d", "Exact")
	press("👤 all")
	expect("Searches: 25 ", "All users") // only bob matches
	press("Bob <b>")
	expect("Searches: 25 ", "📊 Stats", "30d", "Exact")
	press("👤 7000000002")
	press("⬅️ Back")
	press("📺 all")
	press("xqc")
	expect("30d exact 7000000002 channel:xqc", "📊 Stats", "30d", "Exact")
	press("Caption")
	expect("Searches: 0 ", "📊 Stats", "30d", "Exact", "Caption")
	press("Caption")
	expect("Searches: 25 ", "📊 Stats", "30d", "Exact")

	press("🔍 Searches")
	expect("Page 1 of 2, 25 total", "🔍 Searches", "30d", "Exact")
	press("▶️")
	expect("Page 2 of 2, 25 total", "🔍 Searches", "30d", "Exact")
	press("✖️ Clear filters")
	expect("Page 1 of 3, 51 total", "🔍 Searches", "All", "Any mode")
	press("▶️")
	press("▶️")
	press("◀️")
	press("👤 all")
	press("@Ann")
	expect("Page 1 of 2, 26 total", "🔍 Searches", "All", "Any mode")
	press("🔄 Refresh")
	press("📤 Sent")
	expect("Nothing here yet.", "📤 Sent", "All", "Any mode")

	first := msg

	// Several users and channels can be excluded without leaving the list.
	open("/stats 30d")
	expect("Searches: 51 ", "📊 Stats", "30d", "Any mode")
	press("🚫 Exclude users")
	expect("Searches: 51 ", "Exclude none")
	press("Bob <b>")
	expect("Searches: 26 ")
	press("@Ann")
	expect("Searches: 0 ")
	press("🚫 Bob <b>") // tapping it again brings the user back
	expect("30d -@ann\n\nSearches: 25 ")
	press("⬅️ Back")
	press("🚫 Excluded users: 1")
	press("Exclude none")
	expect("Searches: 51 ", "📊 Stats", "30d", "Any mode")
	press("🚫 Exclude channels")
	press("xqc")
	expect("30d -channel:xqc\n\nSearches: 26 ")
	press("⬅️ Back")
	press("👤 all")
	press("@Ann") // excluding lists others even when a user is chosen
	press("🚫 Exclude users")
	press("⬅️ Back")
	press("✖️ Clear filters")
	expect("Searches: 51 ", "📊 Stats", "All", "Any mode")

	// Typed exclusions that are not at the top can be removed too.
	open("/searches -@nobody -channel:nothing page:2")
	press("🚫 Excluded users: 1")
	press("🚫 @nobody")
	press("⬅️ Back")
	press("🚫 Excluded channels: 1")
	press("🚫 nothing")
	press("⬅️ Back")
	expect("<b>🔍 Searches</b>\n\n", "🔍 Searches", "All", "Any mode")
	open("/stats")
	msg = first

	// Typed filters can be combined with buttons, and messages don't affect each other.
	open("/searches 2026-01-01.. text:Q0")
	expect("text:q0", "🔍 Searches", "Any mode")
	press("Today")
	expect("text:q0 today", "🔍 Searches", "Today", "Any mode")
	msg = first
	callback(testAdmin, "\frefresh")
	if view, args, _ := store.Panel(testAdmin, first); view != viewSent || args != "@ann" {
		t.Errorf("first panel shows %s %s", view, args)
	}
	api.take("answerCallbackQuery")

	// Strangers and bad data change nothing.
	if edits := callback(5, "\fclear"); len(edits) != 0 {
		t.Error("a stranger pressed a button")
	}
	for _, data := range []string{"\fview|x", "\fset|period x", "\fpick|x", "\fexclude|today", "\fexclude|x", "\ftoggle|x"} {
		if edits, answers := callback(testAdmin, data), api.take("answerCallbackQuery"); len(edits) != 0 || len(answers) != 1 || answers[0]["text"] == nil {
			t.Errorf("%q gave edits %v and answers %v", data, edits, answers)
		}
	}
	msg = 9999
	if edits := callback(testAdmin, "\frefresh"); len(edits) != 0 {
		t.Error("edited an unknown message")
	}
	api.take("answerCallbackQuery")

	open("/settings")
	expect("Notify me")
	press("❌ Sends an emote")
	expect("Notify me", "Sends an emote")
	if on, _ := store.Enabled(testAdmin, settingSent); !on {
		t.Error("setting is still off")
	}
	press("Sends an emote")
	expect("Notify me")
}

func TestTracker(t *testing.T) {
	_, _, store := newTestBot(t)
	var mu sync.Mutex
	var got []string
	store.AddAdmin(testAdmin, testSecret)
	tr := newTracker(store, func(id int64, s string) {
		if id != testAdmin {
			t.Errorf("notified %d", id)
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s)
	})
	tr.delay = time.Hour // only finish searches explicitly
	expect := func(want ...string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got notifications %q, want %q", got, want)
		}
		got = nil
	}
	ann := tb.User{ID: 1, Username: "ann"}
	at := time.Now()
	typeAll := func(u tb.User, queries ...string) {
		for _, q := range queries {
			at = at.Add(time.Millisecond)
			tr.seen(u)
			tr.searched(u, at, q, parseQuery(q), 5)
		}
	}
	send := func(u tb.User, resultID, query string) {
		tr.sent(&tb.ChosenInlineResult{From: u, ResultID: resultID, Query: query})
	}

	// Everything is off at first.
	typeAll(tb.User{ID: 9}, "a")
	send(tb.User{ID: 9}, "1", "a")
	expect()

	for _, s := range settings {
		store.Toggle(testAdmin, s.key)
		store.Toggle(555, s.key) // not an admin
	}

	ids := tr.resultIDs(50, []emote.Emote{{Name: "a<b", URL: "http://x/1"}, {Name: "pepe", URL: "http://x/2"}})
	if !strings.HasPrefix(ids[1], "52:") {
		t.Errorf("bad result IDs %v", ids)
	}

	// Typing is one search, and sending finishes it.
	typeAll(ann, "p", "pe", "pepe")
	expect("🆕 New user: @ann")
	send(ann, ids[0], "pepe")
	expect("🔍 @ann searched <code>pepe</code> (5)",
		`📤 @ann sent <a href="http://x/1">a&lt;b</a> via <code>pepe</code>`)

	// Erasing to type something else does not lose or add searches.
	typeAll(ann, "pepe", "pep", "p", "k", "kek")
	expect("🔍 @ann searched <code>pepe</code> (5)")
	send(ann, "1", "kek") // sent from results made without a tracker
	expect("🔍 @ann searched <code>kek</code> (5)", "📤 @ann sent something unknown via <code>kek</code>")

	// Settling on a shorter search records both.
	typeAll(ann, "pepes", "pepe")
	send(ann, ids[1], "pepe")
	expect("🔍 @ann searched <code>pepes</code> (5)", "🔍 @ann searched <code>pepe</code> (5)",
		`📤 @ann sent <a href="http://x/2">pepe</a> via <code>pepe</code>`)

	// Case matters.
	typeAll(ann, "o", "O")
	expect("🔍 @ann searched <code>o</code> (5)")

	// A late answer to an earlier keystroke is ignored.
	tr.searched(ann, at.Add(-time.Second), "x", parseQuery("x"), 5)
	expect()

	// The admin is recorded but not notified about.
	typeAll(tb.User{ID: testAdmin}, "a")
	send(tb.User{ID: testAdmin}, "1", "a")
	expect()
	if _, total, _ := store.List(stats.KindSent, stats.Filter{UserID: testAdmin}, 1, 0); total != 1 {
		t.Errorf("admin has %d sent emotes", total)
	}

	// Searches finish by themselves after a delay.
	tr.delay = 50 * time.Millisecond
	typeAll(tb.User{ID: 9}, "b", "bc")
	time.Sleep(500 * time.Millisecond)
	expect("🔍  (<code>9</code>) searched <code>bc</code> (5)")

	var disabled *tracker
	disabled.seen(ann)
	disabled.searched(ann, at, "a", parseQuery("a"), 1)
	disabled.sent(&tb.ChosenInlineResult{})
	if ids := disabled.resultIDs(0, make([]emote.Emote, 2)); !reflect.DeepEqual(ids, []string{"1", "2"}) {
		t.Errorf("bad IDs without a tracker: %v", ids)
	}
}

func TestAnswerIsNotCached(t *testing.T) {
	b, api, _ := newTestBot(t)
	if err := answer(b, &tb.Query{ID: "q"}, &tb.QueryResponse{NextOffset: "50"}, nil); err != nil {
		t.Fatal(err)
	}
	got := api.take("answerInlineQuery")[0]
	if got["cache_time"] != 0.0 || got["inline_query_id"] != "q" || got["next_offset"] != "50" {
		t.Errorf("bad answer %v", got)
	}
}
