package gui

import (
	"context"
	"fmt"
	"slices"

	"github.com/TheLazyLemur/review-assist/internal/core/diff"
	"github.com/TheLazyLemur/review-assist/internal/core/pr"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

// diffPage is how many lines ctrl+f and ctrl+b move in the diff.
const diffPage = 30

// lineKey is where a comment or finding anchors: a side and a line number.
type lineKey struct {
	side diff.Side
	line int
}

func keyOf(l diff.Line) lineKey {
	s, n := l.Target()
	return lineKey{s, n}
}

// fileLines is a file's diff lines in order, and the index each hunk starts at.
func fileLines(f diff.File) (lines []diff.Line, hunkStarts []int) {
	for _, h := range f.Hunks {
		hunkStarts = append(hunkStarts, len(lines))
		lines = append(lines, h.Lines...)
	}
	return lines, hunkStarts
}

func (p *prState) file() (diff.File, bool) {
	if p.data == nil || p.fileIdx < 0 || p.fileIdx >= len(p.data.Files) {
		return diff.File{}, false
	}
	return p.data.Files[p.fileIdx], true
}

func (p *prState) lines() []diff.Line {
	f, ok := p.file()
	if !ok {
		return nil
	}
	lines, _ := fileLines(f)
	return lines
}

func (p *prState) cursorLine() (diff.Line, bool) {
	lines := p.lines()
	if p.cursor < 0 || p.cursor >= len(lines) {
		return diff.Line{}, false
	}
	return lines[p.cursor], true
}

func (p *prState) moveLines(n int) {
	p.cursor = max(min(p.cursor+n, len(p.lines())-1), 0)
}

func (p *prState) selectFile(i int) {
	if p.data == nil || i < 0 || i >= len(p.data.Files) {
		return
	}
	p.fileIdx, p.cursor, p.xoff = i, 0, 0
	p.selecting = false
	if p.order != nil && p.order.shown {
		p.order.seen[p.data.Files[i].Path()] = true
	}
}

// jumpHunk moves to the first line of the next hunk, or of the one before
// the hunk the cursor is in.
func (p *prState) jumpHunk(dir int) {
	f, ok := p.file()
	if !ok {
		return
	}
	_, starts := fileLines(f)
	cur := -1 // the hunk the cursor is in
	for i, s := range starts {
		if s <= p.cursor {
			cur = i
		}
	}
	switch {
	case dir > 0 && cur+1 < len(starts):
		p.cursor = starts[cur+1]
	case dir < 0 && cur > 0:
		p.cursor = starts[cur-1]
	}
}

// commentsAt groups a file's comments by line, plus those about the whole file.
func (p *prState) commentsAt(path string) (map[lineKey][]pr.Comment, []pr.Comment) {
	byLine := map[lineKey][]pr.Comment{}
	var fileLevel []pr.Comment
	for _, c := range p.data.Comments {
		if c.Anchor == nil || c.Anchor.Path != path {
			continue
		}
		if c.Anchor.Line == 0 {
			fileLevel = append(fileLevel, c)
			continue
		}
		k := lineKey{c.Anchor.Side, c.Anchor.Line}
		byLine[k] = append(byLine[k], c)
	}
	return byLine, fileLevel
}

func (a *app) findingsAt(path string) map[lineKey][]review.Finding {
	out := map[lineKey][]review.Finding{}
	for _, f := range a.findings() {
		if f.Path == path && f.Anchored {
			k := lineKey{f.Side, f.Line}
			out[k] = append(out[k], f)
		}
	}
	return out
}

// findings are the open PR's agent findings, once its review is done.
func (a *app) findings() []review.Finding {
	if r := a.agentRunFor(a.pr.number); r != nil && r.phase == done {
		return r.result.Findings
	}
	return nil
}

func (a *app) diffKey(key string) {
	p := a.pr
	switch key {
	case "j", "down":
		p.moveLines(1)
	case "k", "up":
		p.moveLines(-1)
	case "ctrl+d":
		p.moveLines(diffPage / 2)
	case "ctrl+u":
		p.moveLines(-diffPage / 2)
	case "ctrl+f", "pgdown":
		p.moveLines(diffPage)
	case "ctrl+b", "pgup":
		p.moveLines(-diffPage)
	case "gg":
		p.cursor = 0
	case "G":
		p.cursor = max(len(p.lines())-1, 0)
	case "]", "J":
		p.stepFile(1)
	case "[", "K":
		p.stepFile(-1)
	case "O":
		a.readingOrderKey()
	case "S":
		a.summaryKey()
	case "}":
		p.jumpHunk(1)
	case "{":
		p.jumpHunk(-1)
	case "h", "left":
		p.xoff = max(p.xoff-8, 0)
	case "l", "right":
		p.xoff += 8
	case "0":
		p.xoff = 0
	case "f":
		p.hideSidebar = !p.hideSidebar
	case "t":
		p.hideComments = !p.hideComments
	case "v", "V":
		if p.selecting {
			p.selecting = false
		} else {
			p.selecting, p.anchor = true, p.cursor
		}
	case "c":
		a.lineComment()
	case "F":
		a.fileComment()
	case "R":
		a.replyOnLine()
	case "D":
		a.deleteOnLine()
	case "n":
		a.jumpFinding(1)
	case "N":
		a.jumpFinding(-1)
	}
}

func (a *app) lineComment() {
	p := a.pr
	f, ok := p.file()
	if !ok {
		return
	}
	line, ok := p.cursorLine()
	if !ok {
		a.setStatus("move the cursor onto a diff line", true)
		return
	}
	anchor := &pr.Anchor{Path: f.Path()}
	side, n := line.Target()
	anchor.Side, anchor.Line = side, n
	label := fmt.Sprintf("%s:%d (%s)", f.Path(), n, side)
	quote := expandTabs(line.Text)
	if p.selecting {
		lines := p.lines()
		first, last := lines[min(p.anchor, p.cursor)], lines[max(p.anchor, p.cursor)]
		ss, sn := first.Target()
		es, en := last.Target()
		anchor.Side, anchor.Line = es, en
		if ss != es || sn != en {
			anchor.StartSide, anchor.StartLine = ss, sn
			label = fmt.Sprintf("%s:%d-%d", f.Path(), sn, en)
			quote = expandTabs(first.Text) + "\n…\n" + expandTabs(last.Text)
		}
		p.selecting = false
	}
	a.anchoredEditor(anchor, label, quote, "")
}

func (a *app) anchoredEditor(anchor *pr.Anchor, label, quote, initial string) {
	n, head := a.pr.number, a.pr.data.PR.HeadSHA
	a.modal = &editor{title: "Comment", label: label, quote: quote, text: initial, required: true,
		submit: func(body string) (string, func(context.Context) error) {
			return "comment on " + label, func(ctx context.Context) error {
				return a.deps.PRs.PostComment(ctx, n, pr.NewComment{Body: body, Anchor: anchor, HeadSHA: head})
			}
		}}
}

func (a *app) fileComment() {
	f, ok := a.pr.file()
	if !ok {
		return
	}
	a.anchoredEditor(&pr.Anchor{Path: f.Path()}, f.Path()+" (whole file)", "", "")
}

func (a *app) threadOnLine() []pr.Comment {
	p := a.pr
	f, ok := p.file()
	line, ok2 := p.cursorLine()
	if !ok || !ok2 {
		return nil
	}
	byLine, _ := p.commentsAt(f.Path())
	return byLine[keyOf(line)]
}

func (a *app) replyOnLine() {
	thread := a.threadOnLine()
	if len(thread) == 0 {
		a.setStatus("no comment thread on this line", true)
		return
	}
	last := thread[len(thread)-1]
	n := a.pr.number
	a.modal = &editor{title: "Reply", label: "@" + last.Author, quote: last.Body, required: true,
		submit: func(body string) (string, func(context.Context) error) {
			return "reply", func(ctx context.Context) error { return a.deps.PRs.Reply(ctx, n, last, body) }
		}}
}

func (a *app) deleteOnLine() {
	var mine []pr.Comment
	for _, c := range a.threadOnLine() {
		if a.viewer != "" && c.Author == a.viewer {
			mine = append(mine, c)
		}
	}
	if len(mine) == 0 {
		a.setStatus("none of your comments on this line", true)
		return
	}
	a.modal = a.deleteMenu(mine)
}

// jumpFinding moves to the next or previous anchored agent finding across files.
func (a *app) jumpFinding(dir int) {
	fs := a.findings()
	if len(fs) == 0 {
		a.setStatus("no agent findings (press A to run a review)", true)
		return
	}
	p := a.pr
	cur := -1
	for i, f := range fs {
		if f.Anchored && p.isAt(f) {
			cur = i
			break
		}
	}
	for step := 1; step <= len(fs); step++ {
		i := ((cur+dir*step)%len(fs) + len(fs)) % len(fs)
		if cur == -1 && dir < 0 {
			i = len(fs) - step
		}
		if fs[i].Anchored {
			p.findCursor = i
			a.gotoFinding(fs[i])
			return
		}
	}
	a.setStatus("no findings anchored to the diff", true)
}

func (p *prState) isAt(f review.Finding) bool {
	file, ok := p.file()
	line, ok2 := p.cursorLine()
	return ok && ok2 && file.Path() == f.Path && keyOf(line) == lineKey{f.Side, f.Line}
}

func (a *app) gotoFinding(f review.Finding) {
	p := a.pr
	p.tab = tabDiff
	if i := slices.IndexFunc(p.data.Files, func(x diff.File) bool { return x.Path() == f.Path }); i >= 0 && i != p.fileIdx {
		p.selectFile(i)
	}
	for i, l := range p.lines() {
		if keyOf(l) == (lineKey{f.Side, f.Line}) {
			p.cursor = i
			return
		}
	}
}

func (a *app) gotoFile(path string) {
	p := a.pr
	for i, f := range p.data.Files {
		if f.Path() == path {
			p.tab = tabDiff
			p.selectFile(i)
			return
		}
	}
}
