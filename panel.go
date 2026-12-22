package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Sadzeih/bttv-telegram/pkg/stats"
	tb "gopkg.in/tucnak/telebot.v2"
)

// A panel is a message with stats and buttons that change its view and filters.
// Its state is kept in the store, since Telegram limits button data to 64 bytes.

// Views of a panel, also the names of the commands that open them.
const (
	viewStats    = "stats"
	viewSearches = "searches"
	viewSent     = "sent"
)

// Kinds of filters. Only exclusions can be applied several at a time.
const (
	argPeriod  = "period"
	argMode    = "mode"
	argCaption = "caption"
	argUser    = "user"
	argChannel = "channel"
	argText    = "text"
	argPage    = "page"

	argNotUser    = "notuser"
	argNotChannel = "notchannel"
)

// Button actions.
const (
	actionView    = "view"    // data is a view
	actionSet     = "set"     // data is a kind of filter and its new value, if any
	actionPick    = "pick"    // data is a kind of filter to choose a value for
	actionExclude = "exclude" // data is an exclusion to add or remove
	actionClear   = "clear"   // removes all filters
	actionRefresh = "refresh" // also leaves the picker
	actionToggle  = "toggle"  // data is a setting, not used in panels
)

type option struct{ label, value string }

var (
	viewOptions = []option{{"📊 Stats", viewStats}, {"🔍 Searches", viewSearches}, {"📤 Sent", viewSent}}

	periodOptions = []option{{"Today", "today"}, {"Yesterday", "yesterday"}, {"7d", "7d"}, {"30d", "30d"}, {"All", ""}}
	modeOptions   = []option{{"Any mode", ""}, {"Fuzzy", stats.ModeFuzzy}, {"Exact", stats.ModeExact}, {"Exact CI", stats.ModeExactCI}}
)

// argKind returns the kind of a valid filter.
func argKind(arg string) string {
	switch arg {
	case stats.ModeFuzzy, stats.ModeExact, stats.ModeExactCI:
		return argMode
	case "caption":
		return argCaption
	}
	for _, kind := range []string{argPage, argChannel, argText} {
		if strings.HasPrefix(arg, kind+":") {
			return kind
		}
	}
	if strings.HasPrefix(arg, "-"+argChannel+":") {
		return argNotChannel
	}
	if id, err := strconv.ParseInt(arg, 10, 64); err == nil || strings.HasPrefix(strings.TrimPrefix(arg, "-"), "@") {
		if id < 0 || arg[0] == '-' {
			return argNotUser
		}
		return argUser
	}
	return argPeriod
}

// getArg returns the filter of a kind, or an empty string if there is none.
func getArg(args, kind string) string {
	found := getArgs(args, kind)
	if len(found) == 0 {
		return ""
	}
	return found[len(found)-1] // the last one wins, like in stats.ParseFilter
}

// setArg replaces the filter of a kind, or removes it if the value is empty.
func setArg(args, kind, value string) string {
	var kept []string
	for _, arg := range strings.Fields(args) {
		if argKind(arg) != kind {
			kept = append(kept, arg)
		}
	}
	if value != "" {
		kept = append(kept, value)
	}
	return strings.Join(kept, " ")
}

// getArgs returns all filters of a kind.
func getArgs(args, kind string) []string {
	var found []string
	for _, arg := range strings.Fields(args) {
		if argKind(arg) == kind {
			found = append(found, arg)
		}
	}
	return found
}

func hasArg(args, value string) bool {
	for _, arg := range strings.Fields(args) {
		if arg == value {
			return true
		}
	}
	return false
}

// toggleArg removes the filter if it's there and adds it otherwise.
func toggleArg(args, value string) string {
	if !hasArg(args, value) {
		return strings.TrimSpace(args + " " + value)
	}
	var kept []string
	for _, arg := range strings.Fields(args) {
		if arg != value {
			kept = append(kept, arg)
		}
	}
	return strings.Join(kept, " ")
}

func button(action, label, data string) tb.InlineButton {
	return tb.InlineButton{Unique: action, Text: label, Data: data}
}

func setButton(kind, label, value string) tb.InlineButton {
	return button(actionSet, label, strings.TrimSpace(kind+" "+value))
}

func mark(label string, active bool) string {
	if active {
		return "✅ " + label
	}
	return label
}

func excludeLabel(what string, n int) string {
	if n == 0 {
		return "🚫 Exclude " + what
	}
	return fmt.Sprintf("🚫 Excluded %s: %d", what, n)
}

// panelButtons returns the main buttons of a panel.
func panelButtons(view, args string, page, pages int) *tb.ReplyMarkup {
	var views, periods, modes []tb.InlineButton
	for _, o := range viewOptions {
		views = append(views, button(actionView, mark(o.label, o.value == view), o.value))
	}
	for _, o := range periodOptions {
		periods = append(periods, setButton(argPeriod, mark(o.label, o.value == getArg(args, argPeriod)), o.value))
	}
	for _, o := range modeOptions {
		modes = append(modes, setButton(argMode, mark(o.label, o.value == getArg(args, argMode)), o.value))
	}

	user, channel := "all", "all"
	if arg := getArg(args, argUser); arg != "" {
		user = arg
	}
	if arg := getArg(args, argChannel); arg != "" {
		channel = strings.TrimPrefix(arg, argChannel+":")
	}
	caption := "caption"
	if getArg(args, argCaption) != "" {
		caption = "" // tapping it again removes the filter
	}

	rows := [][]tb.InlineButton{views, periods, modes, {
		button(actionPick, "👤 "+truncate(user, 20), argUser),
		button(actionPick, "📺 "+truncate(channel, 20), argChannel),
		setButton(argCaption, mark("Caption", caption == ""), caption),
	}, {
		button(actionPick, excludeLabel("users", len(getArgs(args, argNotUser))), argNotUser),
		button(actionPick, excludeLabel("channels", len(getArgs(args, argNotChannel))), argNotChannel),
	}}

	var paging []tb.InlineButton
	if page > 1 {
		paging = append(paging, setButton(argPage, "◀️", "page:"+strconv.Itoa(page-1)))
	}
	if page < pages {
		paging = append(paging, setButton(argPage, "▶️", "page:"+strconv.Itoa(page+1)))
	}
	if len(paging) > 0 {
		rows = append(rows, paging)
	}

	last := []tb.InlineButton{button(actionRefresh, "🔄 Refresh", "")}
	if args != "" {
		last = append(last, button(actionClear, "✖️ Clear filters", ""))
	}
	return &tb.ReplyMarkup{InlineKeyboard: append(rows, last)}
}

