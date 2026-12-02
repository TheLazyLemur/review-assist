package gui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/TheLazyLemur/review-assist/internal/core/pr"
)

type screen int

const (
	screenList screen = iota
	screenPR
)

type tab int

const (
	tabOverview tab = iota
	tabDiff
	tabAgent
)

var tabNames = []string{"Overview", "Diff", "Agent"}

// phase is where a piece of background work is.
type phase int

const (
	running phase = iota
	done
	failed
)

type status struct {
	text string
	err  bool
	at   time.Time
}

// statusFor is how long a status that is not an error stays.
const statusFor = 6 * time.Second

// app is the whole state of the window, with no UI library in it: the view
// renders it and turns keys into the names handle takes. Only the main
// thread touches it; background work reports back through post.
type app struct {
	deps  Deps
	spawn func(func()) // runs blocking work off the main thread
	post  func(func()) // runs a change of state on the main thread
	quit  func()

	viewer   string
	screen   screen
	list     prList
	pr       *prState // nil on the list
	modal    modal
	status   status
	busy     int
	pendingG bool
	runs     map[int]*agentRun // by PR number
}

func newApp(deps Deps, spawn, post func(func()), quit func()) *app {
	return &app{deps: deps, spawn: spawn, post: post, quit: quit, list: prList{state: pr.Open}, runs: map[int]*agentRun{}}
}

// start loads what the first screen shows.
func (a *app) start() {
	a.loadPRs()
	a.loadViewer()
	if a.deps.OpenPR > 0 {
		a.openPR(a.deps.OpenPR)
	}
}

func (a *app) setStatus(s string, isErr bool) { a.status = status{s, isErr, time.Now()} }

// tick clears a status shown long enough, and says when the view next needs
// a frame for time passing: 0 when nothing waits on the clock.
func (a *app) tick(now time.Time) time.Duration {
	var next time.Duration
	if a.status.text != "" && !a.status.err {
		if left := statusFor - now.Sub(a.status.at); left > 0 {
			next = left
		} else {
			a.status.text = ""
		}
	}
	if a.runningAgents() > 0 || a.orderRunning() != "" || (a.pr != nil && a.pr.sums != nil && a.pr.sums.phase == running) {
		next = time.Second
	}
	return next
}

// ---- background work ----

func (a *app) loadPRs() {
	a.busy++
	a.list.load = running
	state := a.list.state
	a.spawn(func() {
		prs, err := a.deps.PRs.List(context.Background(), state)
		a.post(func() { a.prsLoaded(prs, err) })
	})
}

func (a *app) prsLoaded(prs []pr.Summary, err error) {
	a.busy--
	if err != nil {
		a.list.load = failed
		a.setStatus(err.Error(), true)
		return
	}
	a.list.load = done
	a.list.setPRs(prs)
}

func (a *app) loadViewer() {
	a.spawn(func() {
		login, _ := a.deps.PRs.Viewer(context.Background())
		a.post(func() { a.viewer = login })
	})
}

func (a *app) loadPR(number int) {
	a.busy++
	a.pr.load = running
	a.spawn(func() {
		d, err := a.deps.PRs.Load(context.Background(), number)
		a.post(func() { a.prLoaded(number, d, err) })
	})
}

func (a *app) prLoaded(number int, d *pr.Details, err error) {
	a.busy--
	if a.pr == nil || a.pr.number != number {
		return
	}
	if err != nil {
		a.pr.load, a.pr.loadErr = failed, err
		a.setStatus(err.Error(), true)
		return
	}
	a.pr.setData(d)
}

// act runs a code host action in the background and reports it in the
// status line; refresh reloads the list and the open PR afterwards.
func (a *app) act(what string, refresh bool, fn func(ctx context.Context) error) {
	a.busy++
	a.setStatus(what+"…", false)
	a.spawn(func() {
		err := fn(context.Background())
		a.post(func() { a.actionDone(what, refresh, err) })
	})
}

func (a *app) actionDone(what string, refresh bool, err error) {
	a.busy--
	if err != nil {
		a.setStatus(what+" failed: "+err.Error(), true)
	} else {
		a.setStatus(what+" ✓", false)
	}
	if refresh {
		a.reload()
	}
}

func (a *app) reload() {
	a.loadPRs()
	if a.pr != nil {
		a.loadPR(a.pr.number)
	}
}

// ---- keys ----

