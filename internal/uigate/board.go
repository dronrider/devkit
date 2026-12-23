package uigate

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/dronrider/devkit/internal/accept"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/trace"
)

const (
	boardPath   = "docs/TASKS.md"
	archivePath = "docs/TASKS-archive.md"
)

var closedDate = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}$")

type boardRow struct {
	section string
	cells   []string
}

func activeRow(doc, id string) (boardRow, error) {
	return findBoardRow(doc, id, false)
}

func findBoardRow(doc, id string, archive bool) (boardRow, error) {
	var found boardRow
	var section string
	seenSections := make(map[string]bool)
	for line := range strings.SplitSeq(doc, "\n") {
		if !archive && strings.HasPrefix(line, "## ") {
			section = ""
			for _, heading := range []struct{ prefix, key string }{
				{"## In progress", "in-progress"}, {"## Check", "check"},
				{"## Backlog", "backlog"}, {"## Blocked", "blocked"},
			} {
				if strings.HasPrefix(line, heading.prefix) {
					section = heading.key
					break
				}
			}
			if section == "" || seenSections[section] {
				return boardRow{}, fmt.Errorf("не разобрана секция доски %q", line)
			}
			seenSections[section] = true
			continue
		}
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 2 || strings.TrimSpace(cells[1]) != id {
			continue
		}
		if found.cells != nil {
			return boardRow{}, fmt.Errorf("строка %s встречается дважды", id)
		}
		if cells[len(cells)-1] != "" {
			return boardRow{}, fmt.Errorf("строка задачи %s не замкнута в таблице", id)
		}
		cells = cells[1 : len(cells)-1]
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if archive {
			if len(cells) != 6 && len(cells) != 9 {
				return boardRow{}, fmt.Errorf("не разобрана архивная строка %s", id)
			}
		} else if section == "" || (len(cells) != 6 && len(cells) != 7) {
			return boardRow{}, fmt.Errorf("не разобрана активная строка %s", id)
		}
		found = boardRow{section: section, cells: cells}
	}
	if !archive && len(seenSections) != 4 {
		return boardRow{}, fmt.Errorf("на доске отсутствует одна из секций In progress, Check, Backlog, Blocked")
	}
	return found, nil
}

// TaskRow reads the fields shared by task admission and plan decisions.
func TaskRow(doc, id string, archive bool) (section, title, link string, err error) {
	row, err := findBoardRow(doc, id, archive)
	if err != nil || row.cells == nil {
		return "", "", "", err
	}
	if archive {
		return "archive", row.cells[1], "", nil
	}
	return row.section, row.cells[1], row.cells[len(row.cells)-1], nil
}

func taskPath(id string) string {
	return path.Join("docs", "tasks", id+".md")
}

type readDoc func(string) (string, bool, error)

func readPrerequisite(read readDoc, board, id string) *Prerequisite {
	p := &Prerequisite{Task: id}
	row, err := activeRow(board, id)
	if err != nil || row.cells != nil {
		p.Err = err
		return p
	}
	archive, err := requireDoc(read, archivePath)
	if err != nil {
		p.Err = err
		return p
	}
	row, err = findBoardRow(archive, id, true)
	if err != nil {
		p.Err = err
		return p
	}
	if row.cells == nil {
		p.Err = fmt.Errorf("задачи дизайна %s нет на доске и в архиве", id)
		return p
	}
	p.Closed = true
	p.UserAcceptance = accept.KindOf(row.cells[1]) == "user"
	var paths []string
	if date := row.cells[4]; closedDate.MatchString(date) {
		paths = append(paths, path.Join("docs", "tasks", "archive", date[:4], id+".md"))
	}
	paths = append(paths, taskPath(id))
	for _, rel := range paths {
		doc, found, err := read(rel)
		if err != nil {
			p.Err = err
			return p
		}
		if found {
			barrier, _ := trace.Acceptance(strings.Join(taskform.SectionLines(doc, taskform.Acceptance), "\n"))
			p.ConsentBarrier = barrier == "согласие"
			p.Record, p.Err = ReadRecord(doc)
			return p
		}
	}
	p.Err = fmt.Errorf("файл закрытой задачи дизайна %s недоступен", id)
	return p
}

func requireDoc(read readDoc, rel string) (string, error) {
	data, found, err := read(rel)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("файл %s недоступен", rel)
	}
	return data, nil
}
