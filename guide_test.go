package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

func TestGuide(t *testing.T) {
	b, api, store := newTestBot(t)
	g := registerGuide(b, store, registerShortcuts(b, store, nil))
	registerInline(b, store, newTracker(store, func(int64, string) {}), g)

	command := func(id int, text string) {
		b.ProcessUpdate(tb.Update{Message: &tb.Message{Sender: &tb.User{ID: id}, Chat: &tb.Chat{ID: int64(id), Type: tb.ChatPrivate}, Text: text}})
	}
	query := func(id int, text string) (results []interface{}, button interface{}) {
		t.Helper()
		b.ProcessUpdate(tb.Update{Query: &tb.Query{ID: "q", From: tb.User{ID: id}, Text: text}})
		a := api.take("answerInlineQuery")
		if len(a) != 1 || a[0]["cache_time"] != 0.0 || a[0]["is_personal"] != true {
			t.Fatalf("bad answers %v", a)
		}
		results, ok := a[0]["results"].([]interface{})
		if !ok {
			t.Fatalf("results are %v, not a list", a[0]["results"])
		}
		return results, a[0]["button"]
	}

	// Without an uploaded video there is nothing to show, and no admin to upload it with.
	g.prepare()
	if r, button := query(1, ""); len(r) != 0 || button != nil {
		t.Errorf("got %v, %v without a video", r, button)
	}

	// It's uploaded once, and the message is deleted.
	store.AddAdmin(testAdmin, testSecret)
	g.prepare()
	g.prepare()
	up, del := api.take("sendAnimation"), api.take("deleteMessage")
	if len(up) != 1 || up[0]["chat_id"] != fmt.Sprint(testAdmin) || up[0]["animation"] != int64(len(guideVideo)) ||
		up[0]["disable_notification"] != "true" || len(del) != 1 || del[0]["chat_id"] != fmt.Sprint(testAdmin) {
		t.Errorf("bad upload %v, %v", up, del)
	}
	fileID, _ := store.FileID(g.key)
	if fileID == "" {
		t.Fatal("no file ID")
	}

	for _, text := range []string{"", "  "} {
		r, button := query(1, text)
		if len(r) != 1 || button == nil {
			t.Fatalf("query %q got %v, %v", text, r, button)
		}
		if res := r[0].(map[string]interface{}); res["mpeg4_file_id"] != fileID || res["type"] != "mpeg4_gif" {
			t.Errorf("bad result %v", res)
		}
	}

	// Each user can hide it, also with the button above the results, and bring it back.
	for _, hide := range []string{"/hideguide", "/start " + guideHideStart} {
		command(1, hide)
		if r, button := query(1, ""); len(r) != 0 || button != nil {
			t.Errorf("still shown after %s", hide)
		}
		if r, _ := query(2, ""); len(r) != 1 {
			t.Errorf("%s has hidden it for another user", hide)
		}
		command(1, "/showguide")
		if r, _ := query(1, ""); len(r) != 1 {
			t.Error("not shown after /showguide")
		}
	}
	if m := api.take("sendMessage"); len(m) != 4 {
		t.Errorf("%d replies", len(m))
	}

	// The full guide.
	for _, text := range []string{"/guide", "/start"} {
		command(1, text)
		m := api.take("sendRichMessage")
		if len(m) != 1 || m[0]["chat_id"] != 1.0 || !strings.Contains(fmt.Sprint(m[0]["rich_message"]), fileID) {
			t.Errorf("%s sent %v", text, m)
		}
	}
	if m := api.take("sendAnimation"); len(m) != 0 {
		t.Errorf("sent an extra %v", m)
	}
	api.fail = "sendRichMessage"
	command(1, "/guide")
	if m := api.take("sendAnimation"); len(m) != 1 || m[0]["animation"] != fileID || m[0]["caption"] == "" {
		t.Errorf("bad fallback %v", m)
	}

	// Sending the guide to a chat is not a sent emote.
	b.ProcessUpdate(tb.Update{ChosenInlineResult: &tb.ChosenInlineResult{From: tb.User{ID: 1}, ResultID: guideResultID}})
	if _, total, _ := store.List(stats.KindSent, stats.Filter{}, 1, 0); total != 0 {
		t.Error("the guide was recorded as an emote")
	}
}

func TestGuideText(t *testing.T) {
	if n := len([]rune(htmlTag.ReplaceAllString(guideCaption(strings.Repeat("x", 32)), ""))); n > 1024 {
		t.Errorf("caption has %d characters", n)
	}
	for _, text := range []string{guideDocument("testbot"), guideCaption("testbot")} {
		if strings.Contains(text, "BOT") {
			t.Error("the name of the bot is not filled in")
		}
		// Boolean attributes are not valid XML, but the rest must be.
		d := xml.NewDecoder(strings.NewReader("<x>" + strings.ReplaceAll(text, " bordered striped", "") + "</x>"))
		for {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("bad markup: %v", err)
			}
		}
	}
}
