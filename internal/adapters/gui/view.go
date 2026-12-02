package gui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/TheLazyLemur/review-assist/internal/core/pr"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

// The TUI's palette (tui/styles.go), with neutrals tinted toward its purple.
var (
	bg         = ui.Hex("#15141d")
	panel      = ui.Hex("#1a1924")
	raise      = ui.Hex("#22202e")
	line       = ui.Hex("#2b2939")
	lineStrong = ui.Hex("#3b3852")
	fg         = ui.Hex("#e8e5f3")
	muted      = ui.Hex("#a39eb9")
	faint      = ui.Hex("#8a85a2")
	accent     = ui.Hex("#7d56f4")
	accentText = ui.Hex("#ac95ff")
	onAccent   = ui.Hex("#fafafa")
	keyC       = ui.Hex("#ff79c6")
	authorC    = ui.Hex("#bd93f9")
	green      = ui.Hex("#1fc98d")
	red        = ui.Hex("#ff4672")
	orange     = ui.Hex("#ffb86c")
	yellow     = ui.Hex("#f1fa8c")
	blue       = ui.Hex("#8be9fd")
	addBg      = ui.Hex("#15291e")
	addMark    = ui.Hex("#1f4330")
	delBg      = ui.Hex("#2c1620")
	delMark    = ui.Hex("#4a1e2b")
	cursorBg   = ui.Hex("#2a2840")
	selectBg   = ui.Hex("#3a3757")
	codeBg     = ui.Hex("#2a2738")
	codeFg     = ui.Hex("#ffc2e3")
)

const mono = "monospace"

func sevColor(s string) ui.Color {
	switch s {
	case "blocking":
		return red
	case "major":
		return orange
	}
	return yellow
}

func tierColor(t review.Tier) ui.Color {
	switch t {
	case review.TierRead:
		return red
	case review.TierSkim:
		return orange
	}
	return faint
}

var tierGlyph = map[review.Tier]string{review.TierRead: "●", review.TierSkim: "◐", review.TierSkip: "·"}

// ---- keys: one table from keys to the names the app handles ----

type binding struct {
	mods ui.Modifiers
	key  ui.Key
	name string
}

var bindings = func() []binding {
	var bs []binding
	letters := []ui.Key{ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG, ui.KeyH, ui.KeyI, ui.KeyJ, ui.KeyK, ui.KeyL, ui.KeyM, ui.KeyN, ui.KeyO, ui.KeyP, ui.KeyQ, ui.KeyR, ui.KeyS, ui.KeyT, ui.KeyU, ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ}
	for i, k := range letters {
		lower := string(rune('a' + i))
		bs = append(bs, binding{0, k, lower}, binding{ui.Shift, k, strings.ToUpper(lower)})
	}
	for _, k := range "dufbc" {
		bs = append(bs, binding{ui.Ctrl, letters[k-'a'], "ctrl+" + string(k)})
	}
	for i, k := range []ui.Key{ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
		bs = append(bs, binding{0, k, fmt.Sprint(i)})
	}
	return append(bs,
		binding{0, ui.KeyBracketRight, "]"}, binding{0, ui.KeyBracketLeft, "["},
		binding{ui.Shift, ui.KeyBracketRight, "}"}, binding{ui.Shift, ui.KeyBracketLeft, "{"},
		binding{0, ui.KeySlash, "/"}, binding{ui.Shift, ui.KeySlash, "?"},
		binding{0, ui.KeyEnter, "enter"}, binding{0, ui.KeyEscape, "esc"},
		binding{0, ui.KeyTab, "tab"}, binding{ui.Shift, ui.KeyTab, "shift+tab"},
		binding{0, ui.KeyUp, "up"}, binding{0, ui.KeyDown, "down"}, binding{0, ui.KeyLeft, "left"}, binding{0, ui.KeyRight, "right"},
		binding{0, ui.KeyPageDown, "pgdown"}, binding{0, ui.KeyPageUp, "pgup"},
	)
}()

// editorBindings are the keys an editor takes from its text area: the rest
// are typing.
var editorBindings = []binding{
	{ui.Alt, ui.KeyEnter, "alt+enter"}, {ui.Ctrl, ui.KeyEnter, "ctrl+enter"}, {ui.Super, ui.KeyEnter, "cmd+enter"}, {ui.Ctrl, ui.KeyS, "ctrl+s"},
}

// ---- the view ----

type view struct {
	a        *app
	dlgOpen  bool
	shown    modal // the dialog built last frame
	ov       ui.ScrollState
	detail   ui.ScrollState
	scrolled *prState // the PR ov and detail scroll
	diff     ui.ListState
	// Where the cursors were last frame: a view scrolls only to one that moved.
	listAt int
	diffAt struct {
		pr     *prState
		path   string
		cursor int
	}
}

