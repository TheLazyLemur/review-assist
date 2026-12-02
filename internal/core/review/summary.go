package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/TheLazyLemur/review-assist/internal/core/pr"
)

// FileSummary is what one changed file now does differently, or why its agent
// run could not say.
type FileSummary struct {
	Path string
	Text string
	Err  error
}

// FileSummaries runs one agent per read or skim step of a reading order and
// passes each file summary to got as its run ends; got may be called from
// several goroutines at once. Skip steps are never summarised. A failed run is
// that file's Err, not an error of the whole.
func (r *Service) FileSummaries(ctx context.Context, repo pr.Repo, d *pr.Details, steps []ReadingStep, emit func(Event), got func(FileSummary)) error {
	code, err := r.code.Open(ctx, repo, d.PR)
	if err != nil {
		return err
	}
	subject := newSubject(ctx, code, d)
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(r.concurrency)
	for _, s := range steps {
		if s.Tier == TierSkip {
			continue
		}
		g.Go(func() error {
			text, err := r.summarise(gctx, subject, s.Path, emit)
			got(FileSummary{Path: s.Path, Text: text, Err: err})
			return nil
		})
	}
	return g.Wait()
}

var summaryTool = toolSpec{
	Name:        "submit_file_summary",
	Description: "Submit the file's summary and end your work.",
	Properties: map[string]any{
		"summary": map[string]any{"type": "string", "description": "2 to 5 short lines, plain text"},
	},
	Required: []string{"summary"},
}

const summarySystem = `You help a human review a pull request by saying what one changed file now does differently, so they know what to look for before they read its diff.
You are strictly read-only.

The file's diff is in the prompt. The comments in the code say what the author intended: read the ones in the diff, and with read_file the ones around it when the diff alone does not say why. Use the other tools only when the diff and its comments are not enough.

Finish by calling submit_file_summary with 2 to 5 short lines: what behaviour changed, what callers now see, and anything the comments say is intended or must hold. Do not walk the diff line by line and do not judge the change. Never answer in prose.`

func (r *Service) summarise(ctx context.Context, subject *Subject, path string, emit func(Event)) (string, error) {
	name := "File summary " + path
	patch, err := subject.renderDiff(path)
	if err != nil {
		return "", err
	}
	var (
		mu   sync.Mutex
		done string
	)
	tools := append(subject.readTools(name, emit), Tool{
		Name: summaryTool.Name, Description: summaryTool.Description, Properties: summaryTool.Properties, Required: summaryTool.Required,
		Call: func(_ context.Context, input json.RawMessage) (string, error) {
			var in struct {
				Summary string `json:"summary"`
			}
			if err := json.Unmarshal(input, &in); err != nil {
				return "", fmt.Errorf("invalid summary JSON: %v; call %s again", err, summaryTool.Name)
			}
			if strings.TrimSpace(in.Summary) == "" {
				return "", fmt.Errorf("the summary is empty; call %s again", summaryTool.Name)
			}
			mu.Lock()
			defer mu.Unlock()
			done = strings.TrimSpace(in.Summary)
			return "Summary recorded. You are done: stop now.", nil
		},
	})
	err = r.backend.Run(ctx, AgentRun{
		Name: name, System: summarySystem, Tools: tools, MaxTurns: r.maxTurns, FinishTool: summaryTool.Name,
		Prompt: fmt.Sprintf("PR: %s\n\nFile: %s\n\n%s", subject.Title, path, patch),
		Done: func() bool {
			mu.Lock()
			defer mu.Unlock()
			return done != ""
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if done != "" {
		return done, nil
	}
	if err != nil {
		return "", err
	}
	return "", errors.New("the agent finished without a summary")
}