// pickerButtons returns buttons to choose or exclude some of the top users or channels
// among those that match the other filters.
func (a admin) pickerButtons(kind, args string) (*tb.ReplyMarkup, error) {
	excluding := kind == argNotUser || kind == argNotChannel
	users := kind == argUser || kind == argNotUser
	if !users && kind != argChannel && kind != argNotChannel {
		return nil, fmt.Errorf("can't choose %q", kind)
	}

	// Ignore the filter that is being chosen. When excluding, also ignore the chosen
	// user or channel, as nobody else would be listed.
	others := setArg(args, kind, "")
	if kind == argNotUser {
		others = setArg(others, argUser, "")
	} else if kind == argNotChannel {
		others = setArg(others, argChannel, "")
	}
	f, _, err := stats.ParseFilter(others, a.now())
	if err != nil {
		return nil, err
	}
	s, err := a.store.Summary(f, a.now())
	if err != nil {
		return nil, err
	}

	var options []option
	if users {
		for _, u := range s.TopUsers {
			id := strconv.FormatInt(u.ID, 10)
			if u.Username != "" {
				options = append(options, option{"@" + u.Username, "@" + strings.ToLower(u.Username)})
			} else if u.Name != "" {
				options = append(options, option{truncate(u.Name, 30), id})
			} else {
				options = append(options, option{id, id})
			}
		}
	} else {
		for _, c := range s.TopChannels {
			// Anything can be typed as a channel, but real names are short.
			if len(c.Name) <= 40 && len(strings.Fields(c.Name)) == 1 {
				options = append(options, option{c.Name, argChannel + ":" + c.Name})
			}
		}
	}

	first, action, prefix := "All channels", actionSet, kind+" "
	if users {
		first = "All users"
	}
	if excluding {
		first, action, prefix = "Exclude none", actionExclude, "-"
		// Exclusions can be removed even if they are not at the top.
		listed := make(map[string]bool)
		for _, o := range options {
			listed["-"+o.value] = true
		}
		for _, arg := range getArgs(args, kind) {
			value := arg[1:]
			if !listed[arg] && len(value) <= 50 {
				options = append(options, option{strings.TrimPrefix(value, argChannel+":"), value})
			}
		}
	}

	rows := [][]tb.InlineButton{{setButton(kind, mark(first, getArg(args, kind) == ""), "")}}
	for i, o := range options {
		if i%2 == 0 {
			rows = append(rows, nil)
		}
		label := o.label
		if excluding && hasArg(args, "-"+o.value) {
			label = "🚫 " + o.label
		} else if !excluding {
			label = mark(o.label, hasArg(args, o.value))
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], button(action, label, prefix+o.value))
	}
	rows = append(rows, []tb.InlineButton{button(actionRefresh, "⬅️ Back", "")})
	return &tb.ReplyMarkup{InlineKeyboard: rows}, nil
}

// panel renders a panel.
func (a admin) panel(view, args string) (reply, error) {
	args = strings.ToLower(strings.Join(strings.Fields(args), " "))
	f, page, err := stats.ParseFilter(args, a.now())
	if err != nil {
		return reply{}, fmt.Errorf("%w, see /help", err)
	}

	var text string
	pages := 1
	switch view {
	case viewStats:
		text, err = a.stats(f, args)
	case viewSearches:
		text, pages, err = a.list(stats.KindSearch, "🔍 Searches", searchLabel, f, page, args)
	case viewSent:
		text, pages, err = a.list(stats.KindSent, "📤 Sent", sentLabel, f, page, args)
	default:
		err = fmt.Errorf("unknown view %q", view)
	}
	if err != nil {
		return reply{}, err
	}
	return reply{text: text, buttons: panelButtons(view, args, page, pages), view: view, args: args}, nil
}

// press updates a panel after a button press.
func (a admin) press(userID int64, messageID int, action, data string) (reply, error) {
	view, args, err := a.store.Panel(userID, messageID)
	if err != nil {
		return reply{}, fmt.Errorf("this message is too old, send /stats again")
	}

	switch action {
	case actionView:
		view, args = data, setArg(args, argPage, "")
	case actionSet:
		kind, value := data, ""
		if i := strings.IndexByte(data, ' '); i >= 0 {
			kind, value = data[:i], data[i+1:]
		}
		if kind != argPage {
			args = setArg(args, argPage, "")
		}
		args = setArg(args, kind, value)
	case actionExclude:
		args = toggleArg(setArg(args, argPage, ""), data)
	case actionClear:
		args = ""
	}

	r, err := a.panel(view, args)
	if err == nil && action == actionPick {
		r.buttons, err = a.pickerButtons(data, r.args)
	}
	if err == nil && action == actionExclude {
		r.buttons, err = a.pickerButtons(argKind(data), r.args) // stay to exclude more
	}
	return r, err
}