func (v *view) build(c *ui.Context) {
	a := v.a
	if d := a.tick(time.Now()); d > 0 {
		c.After(d)
	}

	// A dialog closed by Escape or its backdrop is an esc to the app, which
	// may keep it open (the editor asks for a second esc once text is typed).
	if a.modal != nil && a.modal == v.shown && !v.dlgOpen {
		a.handle("esc")
	}
	if a.modal == nil && !a.list.filtering {
		for _, b := range bindings {
			if c.Shortcut(b.mods, b.key) {
				a.handle(b.name)
			}
		}
	}

	// A pane built anew starts at the top, so it scrolls to its cursor again.
	if a.screen != screenList {
		v.listAt = -1
	}
	if a.screen != screenPR || a.pr.tab != tabDiff {
		v.diffAt.pr = nil
	}
	if a.pr != v.scrolled {
		v.ov, v.detail, v.scrolled = ui.ScrollState{}, ui.ScrollState{}, a.pr
	}

	// Without the dark palette, widgets such as the text area draw light.
	t := *c.Theme()
	t.Dark = true
	t.Background, t.Surface, t.SurfaceHover, t.SurfacePressed = bg, panel, raise, line
	t.Border, t.Text, t.TextMuted = lineStrong, fg, muted
	t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = accent, accentText, accent, onAccent
	t.Selection, t.Focus, t.Scrollbar = selectBg, accentText, lineStrong
	c.SetTheme(&t)

	ui.Column(c).Fill().Background(bg).TextColor(fg).FontSize(13.5).Children(func() {
		v.appbar(c)
		bar := ui.Box(c).Height(2)
		if a.busy > 0 || a.orderRunning() != "" {
			bar.Background(accent)
		}
		v.subbar(c)
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			switch {
			case a.screen == screenList:
				v.list(c)
			case a.pr.data == nil && a.pr.load == failed:
				emptyState(c, "Could not load #"+fmt.Sprint(a.pr.number), a.pr.loadErr.Error())
			case a.pr.data == nil:
				emptyState(c, "Loading PR…", "")
			case a.pr.tab == tabOverview:
				v.overview(c)
			case a.pr.tab == tabDiff:
				v.diffTab(c)
			default:
				v.agent(c)
			}
		})
		v.footer(c)
	})

	if v.shown != nil && a.modal != v.shown {
		// The app closed or replaced the dialog: mygo routes the next key by
		// the last frame, so build one more before it arrives.
		c.Invalidate()
	}
	v.shown = a.modal
	if a.modal != nil {
		v.dlgOpen = true
		v.dialog(c)
	}
}

func (v *view) appbar(c *ui.Context) {
	a := v.a
	ui.Row(c).Padding(9, 16).Gap(14).Background(panel).BorderWidth(0, 0, 1, 0).BorderColor(line).Children(func() {
		ui.Text(c, "review-assist").Bold().TextColor(accentText)
		ui.Text(c, a.deps.PRs.Repo().Qualified()).Font(mono).FontSize(12.5).SingleLine()
		if a.deps.Remote != "" {
			ui.Text(c, "remote "+a.deps.Remote).FontSize(12.5).TextColor(faint)
		}
		if a.viewer != "" {
			ui.Text(c, "as @"+a.viewer).FontSize(12.5).TextColor(faint)
		}
		ui.Spacer(c)
		if n := a.runningAgents(); n > 0 {
			ui.Textf(c, "agents running: %d", n).FontSize(12.5).TextColor(orange)
		}
		if s := a.orderRunning(); s != "" {
			ui.Text(c, "reading order "+s).FontSize(12.5).TextColor(orange).SingleLine()
		}
	})
}

func tabButton(c *ui.Context, label, kbd string, on bool, extra string, extraC ui.Color, click func()) {
	t := ui.Row(c).Gap(8).Padding(4, 12).Radius(5).Cursor(ui.CursorPointer).OnClick(click)
	if on {
		t.Background(accent)
	}
	t.Children(func() {
		lc := muted
		if on {
			lc = onAccent
		}
		tx := ui.Text(c, label).TextColor(lc)
		if on {
			tx.FontWeight(600)
		}
		if kbd != "" {
			ui.Text(c, kbd).Font(mono).FontSize(11).TextColor(lc)
		}
		if extra != "" {
			if on {
				extraC = onAccent
			}
			ui.Text(c, extra).Font(mono).FontSize(11.5).FontWeight(600).TextColor(extraC)
		}
	})
}

