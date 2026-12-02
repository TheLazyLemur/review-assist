package gui

import (
	"context"
	"strings"
)

// modal is the one dialog open: an *editor, a *menu, a *confirm or a *help.
type modal interface{ isModal() }

func (*editor) isModal()  {}
func (*menu) isModal()    {}
func (*confirm) isModal() {}
func (*help) isModal()    {}

// The editor stays open while it posts and closes only on success, so a
// refused post keeps the text.
type editor struct {
	title    string
	label    string // what a comment is on, such as path:12 (head)
	quote    string // the code or the comment it answers
	hint     string
	note     string // a warning, such as that a verdict posts as a comment
	text     string
	required bool
	// submit turns the text into a label for the status line and the call
	// that posts it.
	submit  func(body string) (what string, do func(context.Context) error)
	posting bool
	armed   bool // esc pressed once over typed text
	err     string
}

// edited is the text changing, which disarms a pending esc.
func (e *editor) edited() { e.armed, e.err = false, "" }

type menu struct {
	title  string
	items  []menuItem
	cursor int
}

type menuItem struct {
	key   string
	label string
	sub   string
	run   func()
}

type confirm struct {
	prompt string
	onYes  func()
}

type help struct{ sections []helpSection }

func (a *app) modalKey(key string) {
	switch m := a.modal.(type) {
	case *editor:
		a.editorKey(m, key)
	case *menu:
		switch key {
		case "j", "down":
			m.cursor = min(m.cursor+1, len(m.items)-1)
		case "k", "up":
			m.cursor = max(m.cursor-1, 0)
		case "G":
			m.cursor = len(m.items) - 1
		case "esc", "q":
			a.modal = nil
		case "enter", "l":
			a.pick(m.items[m.cursor])
		default:
			for _, it := range m.items {
				if it.key != "" && it.key == key {
					a.pick(it)
					return
				}
			}
		}
	case *confirm:
		switch key {
		case "y", "Y":
			a.modal = nil
			m.onYes()
		case "n", "N", "esc", "q":
			a.modal = nil
		}
	case *help:
		a.modal = nil
	}
}

func (a *app) pick(it menuItem) {
	a.modal = nil
	it.run()
}

func (a *app) editorKey(e *editor, key string) {
	if e.posting {
		return
	}
	switch key {
	case "alt+enter", "ctrl+enter", "cmd+enter", "ctrl+s":
		body := strings.TrimSpace(e.text)
		if e.required && body == "" {
			e.err = "a message is required"
			return
		}
		what, do := e.submit(body)
		e.posting, e.err = true, ""
		a.busy++
		a.spawn(func() {
			err := do(context.Background())
			a.post(func() { a.editorDone(e, what, err) })
		})
	case "esc":
		if strings.TrimSpace(e.text) != "" && !e.armed {
			e.armed, e.err = true, "esc again to discard"
			return
		}
		a.modal = nil
	}
}

func (a *app) editorDone(e *editor, what string, err error) {
	a.busy--
	e.posting = false
	if err != nil {
		e.err = what + " failed: " + err.Error()
		return
	}
	if a.modal == e {
		a.modal = nil
	}
	a.setStatus(what+" ✓", false)
	a.reload()
}
