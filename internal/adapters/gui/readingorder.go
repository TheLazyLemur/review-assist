package gui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/TheLazyLemur/review-assist/internal/core/diff"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

// readingOrder lives on the open PR and goes when it closes.
type readingOrder struct {
	cancel   context.CancelFunc
	started  time.Time
	phase    phase // running or done; a failed order is dropped
	progress string
	steps    []review.ReadingStep
	shown    bool
	unseen   bool            // arrived while another tab was open
	seen     map[string]bool // files opened while the order was shown
}

// fileSummaries lives on the open PR and goes when it closes.
type fileSummaries struct {
	cancel context.CancelFunc
	phase  phase // running or done; failed ones are dropped
	shown  bool
	byPath map[string]review.FileSummary
}

// readingOrderKey starts a reading order, cancels a running one, or toggles
// between it and path order without asking again.
func (a *app) readingOrderKey() {
	p := a.pr
	if o := p.order; o != nil {
		if o.phase == running {
			o.cancel()
			p.order, p.sumsNext = nil, false
			a.setStatus("reading order cancelled", false)
			return
		}
		o.shown = !o.shown
		if o.shown {
			a.setStatus("reading order (O for path order)", false)
		} else {
			a.setStatus("path order (O for the reading order)", false)
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	o := &readingOrder{cancel: cancel, started: time.Now(), seen: map[string]bool{}}
	p.order = o
	a.setStatus("reading order running… (O cancels)", false)
	reviews, repo, details := a.deps.Reviews, a.deps.PRs.Repo(), p.data
	a.spawn(func() {
		defer cancel()
		emit := func(ev review.Event) {
			if ev.Kind == review.EventTool {
				a.post(func() { o.progress = ev.Detail })
			}
		}
		res, err := reviews.ReadingOrder(ctx, repo, details, emit)
		a.post(func() { a.readingOrderDone(o, res, err) })
	})
}

// The order carries itself back, so a cancelled or replaced one is ignored.
func (a *app) readingOrderDone(o *readingOrder, res review.ReadingOrder, err error) {
	p := a.pr
	if p == nil || p.order != o {
		return
	}
	if err != nil {
		p.order, p.sumsNext = nil, false
		a.setStatus("reading order failed: "+err.Error(), true)
		return
	}
	o.phase, o.steps, o.shown = done, res.Steps, true
	o.unseen = p.tab != tabDiff
	if idx := p.fileOrder(); len(idx) > 0 {
		p.selectFile(idx[0])
	}
	status := fmt.Sprintf("reading order of %d files (O for path order)", len(o.steps))
	if len(res.Notes) > 0 {
		status += ": " + strings.Join(res.Notes, "; ")
	}
	a.setStatus(status, false)
	if p.sumsNext {
		a.startSummaries()
	}
}

// orderRunning says how long the open PR's reading order has run, and what
// it did last; empty when none runs.
func (a *app) orderRunning() string {
	if a.pr == nil || a.pr.order == nil || a.pr.order.phase != running {
		return ""
	}
	o := a.pr.order
	d := time.Since(o.started).Round(time.Second)
	s := fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
	if o.progress != "" {
		s += " · " + o.progress
	}
	return s
}

// closePR leaves the PR screen; a running reading order or file summaries
// die with the PR.
func (a *app) closePR() {
	if o := a.pr.order; o != nil && o.phase == running {
		o.cancel()
	}
	if s := a.pr.sums; s != nil && s.phase == running {
		s.cancel()
	}
	a.screen, a.pr = screenList, nil
}

// fileOrder is the indices of the PR's files in the order shown: the reading
// order when it is on, else path order. Files a push added after the order
// was made come last.
func (p *prState) fileOrder() []int {
	n := len(p.data.Files)
	if p.order == nil || !p.order.shown {
		idx := make([]int, n)
		for i := range idx {
			idx[i] = i
		}
		return idx
	}
	idx := make([]int, 0, n)
	for _, s := range p.order.steps {
		if i := slices.IndexFunc(p.data.Files, func(f diff.File) bool { return f.Path() == s.Path }); i >= 0 {
			idx = append(idx, i)
		}
	}
	for i := range n {
		if !slices.Contains(idx, i) {
			idx = append(idx, i)
		}
	}
	return idx
}

// stepFile moves dir files along the order shown.
func (p *prState) stepFile(dir int) {
	idx := p.fileOrder()
	if pos := slices.Index(idx, p.fileIdx) + dir; pos >= 0 && pos < len(idx) {
		p.selectFile(idx[pos])
	}
}

// step is the reading order's entry for path, when the order is shown.
func (p *prState) step(path string) (review.ReadingStep, bool) {
	if p.order == nil || !p.order.shown {
		return review.ReadingStep{}, false
	}
	i := slices.IndexFunc(p.order.steps, func(s review.ReadingStep) bool { return s.Path == path })
	if i < 0 {
		return review.ReadingStep{}, false
	}
	return p.order.steps[i], true
}

// tierTally is, for one tier of the order shown, the files seen of its files
// and the lines they change.
type tierTally struct{ seen, files, lines int }

func (p *prState) tally() map[review.Tier]*tierTally {
	t := map[review.Tier]*tierTally{review.TierRead: {}, review.TierSkim: {}, review.TierSkip: {}}
	for _, s := range p.order.steps {
		i := slices.IndexFunc(p.data.Files, func(f diff.File) bool { return f.Path() == s.Path })
		if i < 0 {
			continue // gone in a later push
		}
		c := t[s.Tier]
		c.files++
		c.lines += p.data.Files[i].Additions + p.data.Files[i].Deletions
		if p.order.seen[s.Path] {
			c.seen++
		}
	}
	return t
}

// summaryKey starts file summaries, cancels running ones, or hides and shows
// the summary without asking again. Summaries need a reading order, so with
// none it starts one and the summaries follow it.
func (a *app) summaryKey() {
	p := a.pr
	if s := p.sums; s != nil {
		if s.phase == running {
			s.cancel()
			p.sums = nil
			a.setStatus("file summaries cancelled", false)
			return
		}
		s.shown = !s.shown
		return
	}
	p.sumsNext = true
	switch {
	case p.order == nil:
		a.readingOrderKey()
	case p.order.phase == running:
		a.setStatus("file summaries follow the reading order", false)
	default:
		a.startSummaries()
	}
}

func (a *app) startSummaries() {
	p := a.pr
	ctx, cancel := context.WithCancel(context.Background())
	s := &fileSummaries{cancel: cancel, shown: true, byPath: map[string]review.FileSummary{}}
	p.sums, p.sumsNext = s, false
	a.setStatus("file summaries running… (S cancels)", false)
	reviews, repo, details, steps := a.deps.Reviews, a.deps.PRs.Repo(), p.data, p.order.steps
	a.spawn(func() {
		defer cancel()
		err := reviews.FileSummaries(ctx, repo, details, steps, func(review.Event) {}, func(sum review.FileSummary) {
			a.post(func() { s.byPath[sum.Path] = sum })
		})
		a.post(func() { a.fileSummariesDone(s, err) })
	})
}

func (a *app) fileSummariesDone(s *fileSummaries, err error) {
	p := a.pr
	if p == nil || p.sums != s {
		return
	}
	if err != nil {
		p.sums = nil
		a.setStatus("file summaries failed: "+err.Error(), true)
		return
	}
	s.phase = done
	a.setStatus(fmt.Sprintf("%d file summaries (S hides them)", len(s.byPath)), false)
}

// summaryOf is what the summary block above the diff of path says, and
// whether it is a note about the summary rather than the summary.
func (p *prState) summaryOf(path string) (text string, kind summaryKind) {
	i := slices.IndexFunc(p.order.steps, func(s review.ReadingStep) bool { return s.Path == path })
	sum, ok := p.sums.byPath[path]
	switch {
	case i >= 0 && p.order.steps[i].Tier == review.TierSkip:
		return "skipped: " + p.order.steps[i].Reason, summaryNote
	case ok && sum.Err != nil:
		return "summary failed: " + sum.Err.Error(), summaryFailed
	case ok:
		return sum.Text, summaryText
	case p.sums.phase == running:
		return "summarising…", summaryPending
	}
	return "no summary: the file arrived after the reading order", summaryNote
}

type summaryKind int

const (
	summaryText summaryKind = iota
	summaryNote
	summaryFailed
	summaryPending
)
