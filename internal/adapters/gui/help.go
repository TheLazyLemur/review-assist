package gui

// hint is a key and what it does, for the footer and the help.
type hint struct{ key, does string }

type helpSection struct {
	title string
	keys  []hint
}

// helpFor is the TUI's help for a screen, and how the editors submit.
func helpFor(s screen) []helpSection {
	secs := []helpSection{{"Global", []hint{{"ctrl+c", "quit"}, {"?", "this help"}, {"q / esc", "back / quit"}, {"gg / G", "top / bottom"}, {"ctrl+d / ctrl+u", "half page down / up"}}}}
	if s == screenList {
		secs = append(secs, helpSection{"PR list", []hint{{"j / k", "move"}, {"enter / l", "open PR"}, {"/", "filter (esc clears)"}, {"s", "cycle open/closed/merged/all"}, {"r", "refresh"}, {"o", "open in browser"}}})
	} else {
		secs = append(secs,
			helpSection{"PR", []hint{{"1 2 3 / tab", "overview, diff, agent"}, {"a", "approve"}, {"x", "request changes"}, {"C", "PR-level comment"}, {"m", "all actions (merge, close, draft, checkout…)"}, {"A", "run / cancel agent review"}, {"r", "refresh"}, {"o", "open in browser"}}},
			helpSection{"Diff", []hint{{"j / k", "next / previous line"}, {"] / [", "next / previous file"}, {"O", "reading order: ask, toggle, cancel"}, {"S", "file summaries: ask, toggle, cancel"}, {"} / {", "next / previous hunk"}, {"h / l", "scroll left / right"}, {"0", "reset horizontal scroll"}, {"f", "file list on/off"}, {"c", "comment on line (or selection)"}, {"v / V", "start visual selection"}, {"F", "comment on whole file"}, {"R", "reply to thread on line"}, {"D", "delete my comment on line"}, {"t", "show/hide comments"}, {"n / N", "next / previous agent finding"}}},
			helpSection{"Agent", []hint{{"j / k", "select finding"}, {"enter", "jump to line in diff"}, {"c", "draft a comment from the suggestion (you edit and post)"}, {"ctrl+d / ctrl+u", "scroll the explanation"}}},
		)
	}
	return append(secs, helpSection{"Editors", []hint{{"alt+enter", "submit (also ctrl+s, ctrl+enter, cmd+enter)"}, {"esc", "cancel (twice if you typed)"}}})
}

// hints is the footer's key line for what shows.
func (a *app) hints() []hint {
	if a.screen == screenList {
		if a.list.filtering {
			return []hint{{"type", "filter"}, {"enter", "keep"}, {"esc", "clear"}}
		}
		return []hint{{"j/k", "move"}, {"enter", "open"}, {"/", "filter"}, {"s", "state"}, {"r", "refresh"}, {"o", "browser"}, {"?", "help"}, {"q", "quit"}}
	}
	common := []hint{{"1/2/3", "tabs"}, {"a", "approve"}, {"x", "req changes"}, {"C", "comment"}, {"m", "actions"}, {"A", "agent"}, {"?", "help"}, {"q", "back"}}
	switch a.pr.tab {
	case tabDiff:
		if a.pr.selecting {
			return []hint{{"j/k", "extend"}, {"c", "comment on range"}, {"esc", "cancel"}}
		}
		return append([]hint{{"j/k", "line"}, {"]/[", "file"}, {"}/{", "hunk"}, {"O", "order"}, {"S", "summary"}, {"c", "comment"}, {"v", "select"}, {"n/N", "finding"}}, common...)
	case tabAgent:
		return append([]hint{{"j/k", "finding"}, {"enter", "go to line"}, {"c", "draft comment"}}, common...)
	default:
		return append([]hint{{"j/k", "scroll"}}, common...)
	}
}
