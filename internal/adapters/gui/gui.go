// Package gui is the native desktop front end: the TUI's screens, keys and
// flows in a MyGo window, on the same core services.
package gui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/TheLazyLemur/review-assist/internal/core/pr"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

type Deps struct {
	PRs       *pr.Service
	Reviews   *review.Service
	ModelName string // shown to the user; the model itself is behind Reviews
	Cwd       string
	// Remote is the git remote the repository was taken from; "" when the
	// cwd is not a clone of it, which also hides checkout.
	Remote string
	OpenPR int // open this PR directly; 0 starts on the list
}

// Run opens the window and returns once the app quits. It must be called on
// the main goroutine.
func Run(deps Deps) error {
	var win *mygo.Window
	a := newApp(deps, func(f func()) { go f() }, func(f func()) { win.Update(f) }, mygo.App.Quit)
	v := &view{a: a}
	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{Title: "review-assist", Width: 1400, Height: 860, Content: ui.View(v.build)})
		a.start()
	})
	return mygo.App.Run()
}
