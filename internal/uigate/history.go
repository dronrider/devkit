package uigate

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/taskform"
)

const PolicyPath = "docs/.ui-policy.json"

type Policy struct {
	Version     int    `json:"version"`
	BoardCommit string `json:"board_commit"`
}

type HistoricalStart struct {
	BoardCommit string `json:"board_commit"`
	Transition  string `json:"transition"`
	From        string `json:"from"`
	To          string `json:"to"`
}

func verifyPolicy(text string) (Policy, error) {
	p, err := decodeJSON[Policy]([]byte(text))
	if err != nil {
		return p, err
	}
	if p.Version != Version {
		return p, fmt.Errorf("неизвестная версия политики допуска UI %d", p.Version)
	}
	if !commitID.MatchString(p.BoardCommit) {
		return p, fmt.Errorf("исходный коммит доски задаётся полным Git-хешем")
	}
	return p, nil
}

// legacySubjectID uses the substantive parts of a card from before the UI
// classification existed. Work notes, reviews and test results can still grow.
func legacySubjectID(doc string) string {
	lines := strings.Split(taskform.VisibleText(doc), "\n")
	fenced, _ := taskform.FenceMask(lines)
	skip := false
	var basis []string
	for i, line := range lines {
		if !fenced[i] && strings.HasPrefix(line, "## ") {
			skip = false
			for _, section := range []string{taskform.UI, taskform.Rank, taskform.Acceptance, taskform.Stages, taskform.Review, taskform.Merged, taskform.Verification} {
				if strings.HasPrefix(line, section) {
					skip = true
					break
				}
			}
		}
		if !skip && strings.TrimSpace(line) != "" {
			basis = append(basis, strings.TrimSpace(line))
		}
	}
	return digest("legacy1-", basis)
}

func historicalStart(g gitSnapshot, p Policy, id, doc string) (*HistoricalStart, error) {
	if _, err := g.run("merge-base", "--is-ancestor", p.BoardCommit, g.commit); err != nil {
		return nil, err
	}
	base := g
	base.commit = p.BoardCommit
	committedDoc, err := requireDoc(g.read, taskPath(id))
	if err != nil {
		return nil, err
	}
	committedRecord, err := ReadRecord(committedDoc)
	if err != nil {
		return nil, err
	}
	if !unclassified(committedRecord) {
		return nil, fmt.Errorf("предмет задачи отличается от зафиксированного в Git")
	}
	initialDoc, err := requireDoc(base.read, taskPath(id))
	if err != nil {
		return nil, err
	}
	initialRecord, err := ReadRecord(initialDoc)
	if err != nil {
		return nil, err
	}
	if initialRecord != nil || legacySubjectID(initialDoc) != legacySubjectID(doc) {
		return nil, fmt.Errorf("предмет задачи изменился со времени включения политики")
	}
	baseBoard, err := requireDoc(base.read, boardPath)
	if err != nil {
		return nil, err
	}
	status, err := activeRow(baseBoard, id)
	if err != nil || status.section == "" || status.section == "backlog" {
		return nil, err
	}

	history, err := base.run("log", "--first-parent", "--format=%H %P", p.BoardCommit, "--", boardPath)
	if err != nil {
		return nil, err
	}
	changes := strings.FieldsFunc(history, func(c rune) bool { return c == '\n' })
	for chunk := range slices.Chunk(changes, 16) {
		parents := make([]string, 0, len(chunk))
		for _, line := range chunk {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				break
			}
			parents = append(parents, fields[1]+":"+path.Join(base.prefix, boardPath))
		}
		var boards []gitBlob
		if len(parents) > 0 {
			boards, err = base.catFiles(parents)
			if err != nil {
				return nil, err
			}
		}
		for i, blob := range boards {
			if !blob.found {
				return nil, nil
			}
			before, err := activeRow(blob.data, id)
			if err != nil || before.section == "" {
				return nil, err
			}
			if status.section == "in-progress" && before.section != status.section {
				return &HistoricalStart{BoardCommit: p.BoardCommit, Transition: strings.Fields(chunk[i])[0], From: before.section, To: status.section}, nil
			}
			status = before
		}
		if len(parents) < len(chunk) {
			commit := strings.Fields(chunk[len(parents)])[0]
			data, err := base.run("cat-file", "-p", commit)
			if err != nil {
				return nil, err
			}
			metadata, _, _ := strings.Cut(data, "\n\n")
			for line := range strings.SplitSeq(metadata, "\n") {
				if strings.HasPrefix(line, "parent ") {
					return nil, fmt.Errorf("не виден родительский коммит %s", commit)
				}
			}
			break
		}
	}
	return nil, nil
}