// handle takes a key by the TUI's name for it, such as "j", "G", "ctrl+d" or
// "alt+enter".
func (a *app) handle(key string) {
	if key == "ctrl+c" {
		a.quitApp()
		return
	}
	if a.modal != nil {
		a.modalKey(key)
		return
	}
	// "gg" is the one two-key vim motion, as in the TUI.
	if a.pendingG {
		a.pendingG = false
		if key == "g" {
			key = "gg"
		}
	} else if key == "g" && !a.list.filtering {
		a.pendingG = true
		return
	}
	if key == "?" && !a.list.filtering {
		a.modal = &help{sections: helpFor(a.screen)}
		return
	}
	switch a.screen {
	case screenList:
		a.listKey(key)
	case screenPR:
		a.prKey(key)
	}
}

func (a *app) quitApp() {
	for _, r := range a.runs {
		if r.phase == running {
			r.cancel()
		}
	}
	if a.pr != nil {
		a.closePR()
	}
	a.quit()
}

// ---- list ----

type prList struct {
	all       []pr.Summary
	shown     []pr.Summary
	cursor    int
	state     pr.State
	filter    string
	filtering bool
	load      phase
}

func (l *prList) setPRs(prs []pr.Summary) {
	l.all = prs
	l.apply()
}

func (l *prList) apply() {
	l.shown = l.shown[:0]
	f := strings.ToLower(l.filter)
	for _, p := range l.all {
		hay := strings.ToLower(fmt.Sprintf("#%d %s %s %s", p.Number, p.Title, p.Author, p.HeadRef))
		if f == "" || strings.Contains(hay, f) {
			l.shown = append(l.shown, p)
		}
	}
	l.cursor = min(l.cursor, max(len(l.shown)-1, 0))
}

func (l *prList) selected() (pr.Summary, bool) {
	if l.cursor < 0 || l.cursor >= len(l.shown) {
		return pr.Summary{}, false
	}
	return l.shown[l.cursor], true
}

// listHalfPage is how far ctrl+d and ctrl+u move in the list.
const listHalfPage = 5

func (a *app) listKey(key string) {
	l := &a.list
	if l.filtering {
		switch key {
		case "esc":
			l.filtering, l.filter = false, ""
		case "enter":
			l.filtering = false
		}
		l.apply()
		return
	}
	last := max(len(l.shown)-1, 0)
	switch key {
	case "q":
		a.quitApp()
	case "j", "down":
		l.cursor = min(l.cursor+1, last)
	case "k", "up":
		l.cursor = max(l.cursor-1, 0)
	case "ctrl+d":
		l.cursor = min(l.cursor+listHalfPage, last)
	case "ctrl+u":
		l.cursor = max(l.cursor-listHalfPage, 0)
	case "gg":
		l.cursor = 0
	case "G":
		l.cursor = last
	case "/":
		l.filtering = true
	case "esc":
		l.filter = ""
		l.apply()
	case "s":
		a.setListState(pr.States[(slices.Index(pr.States, l.state)+1)%len(pr.States)])
	case "r":
		a.loadPRs()
	case "enter", "l":
		if p, ok := l.selected(); ok {
			a.openPR(p.Number)
		}
	case "o":
		if p, ok := l.selected(); ok {
			a.act(fmt.Sprintf("open #%d in browser", p.Number), false, func(ctx context.Context) error {
				return a.deps.PRs.OpenInBrowser(ctx, p.Number)
			})
		}
	}
}

func (a *app) setListState(s pr.State) {
	a.list.state, a.list.cursor = s, 0
	a.loadPRs()
}

// ---- the PR screen ----

type prState struct {
	number  int
	load    phase
	loadErr error
	data    *pr.Details // kept while a refresh loads
	tab     tab

	ovScroll scroll

	// diff
	fileIdx      int
	cursor       int // index into the lines of the file shown
	xoff         int // columns scrolled sideways
	selecting    bool
	anchor       int // where the selection started, while selecting
	hideComments bool
	hideSidebar  bool
	order        *readingOrder
	sums         *fileSummaries
	sumsNext     bool // file summaries start when the reading order arrives

	// agent
	findCursor   int
	detailScroll scroll
}

// scroll is a scroll the view has yet to apply: by an amount, or to an edge.
type scroll struct {
	by float32
	to edge
}

type edge int

const (
	noEdge edge = iota
	top
	bottom
)

