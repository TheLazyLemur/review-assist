package gui

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/TheLazyLemur/review-assist/internal/core/diff"
	"github.com/TheLazyLemur/review-assist/internal/core/pr"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

const (
	rowH  = 21
	charW = 7.6 // the width of one monospace cell at 12.5
)

func applyScroll(st *ui.ScrollState, s scroll) {
	switch s.to {
	case top:
		st.Y = 0
	case bottom:
		st.Y = math.MaxFloat32
	default:
		if s.by != 0 {
			st.Y = max(0, min(st.Y, st.MaxY)+s.by)
		}
	}
}

func sectionTitle(c *ui.Context, s string) {
	ui.Text(c, strings.ToUpper(s)).FontSize(12).FontWeight(600).LetterSpacing(0.8).TextColor(blue)
}

func chip(text string, fgC, bgC ui.Color) ui.Span {
	return ui.Span{Text: " " + text + " ", Font: mono, Size: 12, Color: fgC, Background: bgC}
}

// ---- overview ----

func (v *view) overview(c *ui.Context) {
	p := v.a.pr
	info := p.data.PR
	applyScroll(&v.ov, p.ovScroll)
	p.ovScroll = scroll{}
	ui.Scroll(c.Key("ov")).TrackScroll(&v.ov).Grow(1).Padding(20, 16, 40).Gap(28).Children(func() {
		ui.Row(c).Gap(14).Wrap().Children(func() {
			ui.RichText(c, ui.Span{Text: fmt.Sprintf("#%d", info.Number), Weight: 700}, ui.Span{Text: " by ", Color: muted}, ui.Span{Text: "@" + info.Author, Weight: 600, Color: authorC})
			ui.RichText(c, chip(info.BaseRef, muted, raise), ui.Span{Text: "  ←  ", Color: muted}, chip(info.HeadRef, ui.Hex("#ff9db4"), delBg))
			ui.Row(c).Gap(6).Children(func() {
				stat(c, info.Additions, info.Deletions)
				ui.Textf(c, "in %d files", info.ChangedFiles).TextColor(muted)
			})
			stateBadge(c, info.State, info.IsDraft)
			decisionBadge(c, info.ReviewDecision)
			if info.Mergeable != "" && info.State == "OPEN" {
				ui.Text(c, "mergeable: "+strings.ToLower(info.Mergeable)).FontSize(12).TextColor(muted)
			}
		})
		if len(info.Labels) > 0 {
			var spans []ui.Span
			for _, l := range info.Labels {
				spans = append(spans, chip(l, fg, raise), ui.Span{Text: " "})
			}
			ui.RichText(c, spans...)
		}
		ui.Column(c).Gap(10).Children(func() {
			sectionTitle(c, "Description")
			if strings.TrimSpace(info.Body) == "" {
				ui.Text(c, "No description.").TextColor(faint).Italic()
				return
			}
			md(c, info.Body)
		})
		if len(info.Checks) > 0 {
			ui.Column(c).Gap(6).Children(func() {
				sectionTitle(c, "Checks")
				for _, ch := range info.Checks {
					glyph, col := "•", muted
					switch ch.Result {
					case "success", "neutral", "skipped":
						glyph, col = "✓", green
					case "failure", "error", "cancelled", "timed_out", "action_required":
						glyph, col = "✗", red
					}
					ui.Row(c).Gap(10).MaxWidth(720).Children(func() {
						ui.Text(c, glyph).TextColor(col).Width(18).Bold()
						ui.Text(c, ch.Name).Font(mono).FontSize(12.5).Grow(1)
						ui.Text(c, ch.Result).FontSize(12).TextColor(faint)
					})
				}
			})
		}
		entries, onCode := conversation(p.data)
		if len(entries) > 0 {
			ui.Column(c).Gap(14).Children(func() {
				sectionTitle(c, "Conversation")
				for _, e := range entries {
					ui.Column(c).Gap(4).Children(func() {
						ui.Row(c).Gap(10).Children(func() {
							ui.Text(c, "@"+e.author).FontWeight(600).TextColor(authorC)
							ui.Text(c, e.what).TextColor(e.whatC)
							ui.Text(c, e.at.Format("2006-01-02 15:04")).FontSize(12).TextColor(faint)
						})
						md(c, e.body)
					})
				}
			})
		}
		ui.Textf(c, "%d comment(s) on code — press 2 for the diff.", onCode).TextColor(faint)
	})
}

