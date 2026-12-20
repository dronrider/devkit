package checkrun

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const archivePath = "docs/TASKS-archive.md"

// archivedUpstream ищет закрытие, ещё не попавшее в HEAD. После местного
// reopen прежнее закрытие уже предок HEAD и новый круг можно проверять.
// Отбор читает только известную Git ссылку и не обращается в сеть.
func archivedUpstream(root, id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	upstream, err := archiveGit(ctx, root, "rev-parse", "--verify", "@{upstream}^{commit}")
	if err != nil {
		return false
	}
	archive, err := archiveGit(ctx, root, "show", upstream+":"+archivePath)
	if err != nil {
		return false
	}
	marker := "| " + id + " |"
	for line := range strings.SplitSeq(archive, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), marker) {
			change, err := archiveGit(ctx, root, "log", "-1", "--format=%H", "-S"+marker, "HEAD.."+upstream, "--", archivePath)
			return err == nil && change != ""
		}
	}
	return false
}

func archiveGit(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
