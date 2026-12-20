package checkrun

import (
	"path"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/stage"
)

const archivePath = "docs/TASKS-archive.md"
const archiveTasks = "docs/tasks/archive"

// archivedUpstream сверяет локальный круг с кругом архивной карточки в
// известной вышестоящей ветке. Отметку нового круга пишет taskctl reopen.
func archivedUpstream(root, id, doc string) bool {
	upstream, err := archiveGit(root, "rev-parse", "--verify", "@{upstream}^{commit}")
	if err != nil {
		return false
	}
	archive, err := archiveGit(root, "show", upstream+":"+archivePath)
	if err != nil {
		return false
	}
	marker := "| " + id + " |"
	for line := range strings.SplitSeq(archive, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), marker) {
			localRound := stage.ReopenCount(doc)
			return localRound == 0 || !reopenedAfterArchive(root, upstream, id, localRound)
		}
	}
	return false
}

func reopenedAfterArchive(root, upstream, id string, localRound int) bool {
	files, err := archiveGit(root, "ls-tree", "--full-tree", "-r", "--name-only", upstream, "--", archiveTasks)
	if err != nil {
		return false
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
	return err == nil && stage.ReopenCount(doc) < localRound
}

func archiveGit(root string, args ...string) (string, error) {
	localOnly := []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="}
	out, err := gitrun.RunRawEnv(root, args, localOnly, 2*time.Second)
	return strings.TrimSpace(out), err
}
