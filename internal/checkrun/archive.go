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
	const unreadableUpstream = "вышестоящая ветка не читается: обновите локальные данные Git"
	ref, err := archiveGit(root, "for-each-ref", "--format=%(if:equals=*)%(HEAD)%(then)%(upstream)%(end)", "refs/heads")
	if err != nil {
		return unreadableUpstream
	}
	if ref == "" {
		return ""
	}
	upstream, err := archiveGit(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return unreadableUpstream
	}
	archive, err := archiveGit(root, "show", upstream+":"+archivePath)
	if err != nil {
		return "архив вышестоящей ветки не читается: обновите локальные данные Git"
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
				return "архивная карточка не читается: обновите локальные данные Git"
			}
			if localRound > archivedRound {
				return ""
			}
		}
		return "задача уже в архиве вышестоящей ветки: обновите локальную доску"
	}
	return ""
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

func archiveGit(root string, args ...string) (string, error) {
	localOnly := []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="}
	out, err := gitrun.RunRawEnv(root, args, localOnly, 2*time.Second)
	return strings.TrimSpace(out), err
}
