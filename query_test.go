package main

import "testing"

func TestParseQuery(t *testing.T) {
	for raw, want := range map[string]searchQuery{
		"pepe":                    {text: "pepe", maxResults: 50},
		"5 pepe":                  {text: "pepe", maxResults: 5, countSet: true},
		"@xqc":                    {channel: "xqc", maxResults: 50},
		"'pepe'":                  {text: "pepe", exactCI: true, maxResults: 50},
		`"`:                       {text: `"`, maxResults: 50},
		`67 @melharucos *"melHi"`: {text: "melHi", channel: "melharucos", exact: true, showNames: true, maxResults: 67, countSet: true},
	} {
		if got := parseQuery(raw); got != want {
			t.Errorf("parseQuery(%q) = %+v, want %+v", raw, got, want)
		}
	}
}
