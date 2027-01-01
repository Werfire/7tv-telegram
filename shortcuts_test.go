package main

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Sadzeih/bttv-telegram/pkg/seventv"
	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

var buttonJSON = regexp.MustCompile(`"text":"([^"]*)","callback_data":"([^"]*)"`)

// shortcutChat is a user's chat with the bot.
type shortcutChat struct {
	t      *testing.T
	b      *tb.Bot
	api    *fakeTelegram
	id     int
	text   string            // of the message with buttons
	button map[string]string // label to data
}

func (c *shortcutChat) read(method string) {
	c.t.Helper()
	m := c.api.take(method)
	if len(m) != 1 || m[0]["chat_id"] != fmt.Sprint(c.id) {
		c.t.Fatalf("bad %s %v", method, m)
	}
	c.text = htmlTag.ReplaceAllString(m[0]["text"].(string), "")
	c.button = make(map[string]string)
	// telebot sends the markup as a string of JSON.
	for _, match := range buttonJSON.FindAllStringSubmatch(fmt.Sprint(m[0]["reply_markup"]), -1) {
		c.button[match[1]] = strings.ReplaceAll(match[2], `\f`, "\f")
		if len(c.button[match[1]]) > 64 {
			c.t.Errorf("data of %q is too long", match[1])
		}
	}
}

func (c *shortcutChat) command(text string) {
	c.t.Helper()
	c.b.ProcessUpdate(tb.Update{Message: c.message(text)})
	c.read("sendMessage")
}

func (c *shortcutChat) message(text string) *tb.Message {
	return &tb.Message{ID: 7, Sender: &tb.User{ID: c.id}, Chat: &tb.Chat{ID: 999, Type: tb.ChatPrivate}, Text: text}
}

// say sends an answer, which must be deleted.
func (c *shortcutChat) say(text string) {
	c.t.Helper()
	c.b.ProcessUpdate(tb.Update{Message: c.message(text)})
	if del := c.api.take("deleteMessage"); len(del) != 1 || del[0]["message_id"] != "7" {
		c.t.Errorf("answer %q is not deleted: %v", text, del)
	}
	c.read("editMessageText")
}

func (c *shortcutChat) press(label string) {
	c.t.Helper()
	data, ok := c.button[label]
	if !ok {
		c.t.Fatalf("no button %q in %q", label, c.button)
	}
	c.pressData(data)
}

func (c *shortcutChat) pressData(data string) {
	c.t.Helper()
	c.b.ProcessUpdate(tb.Update{Callback: &tb.Callback{ID: "c", Sender: &tb.User{ID: c.id}, Message: &tb.Message{ID: 50, Chat: &tb.Chat{ID: 999}}, Data: data}})
	if r := c.api.take("answerCallbackQuery"); len(r) != 1 || fmt.Sprint(r[0]["text"]) != "" && r[0]["text"] != nil {
		c.t.Errorf("bad response %v", r)
	}
	c.read("editMessageText")
}

func (c *shortcutChat) expect(texts ...string) {
	c.t.Helper()
	for _, text := range texts {
		if !strings.Contains(c.text, text) {
			c.t.Errorf("no %q in %q", text, c.text)
		}
	}
}

