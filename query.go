package main

import (
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/Sadzeih/bttv-telegram/pkg/seventv"
	"github.com/Sadzeih/bttv-telegram/pkg/stats"
)

// searchQuery is a parsed inline query.
type searchQuery struct {
	text       string
	channel    string // as typed, can be a shortcut
	channels   string // space-separated channels of the shortcut, if it's one
	exact      bool
	exactCI    bool
	showNames  bool
	maxResults int
	countSet   bool
}

func parseQuery(text string) searchQuery {
	sq := searchQuery{maxResults: seventv.PageSize}

	// Parse optional leading count: "5 pepe" → maxResults=5, text="pepe".
	if parts := strings.SplitN(text, " ", 2); len(parts) == 2 {
		if n, parseErr := strconv.Atoi(parts[0]); parseErr == nil && n > 0 {
			sq.maxResults = n
			text = parts[1]
			sq.countSet = true
		}
	}

	// Parse optional channel prefix: "@xqc pepe" → channel="xqc", text="pepe".
	if strings.HasPrefix(text, "@") {
		parts := strings.SplitN(text, " ", 2)
		sq.channel = parts[0][1:]
		if len(parts) == 2 {
			text = parts[1]
		} else {
			text = ""
		}
	}

	// Parse * prefix: show emote name as title in results (ignored for exact search).
	if strings.HasPrefix(text, "*") {
		sq.showNames = true
		text = text[1:]
	}

	// Exact case-sensitive search: "pepe"
	sq.exact = len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"'
	if sq.exact {
		text = text[1 : len(text)-1]
	}
	// Exact case-insensitive search: 'pepe'
	sq.exactCI = !sq.exact && len(text) >= 2 && text[0] == '\'' && text[len(text)-1] == '\''
	if sq.exactCI {
		text = text[1 : len(text)-1]
	}

	sq.text = text
	return sq
}

// expand finds channels if the user typed the name of their shortcut.
func (sq searchQuery) expand(store *stats.Store, userID int64) searchQuery {
	if sq.channel == "" {
		return sq
	}
	channels, err := store.ShortcutChannels(userID, sq.channel)
	if err != nil {
		log.Println("could not read shortcuts:", err)
	}
	sq.channels = strings.Join(channels, " ")
	return sq
}

// channelNames returns names of channels to search in, if any.
func (sq searchQuery) channelNames() []string {
	if sq.channels != "" {
		return strings.Fields(sq.channels)
	}
	if sq.channel != "" {
		return []string{sq.channel}
	}
	return nil
}

// label describes the filters in a few words, or returns an empty string if there are none.
// loaded is the number of channels that could be searched.
func (sq searchQuery) label(loaded int) string {
	var filters []string
	if sq.countSet {
		filters = append(filters, fmt.Sprintf("max %d", sq.maxResults))
	}
	if channels := sq.channelNames(); len(channels) > 0 {
		label := "@" + truncate(sq.channel, 20)
		if len(channels) > 1 {
			count := strconv.Itoa(len(channels))
			if loaded < len(channels) {
				count = fmt.Sprintf("%d of %s", loaded, count)
			}
			label += fmt.Sprintf(" (%s channels)", count)
		} else if sq.channels != "" {
			label += " → " + truncate(channels[0], 20)
		}
		filters = append(filters, label)
	}
	if sq.showNames {
		filters = append(filters, "caption")
	}
	if sq.exact {
		filters = append(filters, "exact name")
	} else if sq.exactCI {
		filters = append(filters, "exact, any case")
	}
	return truncate(strings.Join(filters, " · "), 64)
}

// event returns a stats event for the query.
func (sq searchQuery) event(kind, raw string) stats.Event {
	mode := stats.ModeFuzzy
	if sq.exact {
		mode = stats.ModeExact
	} else if sq.exactCI {
		mode = stats.ModeExactCI
	}
	return stats.Event{
		Kind:    kind,
		Raw:     raw,
		Text:    sq.text,
		Channel: strings.Join(sq.channelNames(), "+"),
		Mode:    mode,
		Caption: sq.showNames,
	}
}
