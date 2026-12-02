package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/TheLazyLemur/review-assist/internal/core/pr"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

// summariser is a backend that summarises the file its prompt names.
type summariser struct {
	mu   sync.Mutex
	runs int
}

func (a *summariser) Run(ctx context.Context, run review.AgentRun) error {
	a.mu.Lock()
	a.runs++
	a.mu.Unlock()
	_, rest, _ := strings.Cut(run.Prompt, "File: ")
	path, _, _ := strings.Cut(rest, "\n")
	i := slices.IndexFunc(run.Tools, func(t review.Tool) bool { return t.Name == run.FinishTool })
	_, err := run.Tools[i].Call(ctx, []byte(`{"summary":"`+path+` now caps retries"}`))
	return err
}

// blankCode is a repository with no commits in it.
type blankCode struct{}

func (blankCode) Open(context.Context, pr.Repo, *pr.PR) (review.Code, error) { return blankCode{}, nil }
func (blankCode) Location() string                                           { return "nowhere" }
func (blankCode) HasCommit(context.Context, string) bool                     { return false }
func (blankCode) ReadFile(context.Context, string, string) ([]byte, error) {
	return nil, errors.New("no")
}
func (blankCode) ListDir(context.Context, string, string) ([]string, error) {
	return nil, errors.New("no")
}
func (blankCode) Grep(context.Context, string, string, string, bool) ([]string, error) {
	return nil, errors.New("no")
}
func (blankCode) Log(context.Context, string, string, int) (string, error) {
	return "", errors.New("no")
}

func TestSShowsTheSummaryOfTheFileUnderTheCursorBesideTheDiff(t *testing.T) {
	// given
	// ... a PR on the Diff tab with no reading order yet, Jev judging c.go to read, a.go to skim and b.go generated
	judge := cOrder()
	m := diffTabWith(judge)
	agent := &summariser{}
	m.deps.Reviews = review.NewService(agent, blankCode{}, judge, 5, 1)

	// when
	// ... S is pressed
	press(m, "S")

	// then
	// ... the reading order ran first, and the split shows the summary of c.go, the first file to read
	view := func() string { return ansi.Strip(m.diffView(120, 30)) }
	if !strings.Contains(view(), "c.go now caps retries") {
		t.Errorf("no summary of c.go:\n%s", view())
	}

	// ... ] moves the summary along with the diff, and b.go says why it was skipped
	press(m, "]")
	if !strings.Contains(view(), "a.go now caps retries") {
		t.Errorf("no summary of a.go:\n%s", view())
	}
	press(m, "]")
	if !strings.Contains(view(), "skipped: generated") {
		t.Errorf("b.go does not say it was skipped:\n%s", view())
	}

	// ... S hides the split and shows it again without asking again, and only c.go and a.go reached an agent
	press(m, "S")
	if strings.Contains(view(), "skipped: generated") {
		t.Errorf("split still shown:\n%s", view())
	}
	press(m, "S")
	if !strings.Contains(view(), "skipped: generated") || agent.runs != 2 {
		t.Errorf("want the split back after 2 agent runs, got %d runs:\n%s", agent.runs, view())
	}
}