type entry struct {
	author, what, body string
	whatC              ui.Color
	at                 time.Time
}

// conversation is the verdicts and the comments on the whole pull request,
// oldest first, and how many comments are on code.
func conversation(d *pr.Details) ([]entry, int) {
	var entries []entry
	for _, v := range d.PR.Verdicts {
		e := entry{author: v.Author, what: "approved", whatC: green, body: v.Message, at: v.At}
		if v.Decision == pr.RequestChanges {
			e.what, e.whatC = "changes requested", red
		}
		entries = append(entries, e)
	}
	onCode := 0
	for _, c := range d.Comments {
		if c.Anchor != nil {
			onCode++
			continue
		}
		entries = append(entries, entry{author: c.Author, what: "commented", whatC: muted, body: c.Body, at: c.CreatedAt})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].at.Before(entries[j].at) })
	return entries, onCode
}

// ---- diff ----

type rowKind int

const (
	rowFileComments rowKind = iota
	rowBinary
	rowHunk
	rowLine
)

type diffRow struct {
	kind rowKind
	hunk string
	line int // index into the file's lines, for a line row
}

func diffRows(f diff.File, fileComments bool) []diffRow {
	var rows []diffRow
	if fileComments {
		rows = append(rows, diffRow{kind: rowFileComments})
	}
	if f.Binary {
		rows = append(rows, diffRow{kind: rowBinary})
	}
	n := 0
	for _, h := range f.Hunks {
		rows = append(rows, diffRow{kind: rowHunk, hunk: h.Header})
		for range h.Lines {
			rows = append(rows, diffRow{kind: rowLine, line: n})
			n++
		}
	}
	return rows
}

func (v *view) diffTab(c *ui.Context) {
	a := v.a
	p := a.pr
	f, ok := p.file()
	if !ok {
		emptyState(c, "This PR has no file changes.", "")
		return
	}
	path := f.Path()
	lines, _ := fileLines(f)
	comments, fileLevel := p.commentsAt(path)
	findings := a.findingsAt(path)
	rows := diffRows(f, !p.hideComments && len(fileLevel) > 0)
	cursorRow := slices.IndexFunc(rows, func(r diffRow) bool { return r.kind == rowLine && r.line == p.cursor })
	switch {
	case v.diffAt.pr != p || v.diffAt.path != path:
		if p.cursor == 0 {
			v.diff.ScrollTo(0, ui.Start)
		} else {
			v.diff.ScrollTo(max(cursorRow, 0), ui.Center)
		}
	case v.diffAt.cursor != p.cursor && cursorRow >= 0:
		v.diff.ScrollIntoView(cursorRow)
	}
	fileMoved := v.diffAt.pr != p || v.diffAt.path != path
	v.diffAt.pr, v.diffAt.path, v.diffAt.cursor = p, path, p.cursor
	selA, selB := -1, -1
	if p.selecting {
		selA, selB = min(p.anchor, p.cursor), max(p.anchor, p.cursor)
	}

	if !p.hideSidebar {
		v.sidebar(c, fileMoved)
	}
	ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
		ui.Row(c).Gap(14).Padding(10, 16, 8).BorderWidth(0, 0, 1, 0).BorderColor(line).Children(func() {
			ui.Text(c, path).Font(mono).FontSize(13).FontWeight(600).TextColor(accentText).SingleLine()
			stat(c, f.Additions, f.Deletions)
			ui.Textf(c, "file %d/%d", slices.Index(p.fileOrder(), p.fileIdx)+1, len(p.data.Files)).FontSize(12).TextColor(faint)
			if f.OldPath != "" && f.OldPath != f.NewPath && !f.Deleted {
				ui.Text(c, "renamed from "+f.OldPath).FontSize(12).TextColor(faint).SingleLine()
			}
		})
		if s, ok := p.step(path); ok {
			ui.Row(c).Gap(10).Padding(8, 16).Background(panel).BorderWidth(0, 0, 1, 0).BorderColor(line).Children(func() {
				ui.Text(c, tierGlyph[s.Tier]+" "+string(s.Tier)).Font(mono).FontSize(12).FontWeight(600).TextColor(tierColor(s.Tier))
				ui.Text(c, s.Reason).Grow(1).Shrink(1)
			})
		}
		if p.sums != nil && p.sums.shown {
			text, kind := p.summaryOf(path)
			col := map[summaryKind]ui.Color{summaryText: fg, summaryNote: faint, summaryFailed: red, summaryPending: orange}[kind]
			ui.Column(c).Gap(4).Padding(10, 16).MaxHeight(220).Background(panel).BorderWidth(0, 0, 1, 0).BorderColor(line).Clip().Children(func() {
				ui.Text(c, "Summary").FontSize(11.5).TextColor(muted)
				ui.Text(c, text).TextColor(col).MaxWidth(720).PaddingX(12).BorderWidth(0, 0, 0, 1).BorderColor(lineStrong).LineHeight(1.5)
			})
		}
		ui.List(c.Key(path), &v.diff, len(rows), func(i int) {
			r := rows[i]
			switch r.kind {
			case rowFileComments:
				thread(c, fileLevel, "file")
			case rowBinary:
				ui.Text(c, "(binary file)").TextColor(faint).Padding(6, 16)
			case rowHunk:
				ui.Text(c, r.hunk).TextColor(blue).Opacity(0.75).Padding(6, 16, 2).SingleLine()
			case rowLine:
				l := lines[r.line]
				k := keyOf(l)
				ui.Column(c).Children(func() {
					v.codeLine(c, f, l, r.line, r.line == p.cursor, r.line >= selA && r.line <= selB, findings[k])
					if p.hideComments {
						return
					}
					if cs := comments[k]; len(cs) > 0 {
						thread(c, cs, "")
					}
					for _, x := range findings[k] {
						ui.Row(c).Gap(10).Margin(2, 16, 4, 114).Font("").FontSize(13).Cursor(ui.CursorPointer).OnClick(func() {
							p.findCursor, p.tab = max(slices.Index(a.findings(), x), 0), tabAgent
						}).Children(func() {
							ui.Text(c, "◆ agent: "+x.Severity).Font(mono).FontSize(11.5).Bold().TextColor(sevColor(x.Severity))
							ui.Text(c, x.Title).Grow(1).Shrink(1)
							ui.Text(c, x.Lens).FontSize(12).TextColor(faint)
						})
					}
				})
			}
		}).Grow(1).Padding(4, 0, 200).Font(mono).FontSize(12.5)
	})
}

