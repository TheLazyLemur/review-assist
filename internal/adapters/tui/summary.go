package tui

import (
	"context"
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

const summaryWidth = 44

// fileSummaries lives on the open PR and goes when it closes.
type fileSummaries struct {
	cancel  context.CancelFunc
	ch      chan tea.Msg
	running bool
	shown   bool
	byPath  map[string]review.FileSummary
}

// The messages carry their summaries, so cancelled ones are ignored.
type fileSummaryMsg struct {
	sums *fileSummaries
	sum  review.FileSummary
}

type fileSummariesDoneMsg struct {
	sums *fileSummaries
	err  error
}

// summaryKey starts file summaries, cancels running ones, or hides and shows
// the split without asking again. Summaries need a reading order, so with none
// it starts one and the summaries follow it.
func (m *Model) summaryKey() tea.Cmd {
	p := m.pr
	if s := p.sums; s != nil {
		if s.running {
			s.cancel()
			p.sums = nil
			p.rows = nil
			return m.setStatus("file summaries cancelled", false)
		}
		s.shown = !s.shown
		p.rows = nil
		return nil
	}
	p.sumsNext = true
	switch {
	case p.order == nil:
		return m.readingOrderKey()
	case p.order.running:
		return m.setStatus("file summaries follow the reading order", false)
	}
	return m.startSummaries()
}

func (m *Model) startSummaries() tea.Cmd {
	p := m.pr
	ctx, cancel := context.WithCancel(context.Background())
	s := &fileSummaries{cancel: cancel, ch: make(chan tea.Msg, 64), running: true, shown: true, byPath: map[string]review.FileSummary{}}
	p.sums, p.sumsNext, p.rows = s, false, nil
	reviews, repo, details, steps := m.deps.Reviews, m.deps.PRs.Repo(), p.data, p.order.steps
	go func() {
		defer close(s.ch)
		defer cancel()
		err := reviews.FileSummaries(ctx, repo, details, steps, func(review.Event) {}, func(sum review.FileSummary) {
			s.ch <- fileSummaryMsg{s, sum}
		})
		s.ch <- fileSummariesDoneMsg{s, err}
	}()
	return tea.Batch(waitAgent(s.ch), m.setStatus("file summaries running… (S cancels)", false))
}

func (m *Model) fileSummariesDone(msg fileSummariesDoneMsg) tea.Cmd {
	p := m.pr
	if p == nil || p.sums != msg.sums {
		return nil
	}
	if msg.err != nil {
		p.sums, p.rows = nil, nil
		return m.setStatus("file summaries failed: "+msg.err.Error(), true)
	}
	msg.sums.running = false
	return m.setStatus(fmt.Sprintf("%d file summaries (S hides them)", len(msg.sums.byPath)), false)
}

func (p *prModel) summariesShown() bool { return p.sums != nil && p.sums.shown }

// summaryPane is the split beside the diff: the summary of the file shown.
func (m *Model) summaryPane(path string) string {
	p := m.pr
	w := summaryWidth - 2 // the border and the padding
	body := faintStyle.Render("no summary: the file arrived after the reading order")
	i := slices.IndexFunc(p.order.steps, func(s review.ReadingStep) bool { return s.Path == path })
	sum, ok := p.sums.byPath[path]
	switch {
	case i >= 0 && p.order.steps[i].Tier == review.TierSkip:
		body = faintStyle.Render("skipped: " + p.order.steps[i].Reason)
	case ok && sum.Err != nil:
		body = errStyle.Render("summary failed: " + sum.Err.Error())
	case ok:
		body = sum.Text
	case p.sums.running:
		body = lipgloss.NewStyle().Foreground(orange).Render(m.spinner.View() + "summarising…")
	}
	return lipgloss.NewStyle().Width(w).Render(faintStyle.Render("Summary") + "\n\n" + body)
}
