package checkrun

import (
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
)

const archivePath = "docs/TASKS-archive.md"

// archivedUpstream ищет закрытие, ещё не попавшее в HEAD. После местного
// reopen прежнее закрытие уже предок HEAD и новый круг можно проверять.
// Отбор читает только известную Git ссылку и не обращается в сеть.
func archivedUpstream(root, id string) bool {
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
			// Сравнение с общей базой видит закрытие, записанное при слиянии.
			change, err := archiveGit(root, "diff", "--name-only", "--no-ext-diff", "--no-textconv", "-S"+marker, "HEAD..."+upstream, "--", archivePath)
			if err == nil && change != "" {
				return true
			}
			// Если в общей базе строка уже была в архиве, история отличает
			// новое закрытие после reopen от старой записи с той же датой.
			change, err = archiveGit(root, "log", "-1", "--format=%H", "--no-ext-diff", "--no-textconv", "-S"+marker, "HEAD.."+upstream, "--", archivePath)
			return err == nil && change != ""
		}
	}
	return false
}

func archiveGit(root string, args ...string) (string, error) {
	localOnly := []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="}
	out, err := gitrun.RunRawEnv(root, args, localOnly, 2*time.Second)
	return strings.TrimSpace(out), err
}