var goRE = regexp.MustCompile("(//.*$)|(\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`)|\\b(package|import|func|return|if|else|for|range|type|struct|map|defer|var|const|nil|true|false|go|chan|select|case|switch|default|break|continue)\\b|\\b(string|int|bool|error)\\b|\\b(\\d+)\\b")

// highlight colours Go; other languages show plain.
func highlight(text, path string) []ui.Span {
	if !strings.HasSuffix(path, ".go") {
		return []ui.Span{{Text: text}}
	}
	var out []ui.Span
	last := 0
	for _, m := range goRE.FindAllStringSubmatchIndex(text, -1) {
		out = append(out, ui.Span{Text: text[last:m[0]]})
		sp := ui.Span{Text: text[m[0]:m[1]]}
		switch {
		case m[2] >= 0:
			sp.Color, sp.Italic = faint, true
		case m[4] >= 0:
			sp.Color = yellow
		case m[6] >= 0:
			sp.Color = keyC
		case m[8] >= 0:
			sp.Color = blue
		default:
			sp.Color = orange
		}
		out = append(out, sp)
		last = m[1]
	}
	return append(out, ui.Span{Text: text[last:]})
}

func (v *view) codeLine(c *ui.Context, f diff.File, l diff.Line, idx int, cur, sel bool, fx []review.Finding) {
	p := v.a.pr
	rowBg, noBg, noFg, sign, signC := ui.Color{}, ui.Color{}, faint, " ", faint
	switch l.Kind {
	case diff.Add:
		rowBg, noBg, noFg, sign, signC = addBg, addMark, ui.Hex("#7fd8ae"), "+", green
	case diff.Del:
		rowBg, noBg, noFg, sign, signC = delBg, delMark, ui.Hex("#ef9aae"), "-", red
	}
	if sel {
		rowBg = selectBg
	}
	if cur {
		rowBg = cursorBg
	}
	num := func(n int) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprint(n)
	}
	r := ui.Row(c).Height(rowH).AlignItems(ui.Stretch).Background(rowBg).Cursor(ui.CursorPointer).OnClick(func() { p.cursor = idx })
	r.Children(func() {
		rail := ui.Box(c).Width(4)
		if cur || sel {
			rail.Background(keyC)
		}
		for _, n := range []int{l.OldNo, l.NewNo} {
			nb := ui.Box(c).Width(46).PaddingX(8).Justify(ui.Center)
			if noBg != (ui.Color{}) {
				nb.Background(noBg)
			}
			nb.Children(func() { ui.Text(c, num(n)).TextColor(noFg).TextAlign(ui.End).FontFeatures("tnum") })
		}
		ui.Box(c).Width(18).Justify(ui.Center).Children(func() {
			if len(fx) > 0 {
				ui.Text(c, "◆").FontSize(10).TextColor(sevColor(fx[0].Severity)).TextAlign(ui.Center)
			}
		})
		ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Clip().Justify(ui.Center).Children(func() {
			spans := append([]ui.Span{{Text: sign + " ", Color: signC}}, highlight(expandTabs(l.Text), f.Path())...)
			ui.RichText(c, spans...).NoWrap().Left(-float32(p.xoff) * charW)
		})
	})
}

