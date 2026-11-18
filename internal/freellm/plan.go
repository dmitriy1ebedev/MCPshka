package freellm

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"mcpshka/internal/issues"
	"mcpshka/internal/llmgateway"
)

func projectRoot(project string) (string, string) {
	if project == "" {
		project = "mcpshka"
	}
	for _, name := range []string{"mcpshka", "lane", "diag"} {
		root := "/root/repos/" + name
		if strings.EqualFold(project, name) || project == root {
			return name, root
		}
	}
	return "", ""
}

func prioritize(cards []issues.Summary) {
	counts := map[string]int{}
	for _, card := range cards {
		counts[strings.ToLower(card.Title)]++
	}
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].Priority != cards[j].Priority {
			return cards[i].Priority < cards[j].Priority
		}
		return counts[strings.ToLower(cards[i].Title)] > counts[strings.ToLower(cards[j].Title)]
	})
}

func (c *Conveyor) plan(ctx context.Context, f Fix, card issues.Issue, paths []string) ([][]string, error) {
	if len(paths) == 0 {
		var found struct{ Matches []struct{ Path string } }
		if err := c.call(ctx, "fs_find", map[string]any{"path": f.Root, "mode": "name", "pattern": ".", "regex": true, "max_results": 200}, &found); err != nil {
			return nil, err
		}
		for _, match := range found.Matches {
			p, err := filepath.Rel(f.Root, match.Path)
			if err == nil && safeFixPath(p) {
				paths = append(paths, p)
			}
		}
	}
	request, _ := json.Marshal(map[string]any{"request": "plan repository patch steps; return steps with paths only", "card": card.Title + "\n" + card.Body, "available_paths": paths})
	result, err := c.Compare(ctx, llmgateway.Redact(string(request)).Text)
	if err != nil {
		return nil, err
	}
	for _, reply := range result.Replies {
		var plan struct{ Steps []struct{ Paths []string } }
		if json.Unmarshal([]byte(reply.Text), &plan) != nil || len(plan.Steps) == 0 || len(plan.Steps) > 16 {
			continue
		}
		steps, valid := [][]string{}, true
		for _, step := range plan.Steps {
			if len(step.Paths) == 0 || len(step.Paths) > 4 {
				valid = false
				break
			}
			for _, p := range step.Paths {
				if !safeFixPath(p) {
					valid = false
				}
			}
			steps = append(steps, step.Paths)
		}
		if valid {
			return steps, nil
		}
	}
	return nil, errors.New("no valid bounded step plan")
}