func TestShortcuts(t *testing.T) {
	b, api, store := newTestBot(t)
	down := false
	registerShortcuts(b, store, func(name string) (bool, error) {
		if down {
			return false, errors.New("test")
		}
		return strings.Contains(" melharucos xqc forsen lirik real ", " "+name+" "), nil
	})
	c := &shortcutChat{t: t, b: b, api: api, id: 1}
	expect := func(user int64, want string) {
		t.Helper()
		all, err := store.Shortcuts(user)
		var got []string
		for _, sc := range all {
			s := sc.Name + "=" + strings.Join(sc.Channels, ",")
			if sc.Shadows {
				s += "!"
			}
			got = append(got, s)
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("shortcuts are %q, %v, want %q", got, err, want)
		}
	}
	const add = "➕ New shortcut or group"

	// Ordinary messages are ignored.
	b.ProcessUpdate(tb.Update{Message: c.message("hi")})
	if api.take("sendMessage") != nil || api.take("deleteMessage") != nil {
		t.Error("answered without a question")
	}

	// A shortcut with an offered name.
	c.command("/shortcuts")
	c.expect("Your shortcuts")
	c.press(add)
	c.expect("Which channel?")
	c.say("nobody")
	c.expect("Not found on 7TV: nobody", "Which channel?")
	down = true
	c.say("melharucos")
	c.expect("isn't responding")
	down = false
	c.say("@MelHarucos")
	c.expect("What to call it?", "melharucos")
	c.press("@mel")
	c.expect("Saved", "@mel", "• melharucos", "@testbot @mel pepe")
	expect(1, "mel=melharucos")

	// A group, with a link and another shortcut in it.
	c.press("⬅️ Back")
	c.press(add)
	c.say("xqc, https://twitch.tv/forsen/ @mel xqc")
	c.expect("xqc, forsen, melharucos")
	for text, problem := range map[string]string{"two words": "up to 20", "a<b": "up to 20", "mel": "already have @mel"} {
		c.say(text)
		c.expect(problem)
	}
	c.say("@Команда")
	c.expect("Saved", "• forsen")
	expect(1, "mel=melharucos команда=xqc,forsen,melharucos")

	// Real channel names need a confirmation.
	c.press("✏️ Rename")
	c.say("real")
	c.expect("@real is a real channel")
	expect(1, "mel=melharucos команда=xqc,forsen,melharucos")
	c.say("lirik")
	c.press("⚠️ Use it anyway")
	c.expect("Saved", "can't search it")
	expect(1, "lirik=xqc,forsen,melharucos! mel=melharucos")
	c.press("✏️ Rename")
	c.press("⬅️ Cancel")
	c.press("✏️ Rename")
	c.say("team")
	expect(1, "mel=melharucos team=xqc,forsen,melharucos")

	// Changing channels.
	c.press("✖️ forsen")
	c.press("➕ Add channels")
	c.say("xqc")
	c.expect("no new channels")
	c.say("lirik")
	c.expect("Added", "• lirik")
	expect(1, "mel=melharucos team=xqc,melharucos,lirik")

	// Nobody else can see or change them.
	other := &shortcutChat{t: t, b: b, api: api, id: 2}
	other.pressData(c.button["🗑 Delete"])
	other.expect("Give a channel a short name")
	expect(1, "mel=melharucos team=xqc,melharucos,lirik")

	c.press("🗑 Delete")
	c.press("Keep it")
	c.press("🗑 Delete")
	confirmed := c.button["🗑 Delete"]
	c.press("🗑 Delete")
	expect(1, "mel=melharucos")
	c.pressData(confirmed) // pressed twice
	c.pressData("\fshortcut|anyway")
	c.expect("Your shortcuts")

	// The name of the channel itself is useless.
	c.press(add)
	c.say("xqc")
	c.say("xqc")
	c.expect("already has this name")
	c.press("⬅️ Cancel")

	// Limits.
	c.press(add)
	c.say("a b c d e f g h i j k")
	c.expect("up to 10")
	for i := 1; i < maxShortcuts; i++ {
		store.SaveShortcut(1, stats.Shortcut{Name: fmt.Sprint("s", i), Channels: []string{"xqc"}})
	}
	c.command("/shortcuts")
	if _, ok := c.button[add]; ok {
		t.Error("can add too many")
	}
}

