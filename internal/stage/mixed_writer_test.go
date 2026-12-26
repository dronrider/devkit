package stage

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Both writers address one profile and one stage log through their normal entry points.
func TestGoAndHookShareStageLog(t *testing.T) {
	if testing.Short() {
		t.Skip("интеграция Go и Python")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("нет Python для прогона хука")
	}
	home, root := t.TempDir(), t.TempDir()
	const task = "XR-005"
	if err := Open(home, root, task, WaitEvent, "первое ожидание", time.Now()); err != nil {
		t.Fatal(err)
	}
	hooks, err := filepath.Abs("../../hooks")
	if err != nil {
		t.Fatal(err)
	}
	const writes = 32
	const writer = `
import fcntl, sys, time
sys.path.insert(0, sys.argv[1])
import stagerun
lock_path = stagerun.path(sys.argv[2], sys.argv[3], "XR-005") + ".lock"
save = stagerun.save

def save_with_lock_check(*args):
    with open(lock_path, "a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            pass
        else:
            raise RuntimeError("Python записывает этап без общего замка")
    save(*args)

stagerun.save = save_with_lock_check
for i in range(int(sys.argv[5])):
    now = time.time()
    stagerun.put(sys.argv[2], sys.argv[3], "XR-005", stagerun.PROOF,
                 "вычитка", "editor", now, now, sys.argv[4] + str(i))
`
	finished := make(chan error, 2)
	for _, prefix := range []string{"left", "right"} {
		go func() {
			cmd := exec.Command(python, "-B", "-c", writer, hooks, home, root, prefix, fmt.Sprint(writes))
			cmd.Env = append(os.Environ(), "HOME="+home)
			output, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("писатель Python: %s: %w", output, err)
			}
			finished <- err
		}()
	}
	for i := range writes {
		if err := OpenWork(home, root, task, WaitEvent, "новое ожидание", fmt.Sprintf("go%d", i), time.Now()); err != nil {
			t.Error(err)
		}
	}
	for range 2 {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	rec, err := Load(Path(home, root, task))
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Stages) != 3*writes+1 {
		t.Fatalf("сохранено %d из %d этапов", len(rec.Stages), 3*writes+1)
	}
	seen := make(map[string]int, len(rec.Stages))
	open := 0
	for _, stage := range rec.Stages {
		seen[stage.Work]++
		if !stage.Ended() {
			open++
		}
	}
	for _, prefix := range []string{"go", "left", "right"} {
		for i := range writes {
			work := fmt.Sprintf("%s%d", prefix, i)
			if seen[work] != 1 {
				t.Errorf("этап %s встречается %d раз", work, seen[work])
			}
		}
	}
	if open != 1 {
		t.Errorf("открыто %d этапов, ожидался один", open)
	}
}
