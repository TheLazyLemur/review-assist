package review_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/TheLazyLemur/review-assist/internal/core/diff"
	"github.com/TheLazyLemur/review-assist/internal/core/review"
)

// summariser is a backend that summarises the file its prompt names, and fails on fail.
type summariser struct {
	mu      sync.Mutex
	fail    string
	prompts map[string]string
}

func (a *summariser) Run(ctx context.Context, run review.AgentRun) error {
	_, rest, _ := strings.Cut(run.Prompt, "File: ")
	path, _, _ := strings.Cut(rest, "\n")
	a.mu.Lock()
	a.prompts[path] = run.Prompt
	a.mu.Unlock()
	if path == a.fail {
		return errors.New("529 Overloaded")
	}
	i := slices.IndexFunc(run.Tools, func(t review.Tool) bool { return t.Name == run.FinishTool })
	in, _ := json.Marshal(map[string]string{"summary": path + " now caps retries"})
	_, err := run.Tools[i].Call(ctx, in)
	return err
}

func TestFileSummariesSummariseEachFileToReadOrSkimAndSkipTheRest(t *testing.T) {
	// given
	// ... a PR of three files, a reading order that skips gen.go, and an agent that fails on b.go
	files, err := diff.Parse("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-tries := 5\n+tries := 3 // callers rely on three\n")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, changed("b.go", "gen.go")...)
	steps := []review.ReadingStep{
		{Path: "a.go", Tier: review.TierRead},
		{Path: "b.go", Tier: review.TierSkim},
		{Path: "gen.go", Tier: review.TierSkip, Reason: "generated"},
	}
	agent := &summariser{fail: "b.go", prompts: map[string]string{}}
	reviewer := review.NewService(agent, noCode{}, nil, 5, 2)

	// when
	// ... file summaries are asked for
	var (
		mu  sync.Mutex
		got = map[string]review.FileSummary{}
	)
	err = reviewer.FileSummaries(context.Background(), anyRepo, detailsOf(files), steps, func(review.Event) {}, func(s review.FileSummary) {
		mu.Lock()
		defer mu.Unlock()
		got[s.Path] = s
	})

	// then
	// ... a.go has its summary, b.go its failure, and gen.go was never given to an agent
	if err != nil {
		t.Fatal(err)
	}
	if s := got["a.go"]; s.Err != nil || s.Text != "a.go now caps retries" {
		t.Errorf("a.go: %+v", s)
	}
	if s := got["b.go"]; s.Err == nil || !strings.Contains(s.Err.Error(), "529") {
		t.Errorf("b.go: want its failure, got %+v", s)
	}
	if _, ok := agent.prompts["gen.go"]; ok || len(got) != 2 {
		t.Errorf("want only a.go and b.go summarised, got %v", got)
	}

	// ... the agent was given the file's diff, comments included
	if !strings.Contains(agent.prompts["a.go"], "tries := 3 // callers rely on three") {
		t.Errorf("a.go prompt has no diff:\n%s", agent.prompts["a.go"])
	}
}
