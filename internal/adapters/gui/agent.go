package gui

import (
	"context"
	"fmt"
	"time"

	"github.com/TheLazyLemur/review-assist/internal/core/pr"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

type agentStatus struct {
	name  string
	state review.EventKind
	tools int
	last  string
}

type agentRun struct {
	number  int
	level   review.Level
	cancel  context.CancelFunc
	agents  []*agentStatus
	started time.Time
	ended   time.Time
	phase   phase
	result  *review.Result // when done
	err     error          // when failed
}

func (a *app) agentRunFor(number int) *agentRun { return a.runs[number] }

func (a *app) runningAgents() int {
	n := 0
	for _, r := range a.runs {
		if r.phase == running {
			n++
		}
	}
	return n
}

// agentKey starts a review (level picker) or offers to cancel a running one.
func (a *app) agentKey() {
	p := a.pr
	if p == nil || p.data == nil {
		return
	}
	if r := a.agentRunFor(p.number); r != nil && r.phase == running {
		a.modal = &confirm{prompt: fmt.Sprintf("Cancel the running agent review of #%d?", p.number), onYes: func() {
			r.cancel()
			a.setStatus("cancelling agent review…", false)
		}}
		return
	}
	var items []menuItem
	for _, lvl := range review.Levels {
		// Rules-file presence is only known after fetching; count without it.
		n := lvl.Agents(p.data.Files, false)
		items = append(items, menuItem{key: fmt.Sprint(int(lvl)), label: fmt.Sprintf("%s · %d %s", lvl, n, plural(n, "agent")), sub: levelBlurb(lvl),
			run: func() { a.startAgent(lvl) }})
	}
	a.modal = &menu{title: fmt.Sprintf("Agent review level for #%d  ·  model %s", p.number, a.deps.ModelName), items: items, cursor: 1}
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func levelBlurb(l review.Level) string {
	switch l {
	case review.LevelQuick:
		return "one correctness pass"
	case review.LevelStandard:
		return "correctness, robustness, security + verifier"
	case review.LevelThorough:
		return "correctness split by files + risk lenses + verifier"
	default:
		return "widest fan-out (up to 10 specialists) + verifier"
	}
}

func (a *app) startAgent(level review.Level) {
	p := a.pr
	ctx, cancel := context.WithCancel(context.Background())
	r := &agentRun{number: p.number, level: level, cancel: cancel, started: time.Now()}
	a.runs[p.number] = r
	p.tab = tabAgent
	p.findCursor, p.detailScroll = 0, scroll{}
	a.setStatus(fmt.Sprintf("agent review (%s) of #%d started", level, p.number), false)
	reviews, repo, details := a.deps.Reviews, a.deps.PRs.Repo(), p.data
	a.spawn(func() {
		defer cancel()
		emit := func(ev review.Event) { a.post(func() { r.event(ev) }) }
		res, err := reviews.Review(ctx, repo, details, level, emit)
		a.post(func() { a.agentDone(r, res, err) })
	})
}

func (r *agentRun) event(ev review.Event) {
	var st *agentStatus
	for _, s := range r.agents {
		if s.name == ev.Agent {
			st = s
		}
	}
	if st == nil {
		st = &agentStatus{name: ev.Agent}
		r.agents = append(r.agents, st)
	}
	if ev.Kind == review.EventTool {
		st.tools++
	} else {
		st.state = ev.Kind
	}
	st.last = ev.Detail
}

// The run carries itself back, so a superseded run never touches the run
// that replaced it.
func (a *app) agentDone(r *agentRun, res review.Result, err error) {
	r.ended = time.Now()
	if err != nil {
		r.phase, r.err = failed, err
		a.setStatus(fmt.Sprintf("agent review of #%d failed: %v", r.number, err), true)
		return
	}
	r.phase, r.result = done, &res
	a.setStatus(fmt.Sprintf("agent review of #%d done: %d suggestions", r.number, len(res.Findings)), false)
}

func (a *app) agentTabKey(key string) {
	p := a.pr
	r := a.agentRunFor(p.number)
	if r == nil || r.phase != done {
		if key == "enter" && (r == nil || r.phase != running) {
			a.agentKey()
		}
		return
	}
	fs := r.result.Findings
	switch key {
	case "j", "down":
		p.findCursor = min(p.findCursor+1, max(len(fs)-1, 0))
		p.detailScroll = scroll{to: top}
	case "k", "up":
		p.findCursor = max(p.findCursor-1, 0)
		p.detailScroll = scroll{to: top}
	case "gg":
		p.findCursor, p.detailScroll = 0, scroll{to: top}
	case "G":
		p.findCursor, p.detailScroll = max(len(fs)-1, 0), scroll{to: top}
	case "ctrl+d":
		p.detailScroll.by += 100
	case "ctrl+u":
		p.detailScroll.by -= 100
	case "enter", "l":
		if len(fs) == 0 {
			return
		}
		f := fs[p.findCursor]
		if !f.Anchored {
			a.gotoFile(f.Path)
			a.setStatus("finding is not on a diff line; opened the file", true)
			return
		}
		a.gotoFinding(f)
	case "c":
		if len(fs) == 0 {
			return
		}
		a.draftFromFinding(fs[p.findCursor])
	}
}

// draftFromFinding opens the comment editor prefilled with the agent's
// suggestion. The human edits and submits; the agent never posts.
func (a *app) draftFromFinding(f review.Finding) {
	p := a.pr
	if !f.Anchored {
		// A code host rejects a line anchor off the diff; anchor to the file.
		a.anchoredEditor(&pr.Anchor{Path: f.Path}, f.Path+" (whole file; line not in diff)  · drafted from agent suggestion", "", f.SuggestedComment)
		return
	}
	label := fmt.Sprintf("%s:%d (%s)", f.Path, f.Line, f.Side)
	quote := ""
	a.gotoFinding(f)
	if l, ok := p.cursorLine(); ok {
		quote = expandTabs(l.Text)
	}
	p.tab = tabAgent
	a.anchoredEditor(&pr.Anchor{Path: f.Path, Line: f.Line, Side: f.Side}, label+"  · drafted from agent suggestion", quote, f.SuggestedComment)
}