func thread(c *ui.Context, cs []pr.Comment, kind string) {
	ui.Column(c).Margin(4, 16, 6, 114).MaxWidth(720).Padding(10, 14).Gap(10).Radius(8).Background(panel).Border(1, line).Font("").FontSize(13).Children(func() {
		for i, cm := range cs {
			col := ui.Column(c).Gap(4)
			if i > 0 {
				col.Padding(10, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(line)
			}
			col.Children(func() {
				ui.Row(c).Gap(10).Children(func() {
					if kind != "" {
						ui.Text(c, "["+kind+"]").FontSize(12).TextColor(faint)
					}
					if cm.ReplyTo != 0 {
						ui.Text(c, "↳").TextColor(faint)
					}
					ui.Text(c, "@"+cm.Author).FontWeight(600).TextColor(authorC)
					ui.Text(c, ago(cm.CreatedAt)).FontSize(12).TextColor(faint)
				})
				md(c, cm.Body)
			})
		}
	})
}

func (v *view) sidebar(c *ui.Context, fileMoved bool) {
	a := v.a
	p := a.pr
	findingCount := map[string]int{}
	for _, f := range a.findings() {
		findingCount[f.Path]++
	}
	commentCount := map[string]int{}
	for _, cm := range p.data.Comments {
		if cm.Anchor != nil {
			commentCount[cm.Anchor.Path]++
		}
	}
	ui.Scroll(c.Key("side")).Width(300).Padding(12, 10, 12, 16).Gap(6).BorderWidth(0, 1, 0, 0).BorderColor(line).Children(func() {
		switch s := a.orderRunning(); {
		case s != "":
			ui.Text(c, "ordering "+s).Font(mono).FontSize(11.5).TextColor(orange).SingleLine()
		case p.order != nil && p.order.shown:
			t := p.tally()
			ui.Column(c).Gap(2).Padding(0, 0, 6).Font(mono).FontSize(11.5).Children(func() {
				for _, tier := range []review.Tier{review.TierRead, review.TierSkim, review.TierSkip} {
					x := t[tier]
					ui.Row(c).Gap(6).Children(func() {
						ui.Text(c, tierGlyph[tier]).TextColor(tierColor(tier)).Width(10)
						ui.Text(c, string(tier)).TextColor(faint).Width(32)
						ui.Textf(c, "%d/%d", x.seen, x.files).TextColor(faint).Width(40).FontFeatures("tnum")
						if tier != review.TierSkip {
							ui.Textf(c, "%d lines", x.lines).TextColor(faint)
						}
					})
				}
			})
		default:
			ui.Textf(c, "Files (%d)", len(p.data.Files)).FontSize(12).TextColor(muted)
		}
		for k, i := range p.fileOrder() {
			f := p.data.Files[i]
			on := i == p.fileIdx
			it := ui.Row(c.Key(f.Path())).Gap(8).Padding(5, 8).Radius(5).Font(mono).FontSize(12).Cursor(ui.CursorPointer).OnClick(func() { p.selectFile(i) })
			if on {
				it.Background(accent)
				if fileMoved {
					it.ScrollIntoView()
				}
			} else if it.Hovered() {
				it.Background(raise)
			}
			txt := fg
			if on {
				txt = onAccent
			} else if p.order != nil && p.order.shown && p.order.seen[f.Path()] {
				txt = muted
			}
			pick := func(normal ui.Color) ui.Color {
				if on {
					return onAccent
				}
				return normal
			}
			it.Children(func() {
				if s, ok := p.step(f.Path()); ok {
					ui.RichText(c, ui.Span{Text: fmt.Sprint(k + 1), Color: txt}, ui.Span{Text: " " + tierGlyph[s.Tier], Color: pick(tierColor(s.Tier))})
				}
				ui.Text(c, leftTrunc(f.Path(), 28)).TextColor(txt).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				if n := findingCount[f.Path()]; n > 0 {
					ui.Textf(c, "◆%d", n).FontSize(11).TextColor(pick(red))
				}
				if n := commentCount[f.Path()]; n > 0 {
					ui.Textf(c, "┃%d", n).FontSize(11).TextColor(pick(orange))
				}
				ui.Textf(c, "+%d", f.Additions).FontSize(11).TextColor(pick(green))
			})
		}
	})
}

// leftTrunc keeps the end of a path, where its file name is.
func leftTrunc(p string, n int) string {
	r := []rune(p)
	if len(r) <= n {
		return p
	}
	return "…" + string(r[len(r)-n+1:])
}

// ---- agent ----

func (v *view) agent(c *ui.Context) {
	a := v.a
	p := a.pr
	r := a.agentRunFor(p.number)
	if r == nil {
		v.agentIntro(c)
		return
	}
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		elapsed := time.Since(r.started)
		if r.phase != running {
			elapsed = r.ended.Sub(r.started)
		}
		ui.Row(c).Gap(14).Padding(12, 16, 0).FontSize(13).TextColor(muted).Children(func() {
			ui.RichText(c, ui.Span{Text: "level "}, ui.Span{Text: r.level.String(), Weight: 600, Color: accentText})
			ui.Text(c, "model "+a.deps.ModelName)
			ui.Text(c, elapsed.Round(time.Second).String())
		})
		if r.phase == done {
			v.findings(c, r.result)
			return
		}
		ui.Column(c).Padding(14, 16).Gap(2).Children(func() {
			for _, s := range r.agents {
				ui.Row(c).Gap(10).Padding(6, 0).Children(func() {
					switch s.state {
					case review.EventDone:
						ui.Text(c, "✓").TextColor(green).Bold().Width(18)
					case review.EventFailed:
						ui.Text(c, "✗").TextColor(red).Bold().Width(18)
					default:
						ui.Text(c, "●").TextColor(accentText).Width(18)
					}
					ui.Text(c, s.name).Width(380).SingleLine()
					ui.Textf(c, "%3d tools", s.tools).Font(mono).FontSize(11.5).TextColor(faint).Width(70)
					ui.Text(c, oneLine(s.last)).TextColor(muted).SingleLine().Grow(1).Shrink(1)
				})
			}
			if r.phase == failed {
				ui.Text(c, "review failed: "+r.err.Error()).TextColor(red).Padding(12, 0, 0)
				ui.Text(c, "press A to run again").TextColor(faint)
				return
			}
			ui.Text(c, "Agents are read-only; they only suggest. Press A to cancel.").TextColor(faint).Padding(12, 0, 0)
		})
	})
}