func (v *view) subbar(c *ui.Context) {
	a := v.a
	ui.Row(c).Padding(10, 16).Gap(16).BorderWidth(0, 0, 1, 0).BorderColor(line).Children(func() {
		if a.screen == screenList {
			ui.Row(c).Gap(2).Padding(2).Radius(7).Border(1, line).Children(func() {
				for _, s := range pr.States {
					tabButton(c, string(s), "", s == a.list.state, "", orange, func() { a.setListState(s) })
				}
			})
			l := &a.list
			if l.filtering {
				ui.Row(c).Gap(6).Children(func() {
					ui.Text(c, "/").Font(mono).TextColor(keyC).Bold()
					in := ui.TextInput(c.Key("filter"), &l.filter).AutoFocus().Width(260).Font(mono).FontSize(12.5)
					if in.Changed() {
						l.apply()
					}
					if in.Submitted() {
						a.handle("enter")
					}
					if in.Shortcut(0, ui.KeyEscape) {
						a.handle("esc")
					}
				})
			} else if l.filter != "" {
				ui.Text(c, "filter: "+l.filter).Font(mono).FontSize(12.5).TextColor(muted)
			}
			return
		}
		p := a.pr
		if p.tab == tabDiff && p.order != nil {
			p.order.unseen = false
		}
		ui.Row(c).Gap(10).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Textf(c, "#%d", p.number).FontSize(15).TextColor(faint)
			if p.data != nil {
				ui.Text(c, p.data.PR.Title).FontSize(15).FontWeight(600).SingleLine()
			}
		})
		ui.Row(c).Gap(2).Padding(2).Radius(7).Border(1, line).Children(func() {
			for i, name := range tabNames {
				extra, extraC := "", orange
				switch tab(i) {
				case tabDiff:
					switch o := p.order; {
					case o == nil:
					case o.phase == running:
						extra = "…"
					case o.unseen:
						extra, extraC = "●", accentText
					}
				case tabAgent:
					switch r := a.agentRunFor(p.number); {
					case r == nil:
					case r.phase == running:
						extra = "…"
					case r.phase == failed:
						extra, extraC = "✗", red
					default:
						extra = fmt.Sprintf("◆%d", len(r.result.Findings))
					}
				}
				key := fmt.Sprint(i + 1)
				tabButton(c, name, key, p.tab == tab(i), extra, extraC, func() { a.handle(key) })
			}
		})
	})
}

func stateBadge(c *ui.Context, state string, draft bool) {
	switch {
	case draft:
		ui.Text(c, "draft").FontSize(12).TextColor(muted)
	case state == "OPEN":
		ui.Text(c, "open").FontSize(12).TextColor(green)
	case state == "MERGED":
		ui.Text(c, "merged").FontSize(12).TextColor(accentText)
	case state == "CLOSED":
		ui.Text(c, "closed").FontSize(12).TextColor(red)
	default:
		ui.Text(c, strings.ToLower(state)).FontSize(12).TextColor(muted)
	}
}

func decisionBadge(c *ui.Context, d string) {
	switch d {
	case "APPROVED":
		ui.Text(c, "✓ approved").FontSize(12).TextColor(green)
	case "CHANGES_REQUESTED":
		ui.Text(c, "✗ changes requested").FontSize(12).TextColor(red)
	case "REVIEW_REQUIRED":
		ui.Text(c, "● review required").FontSize(12).TextColor(yellow)
	}
}

func stat(c *ui.Context, add, del int) {
	ui.RichText(c, ui.Span{Text: fmt.Sprintf("+%d", add), Color: green}, ui.Span{Text: " "}, ui.Span{Text: fmt.Sprintf("−%d", del), Color: red}).Font(mono).FontSize(12).FontFeatures("tnum")
}

