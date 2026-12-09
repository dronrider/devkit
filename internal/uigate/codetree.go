package uigate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/kvconf"
)

// CodeLocation identifies a task worktree or a saved branch without one.
type CodeLocation struct {
	Root, Ref string
}

// LocateTaskCode finds the current task branch without pruning or changing
// registrations. A branch without a worktree is read directly from Git.
func LocateTaskCode(boardRoot, codeHint, id string) (CodeLocation, error) {
	corp, err := kvconf.Read(filepath.Join(boardRoot, ".devkit", "tracker.local"))
	if err != nil {
		return CodeLocation{}, err
	}
	binding := make(map[string]string, len(corp))
	for _, pair := range corp {
		binding[pair.Key] = pair.Value
	}
	if codeHint == "" || codeHint == boardRoot {
		codeHint = boardRoot
		if repo := binding["repo"]; repo != "" {
			codeHint = repo
			if !filepath.IsAbs(repo) {
				codeHint = filepath.Join(boardRoot, repo)
			}
		}
	}
	low := strings.ToLower(id)
	matches := func(name string) bool {
		name = strings.ToLower(name)
		return name == low || strings.HasPrefix(name, low+"-")
	}
	if key := binding["key"]; key != "" && binding["repo"] != "" {
		board, err := os.ReadFile(filepath.Join(boardRoot, boardPath))
		if err != nil {
			return CodeLocation{}, err
		}
		row, err := activeRow(string(board), id)
		if err != nil {
			return CodeLocation{}, err
		}
		if row.cells != nil {
			ticket := TicketKey(key, row.cells[len(row.cells)-1])
			if ticket == "" {
				return CodeLocation{}, fmt.Errorf("%s: строка не ведёт на тикет %s-N", id, key)
			}
			pattern := ticketBranchPattern(ticket)
			matches = pattern.MatchString
		}
	}
	root, err := gitrun.RunRaw(codeHint, []string{"rev-parse", "--show-toplevel"}, gitrun.DefaultTimeout)
	if err != nil {
		return CodeLocation{}, err
	}
	root = strings.TrimSuffix(root, "\n")
	out, err := gitrun.RunRaw(root, []string{"for-each-ref", "--format=%(refname)%00%(worktreepath)%00", "refs/heads"}, gitrun.DefaultTimeout)
	if err != nil {
		return CodeLocation{}, err
	}
	var found *CodeLocation
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		ref := strings.TrimPrefix(fields[i], "\n")
		if !matches(strings.TrimPrefix(ref, "refs/heads/")) {
			continue
		}
		if found != nil {
			return CodeLocation{}, fmt.Errorf("%s: несколько веток задачи", id)
		}
		place := CodeLocation{Root: root, Ref: ref}
		if tree := fields[i+1]; tree != "" {
			info, err := os.Stat(tree)
			if err != nil && !os.IsNotExist(err) {
				return CodeLocation{}, err
			}
			if err == nil && info.IsDir() {
				place = CodeLocation{Root: tree}
			}
		}
		found = &place
	}
	if found != nil {
		return *found, nil
	}
	return CodeLocation{Root: root}, nil
}

// TicketKey locates the mirrored issue in a corporation board's link cell.
func TicketKey(project, cell string) string {
	if project == "" || cell == "" {
		return ""
	}
	re := regexp.MustCompile(`(?i)(^|[^0-9A-Za-z])(` + regexp.QuoteMeta(project) + `-[0-9]+)($|[^0-9])`)
	match := re.FindStringSubmatch(cell)
	if match == nil {
		return ""
	}
	return strings.ToUpper(match[2])
}

func ticketBranchPattern(ticket string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(^|[^0-9A-Za-z])` + regexp.QuoteMeta(ticket) + `($|[^0-9])`)
}

// IsTicketBranch matches issue keys in a configured corporate branch name.
func IsTicketBranch(branch, ticket string) bool {
	return ticket != "" && ticketBranchPattern(ticket).MatchString(branch)
}