func TestSearchWithShortcuts(t *testing.T) {
	b, api, store := newTestBot(t)
	store.AddAdmin(testAdmin, testSecret)
	tr := newTracker(store, func(int64, string) {})
	registerInline(b, store, tr, &guide{url: "https://x/guide"})
	defer func(f func(string) ([]seventv.Emote, error)) { channelEmotes = f }(channelEmotes)
	channelEmotes = func(name string) ([]seventv.Emote, error) {
		if name == "gone" {
			return nil, errors.New("test")
		}
		var emotes []seventv.Emote
		for i := 0; i < 40; i++ {
			emotes = append(emotes, seventv.Emote{Name: fmt.Sprint(name, i), Mime: "gif", URL: "http://x/" + name + fmt.Sprint(i)})
		}
		return append(emotes, seventv.Emote{Name: "shared", Mime: "gif", URL: "http://x/shared"}), nil
	}
	store.SaveShortcut(1, stats.Shortcut{Name: "mel", Channels: []string{"melharucos"}})
	store.SaveShortcut(1, stats.Shortcut{Name: "team", Channels: []string{"xqc", "forsen"}})
	store.SaveShortcut(1, stats.Shortcut{Name: "part", Channels: []string{"xqc", "gone"}})

	query := func(user int, text, offset string) (names []string, next, button string) {
		t.Helper()
		b.ProcessUpdate(tb.Update{Query: &tb.Query{ID: "q", From: tb.User{ID: user}, Text: text, Offset: offset}})
		a := api.take("answerInlineQuery")
		if len(a) != 1 || a[0]["is_personal"] != true {
			t.Fatalf("bad answers %v", a)
		}
		results, _ := a[0]["results"].([]interface{})
		for _, r := range results {
			names = append(names, strings.TrimPrefix(fmt.Sprint(r.(map[string]interface{})["gif_url"]), "http://x/"))
		}
		if b, ok := a[0]["button"].(map[string]interface{}); ok {
			if b["start_parameter"] != nil || fmt.Sprint(b["web_app"]) != "map[url:https://x/guide]" {
				t.Errorf("%q would stay on Android: %v", text, b)
			}
			button = fmt.Sprint(b["text"])
		}
		return names, a[0]["next_offset"].(string), button
	}

	names, _, button := query(1, `3 @Team *`, "")
	if !reflect.DeepEqual(names, []string{"xqc0", "forsen0", "xqc1"}) || button != "max 3 · @Team (2 channels) · caption" {
		t.Errorf("got %v, %q", names, button)
	}
	first, next, _ := query(1, "@team", "")
	second, end, button := query(1, "@team", next)
	if len(first) != 50 || next != "50" || len(second) != 31 || end != "" || button == "" {
		t.Errorf("got %d, %q, %d, %q, %q", len(first), next, len(second), end, button)
	}
	seen := make(map[string]bool)
	for _, n := range append(first, second...) {
		if seen[n] {
			t.Errorf("%s is repeated", n)
		}
		seen[n] = true
	}
	for text, want := range map[string]string{
		"@mel 'SHARED'":   "@mel → melharucos · exact, any case",
		`@xqc "shared"`:   "@xqc · exact name",
		"@part shared":    "@part (1 of 2 channels)",
		"5 @gone nothing": "max 5 · @gone",
	} {
		names, _, button := query(1, text, "")
		if button != want || len(names) != 1 {
			t.Errorf("%s got %v, %q, want %q", text, names, button, want)
		}
	}
	// Other users don't have them.
	if names, _, button := query(2, "@mel", ""); names[0] != "mel0" || button != "@mel" {
		t.Errorf("another user got %v, %q", names[0], button)
	}

	// Unfinished queries are answered too, or Telegram would keep showing the previous filters.
	for text, want := range map[string]string{
		"5 ":   "max 5 · type a name",
		"*":    "caption · type a name",
		`""`:   "exact name · type a name",
		"@":    "@mel @part @team",
		"5 @":  "max 5 · @mel @part @team",
		"5 @ ": "max 5 · @mel @part @team",
	} {
		if names, next, button := query(1, text, ""); len(names) != 0 || next != "" || button != want {
			t.Errorf("%q got %v, %q, want %q", text, names, button, want)
		}
	}
	if _, _, button := query(2, "@", ""); button != "type a channel" {
		t.Errorf("got %q without shortcuts", button)
	}

	// Results still work if Telegram doesn't like the page.
	api.fail = "answerInlineQuery"
	b.ProcessUpdate(tb.Update{Query: &tb.Query{ID: "q", From: tb.User{ID: 1}, Text: "@mel"}})
	if a := api.take("answerInlineQuery"); len(a) != 2 || fmt.Sprint(a[1]["button"]) != "map[start_parameter:guide text:@mel → melharucos]" {
		t.Errorf("bad retry %v", a)
	}

	// Stats have real channels.
	tr.sent(&tb.ChosenInlineResult{From: tb.User{ID: 1}, ResultID: "1", Query: "@mel a"})
	tr.sent(&tb.ChosenInlineResult{From: tb.User{ID: 1}, ResultID: "1", Query: "@team a"})
	events, _, _ := store.List(stats.KindSent, stats.Filter{}, 2, 0)
	if len(events) != 2 || events[0].Channel+" "+events[1].Channel != "xqc+forsen melharucos" {
		t.Errorf("recorded %v", events)
	}
}

func TestLabel(t *testing.T) {
	if got := parseQuery("pepe").label(0); got != "" {
		t.Errorf("no filters are shown as %q", got)
	}
	long := strings.Repeat("ы", 100)
	if got := []rune(parseQuery("1000000 @" + long + " *'a'").label(1)); len(got) > 64 {
		t.Errorf("%q is too long", string(got))
	}
}
