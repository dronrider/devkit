package checkrun

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/stage"
)

const archivePath = "docs/TASKS-archive.md"
const archiveTasks = "docs/tasks/archive"

// upstreamCheckReason сверяет локальный круг с кругом архивной карточки
// в известной вышестоящей ветке. Отметку нового круга пишет taskctl reopen.
func upstreamCheckReason(root, id, doc string) string {
	if _, err := os.Lstat(filepath.Join(root, ".git")); os.IsNotExist(err) {
		return ""
	}
	const unreadableUpstream = "вышестоящая ветка не читается"
	ref, err := archiveGit(root, "for-each-ref", "--format=%(if:equals=*)%(HEAD)%(then)%(upstream)%(end)", "refs/heads")
	if err != nil {
		return archiveReadFailure(unreadableUpstream, err)
	}
	if ref == "" {
		return ""
	}
	upstream, err := archiveGit(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return archiveReadFailure(unreadableUpstream, err)
	}
	archive, err := archiveGit(root, "show", upstream+":"+archivePath)
	if err != nil {
		if archiveAbsent(root, upstream) {
			return ""
		}
		return archiveReadFailure("архив вышестоящей ветки не читается", err)
	}
	marker := "| " + id + " |"
	for line := range strings.SplitSeq(archive, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), marker) {
			continue
		}
		localRound := stage.ReopenCount(doc)
		if localRound > 0 {
			archivedRound, err := archivedReopenCount(root, upstream, id)
			if err != nil {
				return archiveReadFailure("архивная карточка не читается", err)
			}
			if localRound > archivedRound {
				return ""
			}
		}
		return "задача уже в архиве вышестоящей ветки: обновите локальную доску"
	}
	return ""
}

// archiveAbsent отличает проект без архива от сбоя чтения известного архива.
func archiveAbsent(root, upstream string) bool {
	if _, err := os.Lstat(filepath.Join(root, archivePath)); !os.IsNotExist(err) {
		return false
	}
	entry, err := archiveGit(root, "ls-tree", "--full-tree", upstream, "--", archivePath)
	return err == nil && entry == ""
}

func archivedReopenCount(root, upstream, id string) (int, error) {
	files, err := archiveGit(root, "ls-tree", "--full-tree", "-r", "--name-only", upstream, "--", archiveTasks)
	if err != nil {
		return 0, err
	}
	name := id + ".md"
	cardPath := path.Join("docs/tasks", name) // старый архив оставлял карточку здесь
	for file := range strings.SplitSeq(files, "\n") {
		if path.Base(file) == name {
			cardPath = file
			break
		}
	}
	doc, err := archiveGit(root, "show", upstream+":"+cardPath)
	if err != nil {
		return 0, err
	}
	return stage.ReopenCount(doc), nil
}

// archiveReadFailure сообщает тип сбоя, не выводя сырые аргументы и диагностику Git.
func archiveReadFailure(operation string, err error) string {
	diagnostics := strings.ToLower(err.Error())
	var reason string
	switch {
	case strings.Contains(diagnostics, "не кончился за") && strings.Contains(diagnostics, "убит вместе с потомками"):
		reason = "истекло время чтения Git"
	case strings.Contains(diagnostics, "permission denied"), strings.Contains(diagnostics, "operation not permitted"):
		reason = "Git получил отказ в доступе к файлам"
	case strings.Contains(diagnostics, "needed a single revision"), strings.Contains(diagnostics, "bad object"),
		strings.Contains(diagnostics, "invalid object"), strings.Contains(diagnostics, "does not exist"),
		strings.Contains(diagnostics, "not a valid object"), strings.Contains(diagnostics, "exists on disk, but not in"):
		reason = "локальный объект или ссылка отсутствует"
	default:
		reason = "ошибка локальной команды Git"
	}
	diagnosis := operation + ": " + reason
	return diagnosis
}

func archiveGit(root string, args ...string) (string, error) {
	localOnly := []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "LC_ALL=C"}
	out, err := gitrun.RunRawEnv(root, args, localOnly, 2*time.Second)
	return strings.TrimSpace(out), err
}