func (v *view) list(c *ui.Context) {
	a := v.a
	l := &a.list
	moved := l.cursor != v.listAt
	v.listAt = l.cursor
	ui.Scroll(c.Key("list")).Grow(1).Padding(8, 16).Children(func() {
		if len(l.shown) == 0 {
			msg := "No pull requests."
			if l.load == running {
				msg = "Loading pull requests…"
			}
			ui.Text(c, msg).TextColor(muted).Padding(40, 0)
			return
		}
		for i, p := range l.shown {
			cur := i == l.cursor
			r := ui.Row(c.Key(p.Number)).Gap(10).Padding(7, 10).Radius(6).Cursor(ui.CursorPointer)
			if cur {
				r.Background(cursorBg)
				if moved {
					r.ScrollIntoView()
				}
			} else if r.Hovered() {
				r.Background(panel)
			}
			r.OnClick(func() {
				if l.cursor == i {
					a.openPR(p.Number)
				} else {
					l.cursor = i
				}
			})
			r.Children(func() {
				b := ui.Box(c).Width(3).Height(18).Radius(2)
				if cur {
					b.Background(keyC)
				}
				ui.Textf(c, "#%d", p.Number).Font(mono).FontSize(12.5).TextColor(faint).Width(56)
				ui.Text(c, p.Title).FontWeight(500).SingleLine().Grow(1).Shrink(1)
				ui.Row(c).Gap(14).Children(func() {
					ui.Text(c, "@"+p.Author).FontSize(12.5).FontWeight(600).TextColor(authorC)
					stateBadge(c, p.State, p.IsDraft)
					stat(c, p.Additions, p.Deletions)
					decisionBadge(c, p.ReviewDecision)
					if a.agentRunFor(p.Number) != nil {
						ui.Text(c, "◆ agent").FontSize(12).TextColor(orange)
					}
					ui.Text(c, ago(p.UpdatedAt)).FontSize(12).TextColor(faint).Width(60).TextAlign(ui.End)
				})
			})
		}
	})
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case t.IsZero():
		return ""
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func emptyState(c *ui.Context, title, body string) {
	ui.Column(c).Grow(1).Padding(40, 16).Gap(4).Children(func() {
		ui.Text(c, title).FontWeight(600)
		if body != "" {
			ui.Text(c, body).TextColor(muted).MaxWidth(560)
		}
	})
}

// ---- markdown ----

func inline(s string, base ui.Color) []ui.Span {
	var out []ui.Span
	last := 0
	for _, m := range inlineRE.FindAllStringIndex(s, -1) {
		out = append(out, ui.Span{Text: s[last:m[0]], Color: base})
		tok := s[m[0]:m[1]]
		if tok[0] == '`' {
			out = append(out, ui.Span{Text: " " + tok[1:len(tok)-1] + " ", Font: mono, Size: 12, Color: codeFg, Background: codeBg})
		} else {
			out = append(out, ui.Span{Text: tok[2 : len(tok)-2], Weight: 700, Color: base})
		}
		last = m[1]
	}
	return append(out, ui.Span{Text: s[last:], Color: base})
}

func md(c *ui.Context, src string) {
	ui.Column(c).Gap(8).MaxWidth(720).Children(func() {
		for _, b := range parseMarkdown(src) {
			switch b.kind {
			case mdHeading:
				ui.RichText(c, inline(b.text, fg)...).FontSize(max(18-2*float32(b.level-1), 14)).FontWeight(600)
			case mdList:
				ui.Column(c).Gap(3).Children(func() {
					for _, it := range b.items {
						ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
							ui.Text(c, it.mark).TextColor(muted)
							ui.RichText(c, inline(it.text, fg)...).LineHeight(1.5).Grow(1).Shrink(1)
						})
					}
				})
			case mdCode:
				codeBlock(c, b.text)
			default:
				ui.RichText(c, inline(b.text, fg)...).LineHeight(1.5)
			}
		}
	})
}

func codeBlock(c *ui.Context, code string) {
	ui.Text(c, expandTabs(code)).Font(mono).FontSize(12.5).NoWrap().Padding(8, 10).Radius(6).Background(panel).Border(1, line).Clip()
}

// ---- footer ----

func (v *view) footer(c *ui.Context) {
	a := v.a
	ui.Column(c).Padding(7, 16).Gap(3).Background(panel).BorderWidth(1, 0, 0, 0).BorderColor(line).Children(func() {
		sc := green
		if a.status.err {
			sc = red
		}
		ui.Text(c, oneLine(a.status.text)).FontSize(12.5).TextColor(sc).MinHeight(18).SingleLine()
		ui.Row(c).Wrap().GapX(12).GapY(2).FontSize(12.5).Children(func() {
			for _, h := range a.hints() {
				fire := strings.Split(h.key, "/")[0]
				hr := ui.Row(c).Gap(5)
				if fire != "type" {
					hr.Cursor(ui.CursorPointer).OnClick(func() { a.handle(fire) })
				}
				hr.Children(func() {
					ui.Text(c, h.key).Font(mono).FontSize(12).Bold().TextColor(keyC)
					ui.Text(c, h.does).TextColor(faint)
				})
			}
		})
	})
}

// ---- dialogs ----

