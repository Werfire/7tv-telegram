package main

import (
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Sadzeih/bttv-telegram/pkg/seventv"
	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

const minSecretLength = 16

func main() {
	b, err := tb.NewBot(tb.Settings{
		Token: os.Getenv("TOKEN"),
		Poller: &tb.Webhook{
			Listen: os.Getenv("LISTEN_ADDR"),
			// Telegram keeps the previous list unless one is given.
			AllowedUpdates: []string{"message", "inline_query", "chosen_inline_result", "callback_query"},
			Endpoint: &tb.WebhookEndpoint{
				PublicURL: os.Getenv("PUBLIC_URL"),
			},
		},
	})

	if err != nil {
		log.Fatal(err)
	}

	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "stats.db"
	}
	store, err := stats.Open(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	sc := registerShortcuts(b, store, seventv.ChannelExists)
	g := registerGuide(b, store, sc)

	var t *tracker
	if secret := strings.TrimSpace(os.Getenv("ADMIN_SECRET")); secret != "" {
		if len(secret) < minSecretLength {
			log.Fatalf("ADMIN_SECRET must have at least %d characters, so that it can't be guessed", minSecretLength)
		}
		notify := newNotifier(b)
		if err := registerAdmin(b, store, secret, notify, g.prepare, sc.answer); err != nil {
			log.Fatal(err)
		}
		t = newTracker(store, notify)
	}

	registerInline(b, store, t, g)
	go g.prepare()
	b.Start()
}

// registerInline adds handlers for inline mode.
func registerInline(b *tb.Bot, store *stats.Store, t *tracker, g *guide) {
	b.Handle(tb.OnChosenInlineResult, t.sent)

	b.Handle(tb.OnQuery, func(q *tb.Query) {
		start := time.Now()
		t.seen(q.From)

		if strings.TrimSpace(q.Text) == "" {
			g.answer(q)
			return
		}

		// Parse page offset sent by Telegram on scroll.
		pageOffset := 0
		if q.Offset != "" {
			if n, parseErr := strconv.Atoi(q.Offset); parseErr == nil && n >= 0 {
				pageOffset = n
			}
		}

		sq := parseQuery(q.Text).expand(store, int64(q.From.ID))
		showNames, maxResults, countSet := sq.showNames, sq.maxResults, sq.countSet

		// Global search requires a non-empty query.
		if sq.text == "" && sq.channel == "" {
			return
		}

		log.Printf("@%s text=%q channel=%q exact=%v exactCI=%v showNames=%v max=%d offset=%d",
			q.From.Username, sq.text, sq.event("", "").Channel, sq.exact, sq.exactCI, showNames, maxResults, pageOffset)

		// For global search, convert byte offset to 1-based page number.
		page := pageOffset/seventv.PageSize + 1

		emotes, loaded, err := getEmotes(sq, page)

		respond := func(resp *tb.QueryResponse) {
			button := filterButton(sq, loaded)
			answerErr := answer(b, q, resp, button)
			if answerErr != nil && button != nil {
				log.Println("could not answer with filters, trying without them:", answerErr)
				answerErr = answer(b, q, resp, nil)
			}
			if answerErr != nil {
				log.Println(answerErr)
			}
		}

		if pageOffset == 0 {
			found := len(emotes)
			if err != nil {
				found = -1
			}
			t.searched(q.From, start, q.Text, sq, found)
		}

		// On subsequent pages, silently stop on error or exhaustion.
		if pageOffset > 0 && (err != nil || len(emotes) == 0) {
			respond(&tb.QueryResponse{})
			return
		}

		// On the first page, show error/empty states as article results.
		if err != nil || len(emotes) == 0 {
			var article *tb.ArticleResult
			if err != nil {
				log.Println(err)
				article = &tb.ArticleResult{
					Title: "❌ Channel not found on 7TV",
					Text:  "I couldn't find the channel... maybe it doesn't exist 🤔",
				}
			} else {
				article = &tb.ArticleResult{
					Title: "🔍 No emotes found",
					Text:  "I struggled to find my emote 😔",
				}
			}
			article.SetResultID("1")
			respond(&tb.QueryResponse{Results: tb.Results{article}})
			return
		}

		var nextOffset string
		if countSet && maxResults <= seventv.PageSize {
			// Small manual limit: slice once, no pagination.
			emotes = emotes[:int(math.Min(float64(maxResults), float64(len(emotes))))]
		} else if sq.channel != "" {
			// Channel: paginate in-memory slice, capped at maxResults when countSet.
			total := len(emotes)
			first := pageOffset
			if first >= total || (countSet && first >= maxResults) {
				respond(&tb.QueryResponse{})
				return
			}
			end := int(math.Min(float64(first+seventv.PageSize), float64(total)))
			if countSet && end > maxResults {
				end = maxResults
			}
			emotes = emotes[first:end]
			if end < total && (!countSet || end < maxResults) {
				nextOffset = strconv.Itoa(end)
			}
		} else {
			// Global: trim to cap on the last page, then paginate if more remain.
			if countSet && pageOffset+len(emotes) > maxResults {
				emotes = emotes[:maxResults-pageOffset]
			}
			if len(emotes) == seventv.PageSize && (!countSet || pageOffset+seventv.PageSize < maxResults) {
				nextOffset = strconv.Itoa(pageOffset + seventv.PageSize)
			}
		}

		resultIDs := t.resultIDs(pageOffset, emotes)
		results := make(tb.Results, len(emotes))
		for i, e := range emotes {
			var result tb.Result
			switch e.Type {
			case "png":
				r := &tb.PhotoResult{
					URL:      e.URL,
					ThumbURL: e.URL,
					Width:    e.Width,
					Height:   e.Height,
				}
				if showNames {
					r.Title = e.Name
					r.Caption = e.Name
				}
				result = r
			case "gif", "webp":
				r := &tb.GifResult{
					URL:       e.URL,
					ThumbURL:  e.URL,
					ThumbMIME: "image/gif",
					Width:     e.Width,
					Height:    e.Height,
				}
				if showNames {
					r.Title = e.Name
					r.Caption = e.Name
				}
				result = r
			default:
				result = nil
			}

			if result == nil {
				continue
			}
			result.SetResultID(resultIDs[i])
			results[i] = result
		}

		respond(&tb.QueryResponse{Results: results, NextOffset: nextOffset})
	})
}

// resultsButton is shown above inline results and opens the chat with the bot.
type resultsButton struct {
	Text  string `json:"text"`
	Start string `json:"start_parameter"` // of /start
}

// filterButton returns a button that shows filters of the search, or nil if there are none.
func filterButton(sq searchQuery, loaded int) *resultsButton {
	label := sq.label(loaded)
	if label == "" {
		return nil
	}
	if sq.channels != "" {
		return &resultsButton{Text: label, Start: shortcutsStart}
	}
	return &resultsButton{Text: label, Start: guideStart}
}

// answer is like b.Answer, but forbids Telegram to cache the results, so that every
// query reaches the bot. telebot omits a zero cache_time, which Telegram takes as 5 minutes.
func answer(b *tb.Bot, q *tb.Query, resp *tb.QueryResponse, button *resultsButton) error {
	resp.QueryID = q.ID
	resp.IsPersonal = true // users have different shortcuts
	_, err := b.Raw("answerInlineQuery", struct {
		*tb.QueryResponse
		CacheTime int            `json:"cache_time"`
		Button    *resultsButton `json:"button,omitempty"`
	}{QueryResponse: resp, Button: button})
	return err
}
