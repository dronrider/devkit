package taskhead

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/uigate"
)

func TestRaiseRefusesWorkBeforeStartingRun(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	s := newStand(t, true, true)
	if err := os.Symlink(git, filepath.Join(s.bin, "git")); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", s.root}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.invalid")
	put(t, filepath.Join(s.root, "docs", "TASKS.md"), "## In progress\n## Check\n## Blocked\n## Backlog\n| DK-1 | Задача | task | P1 | 40 | S | - |\n", 0o644)
	run("add", "docs")
	run("commit", "-qm", "Backlog")
	base := run("rev-parse", "HEAD")
	put(t, filepath.Join(s.root, uigate.PolicyPath), `{"version":1,"board_commit":"`+base+`"}`, 0o644)
	run("add", "docs")
	run("commit", "-qm", "UI policy")
	// Строка стала In progress после включения, исторического допуска нет.
	put(t, filepath.Join(s.root, "docs", "TASKS.md"), "## In progress\n| DK-1 | Задача | task | P1 | 40 | S | - |\n## Check\n## Blocked\n## Backlog\n", 0o644)
	q := s.req()
	q.ContinueStopped = true
	_, err = Raise(q)
	if err == nil || !strings.Contains(err.Error(), "classification-required") {
		t.Fatalf("Raise = %v, нужен отказ по классификации", err)
	}
	path, _, err := taskstate.Path(s.home, s.root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("состояние запуска изменилось, stat = %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.d, "keys.log")); !os.IsNotExist(err) {
		t.Fatalf("команда в окно задачи подана, stat = %v", err)
	}
}