func (v *view) agentIntro(c *ui.Context) {
	a := v.a
	ui.Column(c).Grow(1).Padding(24, 16).Gap(12).MaxWidth(760).Children(func() {
		ui.Text(c, "Agent review").FontSize(17).FontWeight(600)
		ui.RichText(c, ui.Span{Text: "Press "}, ui.Span{Text: "A", Font: mono, Weight: 700, Color: keyC}, ui.Span{Text: " (or enter) to run a review with "}, ui.Span{Text: a.deps.ModelName, Weight: 600}, ui.Span{Text: "."})
		ui.Text(c, "Agents are read-only. They read the diff and the repository at the PR's head and base (files, grep, history) and suggest where a comment could go. They never post anything; you decide what to send.").TextColor(muted).LineHeight(1.5)
		ui.Column(c).Gap(4).Padding(8, 0, 0).Children(func() {
			for _, l := range review.Levels {
				n := l.Agents(a.pr.data.Files, false)
				ui.Row(c).Gap(12).Children(func() {
					ui.Textf(c, "%d %s", int(l), l).Font(mono).FontSize(12.5).TextColor(accentText).Width(110)
					ui.Textf(c, "%d %s", n, plural(n, "agent")).Width(80).TextColor(muted)
					ui.Text(c, levelBlurb(l)).TextColor(muted)
				})
			}
		})
	})
}

