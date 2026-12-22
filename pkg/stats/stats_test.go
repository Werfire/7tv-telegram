package stats

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var now = time.Date(2026, 3, 10, 15, 0, 0, 0, time.FixedZone("test", 3*3600))

func TestParseFilter(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 3, d, 0, 0, 0, 0, now.Location()) }
	for args, want := range map[string]Filter{
		"":                       {},
		"@Someone channel:@XQC":  {Username: "someone", Channel: "xqc"},
		"12345 exactci caption":  {UserID: 12345, Mode: ModeExactCI, Caption: true},
		"today":                  {Since: day(10)},
		"yesterday":              {Since: day(9), Until: day(10)},
		"24h":                    {Since: now.Add(-24 * time.Hour)},
		"7d text:ПеПе":           {Since: now.AddDate(0, 0, -7), Text: "пепе"},
		"2026-03-05":             {Since: day(5), Until: day(6)},
		"2026-03-05..2026-03-07": {Since: day(5), Until: day(8)},
		"2026-03-05..":           {Since: day(5)},
		"..2026-03-07":           {Until: day(8)},
		"-@Ann -@bob -5 -7 -channel:XQC -channel:@b": {NotUsernames: []string{"ann", "bob"},
			NotUserIDs: []int64{5, 7}, NotChannels: []string{"xqc", "b"}},
	} {
		if got, page, err := ParseFilter(args, now); err != nil || !reflect.DeepEqual(got, want) || page != 1 {
			t.Errorf("ParseFilter(%q) = %+v, %d, %v, want %+v", args, got, page, err, want)
		}
	}
	if _, page, err := ParseFilter("page:3", now); err != nil || page != 3 {
		t.Errorf("page:3 gave %d, %v", page, err)
	}
	for _, args := range []string{"nonsense", "page:0", "page:x", "channel:", "2026-13-01", "..", "@", "0d", "d", "ы", "0", "-", "-@", "-channel:", "-channel:@", "-today"} {
		if _, _, err := ParseFilter(args, now); err == nil {
			t.Errorf("ParseFilter(%q) should fail", args)
		}
	}
}

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "stats.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	ann, bob := User{1, "Ann", "Ann A"}, User{7000000000, "", "Bob"}
	for _, u := range []User{ann, bob} {
		if isNew, err := s.Touch(u, now); err != nil || !isNew {
			t.Fatalf("first Touch = %v, %v", isNew, err)
		}
		if isNew, err := s.Touch(u, now); err != nil || isNew {
			t.Fatalf("second Touch = %v, %v", isNew, err)
		}
	}

	refs := []Emote{{"a", "u1"}, {"b", "u1"}, {"a", "u1"}}
	ids, err := s.EmoteIDs(refs)
	check(err)
	if ids[0] != ids[2] || ids[0] == ids[1] {
		t.Errorf("bad emote IDs %v", ids)
	}
	if e, err := s.Emote(ids[1]); err != nil || e != refs[1] {
		t.Errorf("Emote = %v, %v", e, err)
	}

	check(s.Add(Event{At: now, Kind: KindSearch, User: ann, Raw: "ПЕПЕ", Text: "ПЕПЕ", Mode: ModeFuzzy, Results: 3}))
	check(s.Add(Event{At: now.AddDate(0, 0, -1), Kind: KindSearch, User: ann, Raw: "пепе", Text: "пепе", Mode: ModeFuzzy}))
	check(s.Add(Event{At: now.AddDate(0, 0, -30), Kind: KindSearch, User: bob, Raw: `@XQC *"x"`, Text: "x", Channel: "XQC", Mode: ModeExact, Caption: true, Results: 1}))
	check(s.Add(Event{At: now, Kind: KindSent, User: bob, Raw: "x", Text: "x", Mode: ModeFuzzy, Emote: refs[1]}))

	for args, want := range map[string]int{
		"": 3, "@ann": 2, "7000000000": 1, "today": 1, "yesterday": 1, "7d": 2, "2026-02-01..2026-02-28": 1,
		"channel:xqc": 1, "exact": 1, "fuzzy": 2, "caption": 1, "text:пе": 2, "@ann today": 1, "@bob": 0,
		"-@ANN": 1, "-7000000000": 2, "-@ann -7000000000": 0, "-channel:xqc": 2, "-channel:other": 3, "-@nobody": 3, "@ann -channel:xqc": 2,
	} {
		f, _, err := ParseFilter(args, now)
		check(err)
		events, total, err := s.List(KindSearch, f, 10, 0)
		check(err)
		sum, err := s.Summary(f, now)
		check(err)
		if len(events) != want || total != want || sum.Searches != want {
			t.Errorf("filter %q: listed %d, total %d, summary %d, want %d", args, len(events), total, sum.Searches, want)
		}
	}

	sum, err := s.Summary(Filter{}, now)
	check(err)
	if sum.NoResults != 1 || sum.Sent != 1 || sum.Users != 2 || len(sum.Days) != 7 ||
		sum.TopSearches[0] != (Count{"пепе", 2}) || sum.TopChannels[0] != (Count{"xqc", 1}) ||
		sum.TopEmotes[0] != (Count{"b", 1}) || sum.Days[0].Searches != 1 || sum.Days[0].Sent != 1 || sum.Days[1].Searches != 1 {
		t.Errorf("bad summary %+v", sum)
	}
	if events, total, err := s.List(KindSearch, Filter{}, 2, 2); err != nil || len(events) != 1 || total != 3 || events[0].User != bob {
		t.Errorf("bad last page %+v, %d, %v", events, total, err)
	}

	// Settings and users survive a restart.
	if on, err := s.Toggle(1, "x"); err != nil || !on {
		t.Errorf("Toggle = %v, %v", on, err)
	}
	check(s.Close())
	s, err = Open(path)
	check(err)
	defer s.Close()
	if on, err := s.Enabled(1, "x"); err != nil || !on {
		t.Errorf("Enabled = %v, %v", on, err)
	}
	if on, err := s.Toggle(1, "x"); err != nil || on {
		t.Errorf("second Toggle = %v, %v", on, err)
	}
	if users, total, err := s.Users(10, 0); err != nil || total != 2 || users[0].Searches != 2 || users[1].Sent != 1 {
		t.Errorf("Users = %+v, %d, %v", users, total, err)
	}
}
