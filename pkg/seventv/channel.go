package seventv

import (
	"context"
	"errors"
	"fmt"
	graphql "github.com/hasura/go-graphql-client"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ObjectID is a custom scalar type matching 7TV's ObjectID GQL type.
type ObjectID string

// errNotFound means that there is no such channel.
var errNotFound = errors.New("not found on 7TV")

// Users type several queries in a row for the same channels, and a group has many of them.
const cacheTime = time.Minute

type cached struct {
	at     time.Time
	done   chan struct{} // closed when the rest is set
	emotes []Emote
	err    error
}

var (
	cacheMu sync.Mutex
	cache   = make(map[string]*cached)
)

// ChannelEmotes returns all emotes from a channel's emote sets by 7TV username (case-insensitive).
// They can be up to a minute old. The result must not be changed.
func ChannelEmotes(username string) ([]Emote, error) {
	return remember(strings.ToLower(username), fetchChannel)
}

// remember returns what fetch has recently returned for the key, or calls it. Errors are not kept.
func remember(key string, fetch func(string) ([]Emote, error)) ([]Emote, error) {
	cacheMu.Lock()
	for k, c := range cache {
		if time.Since(c.at) > cacheTime {
			delete(cache, k)
		}
	}
	c := cache[key]
	if c != nil {
		cacheMu.Unlock()
		<-c.done
		return c.emotes, c.err
	}
	c = &cached{at: time.Now(), done: make(chan struct{}), err: errors.New("fetching failed")}
	cache[key] = c
	cacheMu.Unlock()

	defer func() {
		if c.err != nil {
			cacheMu.Lock()
			if cache[key] == c {
				delete(cache, key)
			}
			cacheMu.Unlock()
		}
		close(c.done)
	}()
	c.emotes, c.err = fetch(key)
	return c.emotes, c.err
}

// ChannelExists reports whether there is a channel with this 7TV username (case-insensitive).
func ChannelExists(username string) (bool, error) {
	_, err := findChannel(graphql.NewClient(gqlEndpoint, http.DefaultClient), username)
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	return err == nil, err
}

// findChannel returns the ID of the user with exactly this username.
func findChannel(client *graphql.Client, username string) (string, error) {
	lower := strings.ToLower(username)
	usersQ := struct {
		Users []struct {
			ID       string
			Username string
		} `graphql:"users(query: $query)"`
	}{}
	if err := client.Query(context.Background(), &usersQ, map[string]interface{}{
		"query": graphql.String(lower),
	}); err != nil {
		return "", fmt.Errorf("could not search 7TV users for %q: %w", username, err)
	}

	for _, u := range usersQ.Users {
		if strings.ToLower(u.Username) == lower {
			return u.ID, nil
		}
	}
	return "", fmt.Errorf("channel %q %w", username, errNotFound)
}

func fetchChannel(username string) ([]Emote, error) {
	client := graphql.NewClient(gqlEndpoint, http.DefaultClient)
	userID, err := findChannel(client, username)
	if err != nil {
		return nil, err
	}

	emoteSetQ := struct {
		User struct {
			EmoteSets []struct {
				Emotes []struct {
					Name string
					Data struct {
						Animated bool
						Host     struct {
							Url   string
							Files []struct {
								Width  int
								Height int
							}
						}
					}
				}
			} `graphql:"emote_sets"`
		} `graphql:"user(id: $id)"`
	}{}
	if err := client.Query(context.Background(), &emoteSetQ, map[string]interface{}{
		"id": ObjectID(userID),
	}); err != nil {
		return nil, fmt.Errorf("could not fetch emotes for channel %q: %w", username, err)
	}

	seen := make(map[string]bool)
	var emotes []Emote
	for _, set := range emoteSetQ.User.EmoteSets {
		for _, e := range set.Emotes {
			if seen[e.Name] || e.Data.Host.Url == "" || len(e.Data.Host.Files) == 0 {
				continue
			}
			seen[e.Name] = true
			em := Emote{Name: e.Name}
			file := e.Data.Host.Files[len(e.Data.Host.Files)-1]
			em.Width = file.Width
			em.Height = file.Height
			em.Mime = "png"
			if e.Data.Animated {
				em.Mime = "gif"
			}
			em.URL = fmt.Sprintf("https:%s/%s.%s", e.Data.Host.Url, "4x", em.Mime)
			emotes = append(emotes, em)
		}
	}
	return emotes, nil
}
