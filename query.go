package main

import (
	"strconv"
	"strings"

	"github.com/Sadzeih/bttv-telegram/pkg/seventv"
	"github.com/Sadzeih/bttv-telegram/pkg/stats"
)

// searchQuery is a parsed inline query.
type searchQuery struct {
	text       string
	channel    string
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
		Channel: sq.channel,
		Mode:    mode,
		Caption: sq.showNames,
	}
}
