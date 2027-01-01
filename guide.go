package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"

	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

// guideVideo is made from assets/guide/guide.html. Telegram shows it as a GIF.
//
//go:embed assets/guide/guide.mp4
var guideVideo []byte

const (
	guideWidth    = 960
	guideHeight   = 600
	guideDuration = 43

	guideResultID = "guide"
	guideVideoTag = `<video src="tg://video?id=guide"></video>`

	// Parameters of /start.
	guideStart     = "guide"
	guideHideStart = "hideguide"
	guideShowStart = "showguide"
)

// userCommands are available to everyone.
var userCommands = []tb.Command{
	{Text: "shortcuts", Description: "Short names and groups for channels"},
	{Text: "guide", Description: "How to search for emotes"},
	{Text: "hideguide", Description: "Hide the guide when nothing is typed"},
	{Text: "showguide", Description: "Show the guide when nothing is typed"},
}

// guide teaches users how to use the bot.
type guide struct {
	b     *tb.Bot
	store *stats.Store
	key   string // identifies the uploaded video
	url   string // of the page with the guide

	mu sync.Mutex // so that the video is uploaded once
}

// registerGuide adds commands that everyone can use in a private chat. publicURL is where the bot is served.
func registerGuide(b *tb.Bot, store *stats.Store, sc *shortcuts, publicURL string) *guide {
	g := &guide{
		b:     b,
		store: store,
		// File IDs only work for the bot that got them.
		key: fmt.Sprintf("%d:%x", b.Me.ID, sha256.Sum256(guideVideo)),
		url: strings.TrimRight(publicURL, "/") + guidePagePath,
	}

	handle := func(command string, run func(userID int64, args string)) {
		b.Handle("/"+command, func(m *tb.Message) {
			if m.Sender != nil && m.Private() {
				run(int64(m.Sender.ID), m.Payload)
			}
		})
	}
	hide := func(userID int64, _ string) {
		g.setHidden(userID, true, "👌 The guide is hidden. Send /guide to read it here, or /showguide to bring it back.")
	}
	show := func(userID int64, _ string) {
		g.setHidden(userID, false, fmt.Sprintf("👌 Type @%s in any chat to see the guide.", b.Me.Username))
	}
	handle("start", func(userID int64, args string) {
		switch args {
		case guideHideStart:
			hide(userID, args)
		case guideShowStart:
			show(userID, args)
		case shortcutsStart:
			sc.open(userID)
		default:
			g.send(userID, args)
		}
	})
	handle("guide", g.send)
	handle("hideguide", hide)
	handle("showguide", show)

	if _, err := b.Raw("setMyCommands", map[string]interface{}{
		"commands": userCommands,
		"scope":    map[string]interface{}{"type": "all_private_chats"},
	}); err != nil {
		log.Println("could not set commands:", err)
	}
	return g
}

func (g *guide) setHidden(userID int64, hidden bool, reply string) {
	if err := g.store.HideGuide(userID, hidden); err != nil {
		log.Println("could not save guide setting:", err)
		reply = "❌ Something went wrong, try again later."
	}
	if _, err := g.b.Send(&tb.Chat{ID: userID}, reply); err != nil {
		log.Println("could not reply:", err)
	}
}

// answer responds to an empty inline query with the guide, unless the user has hidden it.
func (g *guide) answer(q *tb.Query) {
	hidden, err := g.store.GuideHidden(int64(q.From.ID))
	if err != nil {
		log.Println("could not read guide setting:", err)
	}
	fileID, err := g.store.FileID(g.key)
	if err != nil {
		log.Println("could not read the guide's file ID:", err)
	}

	line := ""
	params := map[string]interface{}{
		"inline_query_id": q.ID,
		"results":         []interface{}{},
		"cache_time":      0,
		"is_personal":     true,
	}
	if !hidden && fileID != "" {
		params["results"] = []interface{}{map[string]interface{}{
			"type":          "mpeg4_gif",
			"id":            guideResultID,
			"mpeg4_file_id": fileID,
			"title":         "How to search for emotes",
			"caption":       fmt.Sprintf("How to send 7TV emotes with @%[1]s. Send /guide to @%[1]s for details.", g.b.Me.Username),
		}}
		line = "Open the full guide"
	}
	if err := g.withLine(line, func(button *resultsButton) error {
		if button != nil {
			params["button"] = button
		}
		_, err := g.b.Raw("answerInlineQuery", params)
		return err
	}); err != nil {
		log.Println("could not answer with the guide:", err)
	}
}