func (v *view) dialog(c *ui.Context) {
	a := v.a
	m := a.modal
	ui.DialogBase(c, &v.dlgOpen, func(backdrop, p ui.Element) {
		backdrop.Background(ui.RGBA(8, 7, 14, 0.62))
		width := float32(720)
		switch m.(type) {
		case *menu, *confirm:
			width = 560
		case *help:
			width = 900
		}
		p.Width(width).Padding(16, 18).Gap(10).Radius(10).Background(raise).Border(1, accent).
			Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.6)).TextColor(fg).FontSize(13.5)

		keys := bindings
		if _, ok := m.(*editor); ok {
			keys = editorBindings
		}
		for _, b := range keys {
			if b.name != "esc" && c.Shortcut(b.mods, b.key) {
				a.handle(b.name)
			}
		}
		if a.modal != m {
			return
		}

		foot := func(msg string, msgC ui.Color, pairs ...string) {
			ui.Row(c).Gap(16).Wrap().FontSize(12.5).Children(func() {
				for i := 0; i+1 < len(pairs); i += 2 {
					ui.RichText(c, ui.Span{Text: pairs[i], Font: mono, Weight: 700, Color: keyC}, ui.Span{Text: " " + pairs[i+1], Color: faint})
				}
				if msg != "" {
					ui.Text(c, msg).TextColor(msgC)
				}
			})
		}
		title := func(s string) { ui.Text(c, s).FontSize(14).FontWeight(600).TextColor(accentText) }
		switch m := m.(type) {
		case *editor:
			title(m.title)
			if m.label != "" {
				ui.Text(c, m.label).Font(mono).FontSize(12).TextColor(faint)
			}
			if m.quote != "" {
				codeBlock(c, m.quote)
			}
			if m.hint != "" {
				ui.Text(c, m.hint).FontSize(12.5).TextColor(muted)
			}
			if m.note != "" {
				ui.Text(c, m.note).FontSize(12.5).TextColor(yellow)
			}
			ta := ui.TextArea(c.Key("editor"), &m.text).AutoFocus().ReadOnly(m.posting).Placeholder("Write in Markdown…").Height(180).Font(mono).FontSize(13)
			if ta.Changed() {
				m.edited()
			}
			switch {
			case m.posting:
				foot("posting…", muted, "alt+enter", "submit", "esc", "cancel")
			default:
				foot(m.err, red, "alt+enter", "submit", "esc", "cancel")
			}
		case *menu:
			title(m.title)
			ui.Column(c).Children(func() {
				for i, it := range m.items {
					row := ui.Row(c.Key(i)).Gap(10).Padding(6, 10).Radius(6).Cursor(ui.CursorPointer).OnClick(func() { a.pick(it) })
					kc, tc, sc := keyC, fg, faint
					if i == m.cursor {
						row.Background(accent)
						kc, tc, sc = onAccent, onAccent, onAccent
					}
					row.Children(func() {
						ui.Text(c, it.key).Font(mono).FontSize(12).Bold().TextColor(kc).Width(22)
						ui.RichText(c, ui.Span{Text: it.label, Color: tc}, ui.Span{Text: "  " + it.sub, Color: sc, Size: 12})
					})
				}
			})
			foot("", faint, "j/k", "move", "enter", "select", "esc", "close")
		case *confirm:
			ui.Text(c, m.prompt).FontSize(14)
			foot("", faint, "y", "yes", "n", "no")
		case *help:
			title("Keys")
			helpColumns(c, m.sections)
			ui.Text(c, "Agents are read-only: they only suggest. Nothing is posted unless you submit it.").FontSize(12.5).TextColor(faint)
		}
	})
}

func helpColumns(c *ui.Context, secs []helpSection) {
	col := func(secs []helpSection) {
		ui.Column(c).Gap(14).Grow(1).Basis(0).Children(func() {
			for _, s := range secs {
				ui.Column(c).Gap(3).Children(func() {
					ui.Text(c, strings.ToUpper(s.title)).FontSize(11.5).FontWeight(600).LetterSpacing(0.8).TextColor(blue)
					for _, h := range s.keys {
						ui.Row(c).Gap(12).FontSize(12.5).Children(func() {
							ui.Text(c, h.key).Font(mono).FontSize(12).Bold().TextColor(keyC).Width(120)
							ui.Text(c, h.does).TextColor(muted).Grow(1).Shrink(1)
						})
					}
				})
			}
		})
	}
	// The diff's long section gets a column of its own when there is one.
	left, right := secs, []helpSection(nil)
	for i, s := range secs {
		if s.title == "Diff" {
			left, right = append(append([]helpSection{}, secs[:i]...), secs[i+1:]...), secs[i:i+1]
		}
	}
	ui.Row(c).Gap(28).AlignItems(ui.Start).Children(func() {
		col(left)
		if right != nil {
			col(right)
		}
	})
}