func (a *app) openPR(number int) {
	a.screen = screenPR
	a.pr = &prState{number: number}
	a.loadPR(number)
}

func (p *prState) setData(d *pr.Details) {
	path := ""
	if f, ok := p.file(); ok {
		path = f.Path()
	}
	p.data, p.load, p.loadErr = d, done, nil
	p.fileIdx = 0
	for i, f := range d.Files {
		if f.Path() == path {
			p.fileIdx = i
		}
	}
	p.cursor = min(p.cursor, max(len(p.lines())-1, 0))
}

func (a *app) prKey(key string) {
	p := a.pr
	switch key {
	case "q", "esc":
		if p.selecting {
			p.selecting = false
			return
		}
		a.closePR()
		return
	case "1":
		p.tab = tabOverview
		return
	case "2":
		p.tab = tabDiff
		return
	case "3":
		p.tab = tabAgent
		return
	case "tab":
		p.tab = (p.tab + 1) % tab(len(tabNames))
		return
	case "shift+tab":
		p.tab = (p.tab + tab(len(tabNames)) - 1) % tab(len(tabNames))
		return
	case "r":
		a.loadPR(p.number)
		return
	case "o":
		a.act("open in browser", false, func(ctx context.Context) error {
			return a.deps.PRs.OpenInBrowser(ctx, p.number)
		})
		return
	}

	if p.data == nil {
		return
	}
	switch key {
	case "a":
		a.approve()
		return
	case "x":
		a.requestChanges()
		return
	case "C":
		a.prComment()
		return
	case "m":
		a.modal = a.actionsMenu()
		return
	case "A":
		a.agentKey()
		return
	}

	switch p.tab {
	case tabOverview:
		p.ovScroll = pageScroll(key, p.ovScroll)
		if key == "enter" || key == "l" {
			p.tab = tabDiff
		}
	case tabDiff:
		a.diffKey(key)
	case tabAgent:
		a.agentTabKey(key)
	}
}

// pageScroll is the overview's answer to a scrolling key, in DIPs.
func pageScroll(key string, s scroll) scroll {
	switch key {
	case "j", "down":
		s.by += 40
	case "k", "up":
		s.by -= 40
	case "ctrl+d":
		s.by += 300
	case "ctrl+u":
		s.by -= 300
	case "ctrl+f", "pgdown":
		s.by += 600
	case "ctrl+b", "pgup":
		s.by -= 600
	case "gg":
		s = scroll{to: top}
	case "G":
		s = scroll{to: bottom}
	}
	return s
}

// ---- actions ----

func (a *app) approve() {
	a.verdictEditor(pr.Approve, fmt.Sprintf("Approve #%d", a.pr.number), "Optional message. alt+enter approves.", false)
}

func (a *app) requestChanges() {
	a.verdictEditor(pr.RequestChanges, fmt.Sprintf("Request changes on #%d", a.pr.number), "Explain what needs to change.", true)
}

func (a *app) verdictEditor(decision pr.Decision, title, hint string, required bool) {
	p, viewer := a.pr.data.PR, a.viewer
	e := &editor{title: title, hint: hint, required: required}
	if a.deps.PRs.VerdictPostsAsComment(p, viewer) {
		e.note = "This is your PR, so it posts as a comment headed with the verdict."
	}
	what := strings.ToLower(title[:1]) + title[1:]
	e.submit = func(message string) (string, func(context.Context) error) {
		return what, func(ctx context.Context) error {
			_, err := a.deps.PRs.SubmitVerdict(ctx, p, viewer, decision, message)
			return err
		}
	}
	a.modal = e
}

func (a *app) prComment() {
	n := a.pr.number
	a.modal = &editor{title: fmt.Sprintf("Comment on #%d", n), hint: "A comment on the whole pull request. Markdown supported.", required: true,
		submit: func(body string) (string, func(context.Context) error) {
			return fmt.Sprintf("comment on #%d", n), func(ctx context.Context) error {
				return a.deps.PRs.PostComment(ctx, n, pr.NewComment{Body: body})
			}
		}}
}

func (a *app) confirmAct(prompt, what string, fn func(ctx context.Context) error) {
	a.modal = &confirm{prompt: prompt, onYes: func() { a.act(what, true, fn) }}
}