// resultsButton is a line above inline results. Telegram has no lines that don't open anything.
type resultsButton struct {
	Text   string  `json:"text"`
	WebApp *webApp `json:"web_app,omitempty"`
	Start  string  `json:"start_parameter,omitempty"` // opens the chat with the bot
}

type webApp struct {
	URL string `json:"url"`
}

// withLine calls send with a button that shows the line and opens the guide, or nil if the line is empty.
//
// It has to open a page: Telegram for Android keeps showing the first button that opens
// a chat until the user picks another bot, even if later answers have a different one or none.
func (g *guide) withLine(line string, send func(*resultsButton) error) error {
	if line == "" {
		return send(nil)
	}
	err := send(&resultsButton{Text: line, WebApp: &webApp{URL: g.url}})
	if err != nil {
		log.Println("could not show a line with a page, trying one with a chat:", err)
		err = send(&resultsButton{Text: line, Start: guideStart})
	}
	return err
}

// send sends the full guide.
func (g *guide) send(userID int64, _ string) {
	fileID, err := g.upload(userID)
	if err != nil {
		log.Println("could not upload the guide:", err)
		return
	}
	name := g.b.Me.Username

	_, err = g.b.Raw("sendRichMessage", map[string]interface{}{
		"chat_id": userID,
		"rich_message": map[string]interface{}{
			"html": guideDocument(name),
			"media": []interface{}{map[string]interface{}{
				"id": "guide",
				"media": map[string]interface{}{
					"type": "animation", "media": fileID,
					"width": guideWidth, "height": guideHeight, "duration": guideDuration,
				},
			}},
		},
	})
	if err == nil {
		return
	}

	log.Println("could not send the guide as a rich message, sending a simple one:", err)
	if _, err := g.b.Raw("sendAnimation", map[string]interface{}{
		"chat_id":    userID,
		"animation":  fileID,
		"caption":    guideCaption(name),
		"parse_mode": "HTML",
	}); err != nil {
		log.Println("could not send the guide:", err)
	}
}

// prepare uploads the video through one of the admins' chats if it's needed,
// since inline results can only have files that Telegram already stores.
func (g *guide) prepare() {
	admins, err := g.store.Admins()
	if err != nil {
		log.Println("could not read admins:", err)
	}
	for _, id := range admins {
		if _, err = g.upload(id); err == nil {
			return
		}
		log.Printf("could not upload the guide to %d: %v", id, err)
	}
}

// upload returns the file ID of the video. If there is none yet, it gets one
// by sending the video to the chat and deleting the message.
func (g *guide) upload(chatID int64) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	fileID, err := g.store.FileID(g.key)
	if err != nil || fileID != "" {
		return fileID, err
	}
	video := &tb.Animation{
		File:     tb.FromReader(bytes.NewReader(guideVideo)),
		FileName: "guide.mp4",
		Width:    guideWidth,
		Height:   guideHeight,
		Duration: guideDuration,
	}
	sent, err := g.b.Send(&tb.Chat{ID: chatID}, video, tb.Silent)
	if err != nil {
		return "", err
	}
	if err := g.b.Delete(tb.StoredMessage{MessageID: strconv.Itoa(sent.ID), ChatID: chatID}); err != nil {
		log.Println("could not delete the uploaded guide:", err)
	}
	if video.FileID == "" {
		return "", fmt.Errorf("no file ID in the response")
	}
	return video.FileID, g.store.SaveFileID(g.key, video.FileID)
}

