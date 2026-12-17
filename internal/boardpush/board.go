package boardpush

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var taskRow = regexp.MustCompile(`^\|\s*([A-Z][A-Z0-9]*-[0-9]+)\s*\|`)

// resolveBoardConflict handles adjacent edits when closing independent rows.
// Git remains the arbiter for task files and unrelated paths.
func resolveBoardConflict(root string, raw, git func(...string) (string, error)) error {
	files, err := raw("diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return err
	}
	if files == "" {
		return fmt.Errorf("Git остановил перенос коммита доски")
	}
	for _, path := range strings.Split(strings.TrimSuffix(files, "\x00"), "\x00") {
		var resolve func(string, string, string) (string, error)
		switch path {
		case "docs/TASKS.md":
			resolve = closeRows
		case "docs/TASKS-archive.md":
			resolve = appendArchive
		default:
			return fmt.Errorf("конфликт в %s", path)
		}
		parts := make([]string, 3)
		for stage := range parts {
			parts[stage], err = raw("show", fmt.Sprintf(":%d:%s", stage+1, path))
			if err != nil {
				return err
			}
		}
		body, err := resolve(parts[0], parts[1], parts[2])
		if err != nil {
			return fmt.Errorf("конфликт в %s: %w", path, err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0644); err != nil {
			return err
		}
		if _, err := git("add", "--", path); err != nil {
			return err
		}
	}
	return nil
}

type row struct{ id, section, line string }

func boardRows(body string) (rows []row, scaffold []string) {
	var section string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			section = trimmed
		}
		if m := taskRow.FindStringSubmatch(trimmed); m != nil {
			rows = append(rows, row{m[1], section, line})
			continue
		}
		if trimmed != "" && !tableLine(trimmed) && trimmed != "Нет." {
			scaffold = append(scaffold, line)
		}
	}
	return rows, scaffold
}

func tableLine(line string) bool {
	return strings.HasPrefix(line, "| ID |") || strings.HasPrefix(line, "|---")
}

// closeRows removes unchanged copies of the locally closed rows from the
// upstream board. Unrelated rows and their order come from upstream.
func closeRows(base, upstream, local string) (string, error) {
	before, beforeScaffold := boardRows(base)
	after, afterScaffold := boardRows(local)
	if !slices.Equal(beforeScaffold, afterScaffold) {
		return "", fmt.Errorf("вместе со строками изменена структура доски")
	}
	removed := make(map[string]row)
	matched := 0
	for _, old := range before {
		if matched < len(after) && after[matched] == old {
			matched++
			continue
		}
		removed[old.id] = old
	}
	if matched != len(after) || len(removed) == 0 {
		return "", fmt.Errorf("локальный коммит меняет доску помимо удаления закрытых строк")
	}
	upstreamRows, _ := boardRows(upstream)
	remaining := make(map[string]int)
	seen := make(map[string]bool)
	for _, incoming := range upstreamRows {
		if old, ok := removed[incoming.id]; ok {
			if incoming != old || seen[incoming.id] {
				return "", fmt.Errorf("строка %s изменена и в origin", incoming.id)
			}
			seen[incoming.id] = true
		} else {
			remaining[incoming.section]++
		}
	}
	if len(seen) != len(removed) {
		return "", fmt.Errorf("закрываемая строка исчезла из origin")
	}
	empty := make(map[string]bool)
	for _, old := range removed {
		empty[old.section] = remaining[old.section] == 0
	}
	var result []string
	var section string
	for _, line := range strings.Split(upstream, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			section = trimmed
		}
		if m := taskRow.FindStringSubmatch(trimmed); m != nil && seen[m[1]] {
			continue
		}
		if empty[section] && tableLine(trimmed) {
			if strings.HasPrefix(trimmed, "| ID |") {
				result = append(result, "Нет.")
			}
			continue
		}
		result = append(result, line)
	}
	return strings.Join(result, "\n"), nil
}

func appendArchive(base, upstream, local string) (string, error) {
	baseArchive := archiveEnd(base)
	added, ok := strings.CutPrefix(local, baseArchive)
	if !ok {
		return "", fmt.Errorf("локальный коммит меняет существующий архив")
	}
	upstreamRows, _ := boardRows(upstream)
	ids := make(map[string]bool)
	for _, r := range upstreamRows {
		ids[r.id] = true
	}
	for _, line := range strings.Split(strings.TrimSuffix(added, "\n"), "\n") {
		id := taskRow.FindStringSubmatch(strings.TrimSpace(line))
		if id == nil || ids[id[1]] {
			return "", fmt.Errorf("запись архива пересекается с origin или меняет его структуру")
		}
		ids[id[1]] = true
	}
	upstreamArchive := archiveEnd(upstream)
	archive := upstreamArchive + added
	return archive, nil
}

func archiveEnd(body string) string {
	archive := body
	if !strings.HasSuffix(archive, "\n") {
		archive += "\n"
	}
	return archive
}
