package cardlane

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mcpshka/internal/cardlane/train"
	"mcpshka/internal/issues"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/roadmapitem"
	"mcpshka/internal/roadmaprun"
	"mcpshka/internal/roadmapscan"
)

var roadmapRefs = regexp.MustCompile(`(?im)^\s*(?:[-*] )?ROADMAP(?:\.md)?[ \t]*:[ \t]*([^\r\n]+)|(?i:ROADMAP\.md)#([A-Za-z0-9._-]+)`)

func linkedItems(body string) []string {
	var ids []string
	for _, match := range roadmapRefs.FindAllStringSubmatch(body, -1) {
		for _, ref := range strings.FieldsFunc(match[1]+" "+match[2], func(c rune) bool { return strings.ContainsRune(" ,;\t`", c) }) {
			id := roadmapscan.EntryID(ref)
			if id == "" && match[2] == ref {
				id = roadmapscan.VersionEntryID(ref)
			}
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func (t *Train) accept(ctx context.Context, now time.Time, r *train.Run) error {
	return acceptTrain(now, r, t.Issues(), func(ids []string, note string) (roadmapitem.CloseResult, error) {
		file := roadmaprun.MainRoadmap(releasequeue.Repo)
		dir := filepath.Dir(file)
		tracked, err := trainGit(ctx, "ls-files", "--", "ROADMAP.md")
		if err != nil {
			return roadmapitem.CloseResult{}, err
		}
		if len(tracked) != 0 {
			return roadmapitem.CloseResult{}, errors.New("ROADMAP.md must be local before closing train items")
		}
		return closeTrainRoadmap(file, t.Guard(dir, ""), ids, note, r.ID)
	})
}

func closeTrainRoadmap(file string, held error, ids []string, note, key string) (roadmapitem.CloseResult, error) {
	in := roadmapitem.CloseInput{Path: filepath.Dir(file), Items: ids, Note: note, IdempotencyKey: key}
	return roadmapitem.CloseAccepted(in, file, held, func(string) string { return "" }, func(string) (string, error) { return "", nil })
}

func acceptTrain(now time.Time, r *train.Run, store *issues.Store, closeItems func([]string, string) (roadmapitem.CloseResult, error)) error {
	if !strings.HasPrefix(r.Evidence, "job:") || strings.TrimPrefix(r.Evidence, "job:") == "" {
		return errors.New("train test job evidence is required")
	}
	note := r.Version + " " + r.Evidence
	var refs []string
	verify := func(issue issues.Issue, c train.Card) error {
		if issue.Commit != c.Commit || issue.Release != c.Version {
			return fmt.Errorf("card %s differs from the installed pin", c.ID)
		}
		if issue.Status != issues.Fixed && (issue.Status != issues.Closed || issue.Acceptance == nil) {
			return fmt.Errorf("card %s is %s", c.ID, issue.Status)
		}
		return nil
	}
	for _, c := range r.Cards {
		issue, err := store.Get(c.ID)
		if err != nil {
			return err
		}
		if err = verify(issue, c); err != nil {
			return err
		}
		refs = append(refs, linkedItems(issue.Body)...)
	}
	slices.Sort(refs)
	for ids := range slices.Chunk(slices.Compact(refs), 20) {
		result, err := closeItems(ids, note)
		if err != nil {
			return err
		}
		if len(result.Closed) > 0 {
			r.Move(now, "ACCEPT", "ROADMAP closed "+strings.Join(result.Closed, ", ")+" with "+note)
		}
	}
	for _, c := range r.Cards {
		issue, err := store.Get(c.ID)
		if err != nil {
			return err
		}
		if err = verify(issue, c); err != nil {
			return err
		}
		if issue.Status == issues.Closed {
			continue
		}
		if _, err = store.Accept(c.ID, r.Evidence, note, r.Owner, func(current issues.Issue, _ string) error { return verify(current, c) }); err != nil {
			return err
		}
		r.Move(now, "ACCEPT", c.ID+" fixed → accepted with "+r.Evidence)
	}
	r.Move(now, "GREEN", fmt.Sprintf("%s verified and %d cards accepted with %s", r.Version, len(r.Cards), r.Evidence))
	return nil
}