// guideDocument returns the guide for sendRichMessage.
func guideDocument(bot string) string {
	return strings.ReplaceAll(`<h1>How to use @BOT</h1>
<p>Find 7TV emotes and send them in any chat, without leaving it.</p>
`+guideVideoTag+`
<h2>Start here</h2>
<ol>
<li>Type <code>@BOT</code> and a space in any chat.</li>
<li>Add the name of an emote, like <code>@BOT pepe</code>.</li>
<li>Tap an emote to send it. Scroll down to see more.</li>
</ol>
<h2>Search options</h2>
<table bordered striped>
<tr><th>After @BOT</th><th>What you get</th></tr>
<tr><td><code>pepe</code></td><td>Emotes with similar names</td></tr>
<tr><td><code>@xqc</code></td><td>All emotes of a channel</td></tr>
<tr><td><code>@xqc pepe</code></td><td>Emotes of a channel, by the names it gave them</td></tr>
<tr><td><code>5 pepe</code></td><td>At most 5 emotes</td></tr>
<tr><td><code>"Pepe"</code></td><td>Exactly this name, upper and lower case matter</td></tr>
<tr><td><code>'pepe'</code></td><td>Exactly this name, in any case: pepe, Pepe, PEPE</td></tr>
<tr><td><code>*pepe</code></td><td>The emote is sent with its name as a caption</td></tr>
<tr><td><code>привет</code></td><td>Names in other languages work too</td></tr>
</table>
<h2>Use them together</h2>
<p>Any of them can be combined in this order: <b>number</b>, <b>@channel</b>, <b>*</b>, <b>name</b>. For example:</p>
<pre>@BOT 67 @melharucos *"melHi"</pre>
<p>This finds up to 67 emotes called exactly <i>melHi</i> in the channel <i>melharucos</i>, and sends the one you tap with its name.</p>
<p>The line above the results shows which options are on.</p>
<h2>Your own shortcuts</h2>
<p>Send /shortcuts to give channels short names, or to put several channels in one group. Only you can see and use them.</p>
<table bordered striped>
<tr><th>Shortcut</th><th>Example</th><th>Where it searches</th></tr>
<tr><td><b>@mel</b> → melharucos</td><td><code>@BOT @mel melHi</code></td><td>In one channel</td></tr>
<tr><td><b>@team</b> → xqc, lirik, shroud</td><td><code>@BOT @team pepe</code></td><td>In all three at once</td></tr>
</table>
<p>If a shortcut has the name of a real channel, the shortcut is used. The bot warns you about it when you choose the name.</p>
<h2>This guide</h2>
<p>It also appears when you type <code>@BOT</code> without a search.</p>
<ul>
<li>/hideguide hides it there.</li>
<li>/showguide brings it back.</li>
<li>/guide sends it to your chat with the bot.</li>
</ul>`, "BOT", bot)
}

// guideCaption returns a shorter guide, as captions are limited to 1024 characters.
func guideCaption(bot string) string {
	return strings.ReplaceAll(`<b>How to use @BOT</b>

Type <code>@BOT</code> and the name of an emote in any chat, then tap an emote to send it.

<b>Search options</b>
<code>pepe</code> - similar names
<code>@xqc</code> - all emotes of a channel
<code>@xqc pepe</code> - search in a channel
<code>5 pepe</code> - at most 5 emotes
<code>"Pepe"</code> - exact name, case matters
<code>'pepe'</code> - exact name, in any case
<code>*pepe</code> - send with the name as a caption
<code>привет</code> - other languages work too

<b>Use them together</b>
In this order: number, @channel, *, name.
<code>@BOT 67 @melharucos *"melHi"</code>

<b>Your own shortcuts</b>
/shortcuts - short names and groups for channels, like <code>@mel</code> or <code>@team</code>

<b>This guide</b>
It also appears when you type <code>@BOT</code> without a search.
/hideguide - hide it there
/showguide - bring it back`, "BOT", bot)
}
