package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	tb "gopkg.in/tucnak/telebot.v2"
)

// server receives updates from Telegram, like tb.Webhook, and also shows the guide as a web page.
type server struct {
	listen string
	hook   *tb.Webhook
	guide  *guide // must be set before the bot starts
}

// Poll implements tb.Poller.
func (s *server) Poll(b *tb.Bot, updates chan tb.Update, stop chan struct{}) {
	if err := b.SetWebhook(s.hook); err != nil {
		log.Fatal("could not set webhook: ", err)
	}
	srv := &http.Server{Addr: s.listen, Handler: s.handler(updates)}
	go func() {
		<-stop
		srv.Shutdown(context.Background())
		close(stop)
	}()
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal("could not listen for updates: ", err)
	}
}

func (s *server) handler(updates chan<- tb.Update) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			var update tb.Update
			if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
				log.Println("could not read an update:", err)
				return
			}
			updates <- update
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		case strings.HasSuffix(r.URL.Path, guidePagePath): // PUBLIC_URL can have a path too
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader(guidePage(s.guide.b.Me.Username)))
		case strings.HasSuffix(r.URL.Path, guideVideoPath):
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // its URL has a hash
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(guideVideo))
		default:
			http.NotFound(w, r)
		}
	})
}