func (a *app) actionsMenu() *menu {
	p := a.pr
	n := p.number
	info := p.data.PR
	gc := a.deps.PRs
	items := []menuItem{
		{key: "a", label: "Approve", run: a.approve},
		{key: "x", label: "Request changes", run: a.requestChanges},
		{key: "C", label: "Add PR comment", run: a.prComment},
	}
	if info.State == "OPEN" {
		for _, mm := range []struct {
			key, label string
			method     pr.MergeMethod
		}{{"M", "Merge (merge commit)", pr.MergeCommit}, {"S", "Squash and merge", pr.Squash}, {"B", "Rebase and merge", pr.Rebase}} {
			items = append(items, menuItem{key: mm.key, label: mm.label, run: func() {
				a.confirmAct(fmt.Sprintf("%s #%d into %s?", mm.label, n, info.BaseRef), strings.ToLower(mm.label)+fmt.Sprintf(" #%d", n),
					func(ctx context.Context) error { return gc.Merge(ctx, n, mm.method) })
			}})
		}
		items = append(items, menuItem{key: "c", label: "Close PR", run: func() {
			a.confirmAct(fmt.Sprintf("Close #%d without merging?", n), fmt.Sprintf("close #%d", n),
				func(ctx context.Context) error { return gc.Close(ctx, n) })
		}})
		if info.IsDraft {
			items = append(items, menuItem{key: "R", label: "Mark ready for review", run: func() {
				a.act(fmt.Sprintf("mark #%d ready", n), true, func(ctx context.Context) error { return gc.MarkReady(ctx, n) })
			}})
		} else {
			items = append(items, menuItem{key: "D", label: "Convert to draft", run: func() {
				a.confirmAct(fmt.Sprintf("Convert #%d to draft?", n), fmt.Sprintf("convert #%d to draft", n),
					func(ctx context.Context) error { return gc.ConvertToDraft(ctx, n) })
			}})
		}
	}
	if info.State == "CLOSED" {
		items = append(items, menuItem{key: "O", label: "Reopen PR", run: func() {
			a.act(fmt.Sprintf("reopen #%d", n), true, func(ctx context.Context) error { return gc.Reopen(ctx, n) })
		}})
	}
	if a.deps.Remote != "" {
		items = append(items, menuItem{key: "k", label: "Check out branch locally", sub: info.HeadRef, run: func() {
			a.confirmAct(fmt.Sprintf("Check out the branch of #%d in %s?", n, a.deps.Cwd), fmt.Sprintf("checkout #%d", n),
				func(ctx context.Context) error { return gc.Checkout(ctx, n) })
		}})
	}
	if mine := a.myPRComments(); len(mine) > 0 {
		items = append(items, menuItem{key: "d", label: "Delete one of my PR comments", run: func() {
			a.modal = a.deleteMenu(mine)
		}})
	}
	items = append(items,
		menuItem{key: "A", label: "Run agent review", run: a.agentKey},
		menuItem{key: "o", label: "Open in browser", run: func() {
			a.act("open in browser", false, func(ctx context.Context) error { return gc.OpenInBrowser(ctx, n) })
		}},
		menuItem{key: "r", label: "Refresh", run: func() { a.loadPR(n) }},
	)
	return &menu{title: fmt.Sprintf("Actions for #%d", n), items: items}
}

// myPRComments lists the viewer's deletable comments on the whole pull request.
func (a *app) myPRComments() []pr.Comment {
	var mine []pr.Comment
	for _, c := range a.pr.data.Comments {
		if c.Anchor == nil && c.ID != 0 && a.viewer != "" && c.Author == a.viewer {
			mine = append(mine, c)
		}
	}
	return mine
}

// deleteMenu asks which of the viewer's comments to delete, then confirms.
func (a *app) deleteMenu(mine []pr.Comment) *menu {
	n := a.pr.number
	var items []menuItem
	for i, c := range mine {
		key := ""
		if i < 9 {
			key = fmt.Sprint(i + 1)
		}
		items = append(items, menuItem{key: key, label: clip(oneLine(c.Body), 60), run: func() {
			a.confirmAct("Delete this comment?\n\n"+clip(oneLine(c.Body), 60), "delete comment",
				func(ctx context.Context) error { return a.deps.PRs.DeleteComment(ctx, n, c) })
		}})
	}
	return &menu{title: "Delete which comment?", items: items}
}

// ---- text helpers ----

// oneLine flattens text for compact single-line display.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip cuts s to n runes, ending what it cut with an ellipsis.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func expandTabs(s string) string { return strings.ReplaceAll(s, "\t", "    ") }