func (v *view) findings(c *ui.Context, res *review.Result) {
	a := v.a
	p := a.pr
	if res.Assessment != "" || len(res.Notes) > 0 || len(res.Failures) > 0 {
		ui.Column(c).Gap(4).Padding(10, 16, 14).BorderWidth(0, 0, 1, 0).BorderColor(line).Children(func() {
			if res.Assessment != "" {
				ui.RichText(c, ui.Span{Text: "Assessment  ", Weight: 600, Color: accentText}, ui.Span{Text: oneLine(res.Assessment)}).MaxWidth(900).LineHeight(1.5)
			}
			for _, n := range res.Notes {
				ui.Text(c, "! "+n).TextColor(orange)
			}
			for _, f := range res.Failures {
				ui.Text(c, "✗ "+oneLine(f)).TextColor(red).SingleLine()
			}
		})
	}
	if len(res.Findings) == 0 {
		ui.Text(c, "No suggestions: the agents found nothing they could back with a concrete scenario.").TextColor(green).Padding(16)
		return
	}
	x := res.Findings[min(p.findCursor, len(res.Findings)-1)]
	applyScroll(&v.detail, p.detailScroll)
	p.detailScroll = scroll{}
	ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		ui.Scroll(c.Key("flist")).Width(420).Padding(8, 10, 8, 0).BorderWidth(0, 1, 0, 0).BorderColor(line).Children(func() {
			for i, f := range res.Findings {
				cur := i == p.findCursor
				it := ui.Row(c.Key(i)).Gap(8).Padding(7, 10, 7, 0).Radius(0, 6, 6, 0).AlignItems(ui.Start).Cursor(ui.CursorPointer).OnClick(func() {
					p.findCursor, p.detailScroll = i, scroll{to: top}
				})
				if cur {
					it.Background(cursorBg)
				}
				it.Children(func() {
					rail := ui.Box(c).Width(4).Height(36)
					if cur {
						rail.Background(keyC)
					}
					ui.Text(c, "◆").FontSize(11).TextColor(sevColor(f.Severity)).Width(14)
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Text(c, f.Title).FontWeight(500).SingleLine()
						ui.Textf(c, "%s:%d", f.Path, f.Line).Font(mono).FontSize(11.5).TextColor(faint).SingleLine()
					})
				})
			}
		})
		ui.Scroll(c.Key("detail")).TrackScroll(&v.detail).Grow(1).Padding(16, 24, 40).Gap(14).Children(func() {
			ui.Text(c, x.Title).FontSize(17).FontWeight(600).MaxWidth(720)
			ui.Row(c).Gap(14).FontSize(12.5).TextColor(muted).Children(func() {
				ui.Text(c, strings.ToUpper(x.Severity)).Font(mono).Bold().TextColor(sevColor(x.Severity))
				ui.Text(c, x.Confidence+" confidence")
				if x.Lens != "" {
					ui.Text(c, x.Lens)
				}
			})
			ui.Textf(c, "%s line %d (%s)", x.Path, x.Line, strings.ToLower(string(x.Side))).Font(mono).FontSize(12).TextColor(accentText)
			if !x.Anchored {
				ui.Text(c, "not on a diff line; c drafts a file comment").FontSize(12.5).TextColor(faint).Italic()
			}
			md(c, x.Explanation)
			ui.Column(c).Gap(6).Padding(12, 14).Radius(8).Background(panel).Border(1, line).MaxWidth(760).Children(func() {
				ui.Text(c, "Suggested comment").FontSize(11.5).TextColor(muted)
				md(c, x.SuggestedComment)
			})
			ui.Text(c, "enter: go to line · c: draft this comment (you edit and post)").FontSize(12.5).TextColor(faint)
		})
	})
}
