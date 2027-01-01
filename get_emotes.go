package main

import (
	"log"
	"sync"

	"github.com/Sadzeih/bttv-telegram/pkg/emote"
	"github.com/Sadzeih/bttv-telegram/pkg/seventv"
)

var channelEmotes = seventv.ChannelEmotes // replaced in tests

// getEmotes returns a page of a global search, or everything found in channels.
// loaded is the number of channels that could be searched. It fails only if there are none.
func getEmotes(sq searchQuery, page int) (found []emote.Emote, loaded int, err error) {
	channels := sq.channelNames()
	if len(channels) == 0 {
		raw, err := seventv.SearchEmotes(sq.text, page)
		if err != nil {
			return nil, 0, err
		}
		return sq.filter(convert(raw), emote.SearchEmotes), 0, nil
	}

	lists, errs := make([][]emote.Emote, len(channels)), make([]error, len(channels))
	var wg sync.WaitGroup
	for i, channel := range channels {
		wg.Add(1)
		go func(i int, channel string) {
			defer wg.Done()
			raw, err := channelEmotes(channel)
			lists[i], errs[i] = convert(raw), err
		}(i, channel)
	}
	wg.Wait()
	for _, e := range errs {
		if e == nil {
			loaded++
		} else {
			err = e
			log.Println(e)
		}
	}
	if loaded == 0 {
		return nil, 0, err
	}
	for i, list := range lists {
		if sq.text != "" {
			lists[i] = sq.filter(list, emote.ChannelSearchEmotes)
		}
	}
	return mix(lists), loaded, nil
}

// filter returns emotes that match the query. Inexact queries use the search function.
func (sq searchQuery) filter(emotes []emote.Emote, search func(string, []emote.Emote) []emote.Emote) []emote.Emote {
	switch {
	case sq.exact:
		return emote.ExactSearchEmotes(sq.text, emotes)
	case sq.exactCI:
		return emote.ExactCISearchEmotes(sq.text, emotes)
	}
	return search(sq.text, emotes)
}

func convert(raw []seventv.Emote) []emote.Emote {
	emotes := make([]emote.Emote, len(raw))
	for i, e := range raw {
		emotes[i] = e.Convert()
	}
	return emotes
}

// mix takes emotes from each list in turn, so that a limit leaves some from all channels.
// Emotes that several channels have under the same name are not repeated.
func mix(lists [][]emote.Emote) []emote.Emote {
	if len(lists) == 1 {
		return lists[0]
	}
	type key struct{ name, url string }
	seen := make(map[key]bool)
	var mixed []emote.Emote
	for i, more := 0, true; more; i++ {
		more = false
		for _, list := range lists {
			if i >= len(list) {
				continue
			}
			more = true
			if k := (key{list[i].Name, list[i].URL}); !seen[k] {
				seen[k] = true
				mixed = append(mixed, list[i])
			}
		}
	}
	return mixed
}
