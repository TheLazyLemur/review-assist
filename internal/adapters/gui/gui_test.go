package gui

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/TheLazyLemur/review-assist/internal/core/diff"
	"github.com/TheLazyLemur/review-assist/internal/core/pr"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

const prDiff = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,3 +1,3 @@
 package a
-const retries = 5
+const retries = 3
 func f() {}
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -1,2 +1,3 @@
 package b
+var limit = retries
 func g() {}
`

// fakeHost is a code host of two pull requests, #7 with a diff of a.go and
// b.go, that records what is sent to it.
type fakeHost struct {
	viewer   string
	body     string
	failPost error

	posted   []pr.NewComment
	verdicts []pr.Decision
	merged   []pr.MergeMethod
}

func (h *fakeHost) List(context.Context, pr.State) ([]pr.Summary, error) {
	return []pr.Summary{
		{Number: 8, Title: "Log retries", Author: "bob", State: "OPEN"},
		{Number: 7, Title: "Cap retries", Author: "alice", State: "OPEN"},
	}, nil
}

func (h *fakeHost) Get(_ context.Context, n int) (*pr.PR, error) {
	title := map[int]string{7: "Cap retries", 8: "Log retries"}[n]
	return &pr.PR{Summary: pr.Summary{Number: n, Title: title, Author: "alice", State: "OPEN", BaseRef: "main", HeadRef: "cap"},
		Body: h.body, HeadSHA: "h1", BaseSHA: "b1"}, nil
}

func (h *fakeHost) Diff(context.Context, int) (string, error)            { return prDiff, nil }
func (h *fakeHost) Comments(context.Context, int) ([]pr.Comment, error)  { return nil, nil }
func (h *fakeHost) Viewer(context.Context) (string, error)               { return h.viewer, nil }
func (h *fakeHost) AcceptsVerdictFromAuthor() bool                       { return false }
func (h *fakeHost) Reply(context.Context, int, pr.Comment, string) error { return nil }
func (h *fakeHost) DeleteComment(context.Context, int, pr.Comment) error { return nil }
func (h *fakeHost) Close(context.Context, int) error                     { return nil }
func (h *fakeHost) Reopen(context.Context, int) error                    { return nil }
func (h *fakeHost) MarkReady(context.Context, int) error                 { return nil }
func (h *fakeHost) ConvertToDraft(context.Context, int) error            { return nil }
func (h *fakeHost) Checkout(context.Context, int) error                  { return nil }
func (h *fakeHost) OpenInBrowser(context.Context, int) error             { return nil }
func (h *fakeHost) Merge(_ context.Context, _ int, m pr.MergeMethod) error {
	h.merged = append(h.merged, m)
	return nil
}

func (h *fakeHost) SubmitVerdict(_ context.Context, _ int, d pr.Decision, _ string) error {
	h.verdicts = append(h.verdicts, d)
	return nil
}

func (h *fakeHost) PostComment(_ context.Context, _ int, c pr.NewComment) error {
	h.posted = append(h.posted, c)
	return h.failPost
}

// finder is a backend whose every agent reports one finding on b.go line 2.
type finder struct{}

func (finder) Run(ctx context.Context, run review.AgentRun) error {
	i := slices.IndexFunc(run.Tools, func(t review.Tool) bool { return t.Name == run.FinishTool })
	_, err := run.Tools[i].Call(ctx, json.RawMessage(`{"findings":[{"path":"b.go","line":2,"side":"head","severity":"major","confidence":"high",
		"title":"limit reads the old retries","explanation":"limit is set before retries changes.","suggested_comment":"Read retries after it is set?"}]}`))
	return err
}

// tableJudge judges each file from a table.
type tableJudge map[string]review.FileJudgement

func (j tableJudge) JudgeFile(_ context.Context, _, _ string, f diff.File) (review.FileJudgement, error) {
	return j[f.Path()], nil
}

// noCode is a repository where no commit could be fetched.
type noCode struct{}

func (noCode) Open(context.Context, pr.Repo, *pr.PR) (review.Code, error) { return noCode{}, nil }
func (noCode) Location() string                                           { return "nowhere" }
func (noCode) HasCommit(context.Context, string) bool                     { return false }
func (noCode) ReadFile(context.Context, string, string) ([]byte, error)   { return nil, errors.New("no") }
func (noCode) ListDir(context.Context, string, string) ([]string, error) {
	return nil, errors.New("no")
}
func (noCode) Grep(context.Context, string, string, string, bool) ([]string, error) {
	return nil, errors.New("no")
}
func (noCode) Log(context.Context, string, string, int) (string, error) { return "", errors.New("no") }

// testWindow is the app in a window without one. Background work runs in
// place, and what it posts back waits for the key to end, then lands with a
// frame, as Window.Update delivers it. What those posts start lands after
// the next key, as a reload slower than the user does.
type testWindow struct {
	*ui.Tester
	t      *testing.T
	posted []func()
}

// window opens the app over host, at PR openPR when it is not 0.
func window(t *testing.T, host *fakeHost, judge review.Judge, openPR int) *testWindow {
	t.Helper()
	repo := pr.Repo{Platform: pr.GitHub, Hostname: "github.com", Owner: "o", Name: "r"}
	deps := Deps{PRs: pr.NewService(host, repo), Reviews: review.NewService(finder{}, noCode{}, judge, 5, 1), ModelName: "test-model", OpenPR: openPR}
	w := &testWindow{t: t}
	a := newApp(deps, func(f func()) { f() }, func(f func()) { w.posted = append(w.posted, f) }, func() {})
	a.start()
	w.Tester = ui.NewTester((&view{a: a}).build, 1400, 860)
	w.deliver()
	return w
}

func (w *testWindow) deliver() {
	batch := w.posted
	w.posted = nil
	for _, f := range batch {
		f()
		w.Frame()
	}
}

// press presses keys by the names the app handles, through the binding tables.
func (w *testWindow) press(names ...string) {
	w.t.Helper()
	all := append(slices.Clone(bindings), editorBindings...)
	for _, name := range names {
		i := slices.IndexFunc(all, func(b binding) bool { return b.name == name })
		if i < 0 {
			w.t.Fatalf("no key is bound to %q", name)
		}
		w.Key(all[i].mods, all[i].key)
		w.deliver()
	}
}

func (w *testWindow) want(s string) {
	w.t.Helper()
	if !w.HasText(s) {
		w.t.Errorf("no %q among %q", s, w.Texts())
	}
}

func TestEnterOpensThePullRequestUnderTheCursor(t *testing.T) {
	// given
	// ... the list of a host's pull requests, #8 first
	w := window(t, &fakeHost{body: "Retries were unbounded."}, nil, 0)
	w.want("Log retries")

	// when
	// ... j moves to #7 and enter opens it
	w.press("j", "enter")

	// then
	// ... the overview of #7 shows its description
	w.want("Cap retries")
	w.want("Retries were unbounded.")
}

func TestOverviewKeepsTheLinesOfAFencedCodeBlock(t *testing.T) {
	// given
	// ... a description with a heading and a fenced code block holding a blank line
	host := &fakeHost{body: "## Testing\n\n```sh\ngo test ./...\n\ngo vet ./...\n```"}

	// when
	// ... the PR opens on its overview
	w := window(t, host, nil, 7)

	// then
	// ... the heading shows without its marks, and the code block keeps its lines
	w.want("Testing")
	if w.HasText("## Testing") {
		t.Errorf("heading shows its marks: %q", w.Texts())
	}
	w.want("go test ./...\n\ngo vet ./...")
}

func TestBracketsWalkTheFilesAndNJumpsToTheFinding(t *testing.T) {
	// given
	// ... #7 open with an agent review done, its finding on b.go line 2, and the Diff tab on a.go
	w := window(t, &fakeHost{}, nil, 7)
	w.press("A", "1", "2")
	w.want("file 1/2")

	// when
	// ... ] moves on a file
	w.press("]")

	// then
	// ... the diff shows the second file
	w.want("file 2/2")

	// ... and from the first file, n lands on the finding's line, where c comments
	w.press("[", "n", "c")
	w.want("b.go:2 (head)")
}

func TestCPostsALineCommentAnchoredToTheLineUnderTheCursor(t *testing.T) {
	// given
	// ... #7 on the Diff tab, the cursor moved onto the removed line 2 of a.go
	host := &fakeHost{}
	w := window(t, host, nil, 7)
	w.press("2", "j")

	// when
	// ... c opens the editor, and a comment is typed and submitted
	w.press("c")
	w.Type("why 5?")
	w.press("alt+enter")

	// then
	// ... the host got it on the base side of line 2, against the head commit shown
	want := []pr.NewComment{{Body: "why 5?", Anchor: &pr.Anchor{Path: "a.go", Line: 2, Side: diff.Base}, HeadSHA: "h1"}}
	if !reflect.DeepEqual(host.posted, want) {
		t.Errorf("posted %+v, want %+v", host.posted, want)
	}
	w.want("comment on a.go:2 (base) ✓")

	// ... and the editor closed, so the next key reaches the diff
	w.press("]")
	w.want("file 2/2")
}

func TestAVerdictOnYourOwnGitHubPRPostsAComment(t *testing.T) {
	// given
	// ... #7 opened by alice, who is the viewer, on GitHub
	host := &fakeHost{viewer: "alice"}
	w := window(t, host, nil, 7)

	// when
	// ... a approves with a message
	w.press("a")
	w.want("This is your PR, so it posts as a comment headed with the verdict.")
	w.Type("ship it")
	w.press("alt+enter")

	// then
	// ... a comment headed with the verdict was posted, and no verdict
	if len(host.posted) != 1 || host.posted[0].Body != "**Approved:**\n\nship it" || len(host.verdicts) != 0 {
		t.Errorf("posted %+v, verdicts %v", host.posted, host.verdicts)
	}
}

func TestAnAgentReviewShowsItsFindingsAndEnterGoesToTheLine(t *testing.T) {
	// given
	// ... #7 open
	w := window(t, &fakeHost{}, nil, 7)

	// when
	// ... A asks for a level and 1 runs a quick review
	w.press("A")
	w.want("one correctness pass")
	w.press("1")

	// then
	// ... the Agent tab shows the finding and its explanation
	w.want("limit reads the old retries")
	w.want("limit is set before retries changes.")

	// ... enter opens the diff at its line, where c comments on it
	w.press("enter", "c")
	w.want("b.go:2 (head)")
}

func TestOShowsTheReadingOrder(t *testing.T) {
	// given
	// ... #7 on the Diff tab, with Jev judging b.go a central behaviour change and a.go a test
	judge := tableJudge{"a.go": {Kind: review.KindTest, Central: 0.9}, "b.go": {Kind: review.KindBehaviour, Central: 0.9, Described: 0.9}}
	w := window(t, &fakeHost{}, judge, 7)
	w.press("2")

	// when
	// ... O is pressed
	w.press("O")

	// then
	// ... b.go comes first in the file list and opens with its reason above it
	b, _ := w.Find("b.go")
	a, _ := w.Find("a.go")
	if b.Y >= a.Y {
		t.Errorf("b.go at %v is not above a.go at %v", b, a)
	}
	w.want("behaviour change · central to the PR")
}

func TestAFailedPostKeepsTheEditorAndTheText(t *testing.T) {
	// given
	// ... #7 open, on a host that refuses every comment
	host := &fakeHost{failPost: errors.New("Can not comment on this pull request")}
	w := window(t, host, nil, 7)

	// when
	// ... a PR comment is written and submitted, then submitted again
	w.press("C")
	w.Type("looks good")
	w.press("alt+enter", "alt+enter")

	// then
	// ... the editor stays open with the host's reason, and kept the text for the second try
	w.want("Comment on #7")
	w.want("comment on #7 failed: Can not comment on this pull request")
	if len(host.posted) != 2 || host.posted[1].Body != "looks good" {
		t.Errorf("posted %+v", host.posted)
	}
}

func TestEscOverTypedTextAsksAgainBeforeDiscarding(t *testing.T) {
	// given
	// ... a PR comment editor with text typed
	w := window(t, &fakeHost{}, nil, 7)
	w.press("C")
	w.Type("draft")

	// when
	// ... Escape is pressed, which closes a dialog of its own accord
	w.Key(0, ui.KeyEscape)

	// then
	// ... the editor stays and asks for another
	w.want("esc again to discard")

	// ... and a second one discards it
	w.Key(0, ui.KeyEscape)
	if w.HasText("Comment on #7") {
		t.Errorf("the editor is still open: %q", w.Texts())
	}
}

func TestSquashFromTheActionsMenuAsksThenMerges(t *testing.T) {
	// given
	// ... #7 open, and the actions menu
	host := &fakeHost{}
	w := window(t, host, nil, 7)
	w.press("m")

	// when
	// ... S picks squash and y confirms it
	w.press("S")
	w.want("Squash and merge #7 into main?")
	w.press("y")

	// then
	// ... the host squashed
	if !reflect.DeepEqual(host.merged, []pr.MergeMethod{pr.Squash}) {
		t.Errorf("merged %v", host.merged)
	}
}

func TestSlashFiltersTheListAndEnterKeepsTheFilter(t *testing.T) {
	// given
	// ... the list of #8 and #7
	w := window(t, &fakeHost{}, nil, 0)

	// when
	// ... / starts a filter, "cap" is typed and enter keeps it
	w.press("/")
	w.Type("cap")
	w.press("enter")

	// then
	// ... only #7 shows, and the next enter opens it
	if w.HasText("Log retries") {
		t.Errorf("#8 still shows: %q", w.Texts())
	}
	w.press("enter")
	w.want("No description.")
}
