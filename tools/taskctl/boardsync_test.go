package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardPublicationSync(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "taskctl")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("сборка taskctl: %v\n%s", err, out)
	}
	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "fast-forward"},
		{name: "ahead"},
		{name: "diverged", want: "простым fast-forward"},
		{name: "dirty", want: "рабочие правки"},
		{name: "offline", want: "не удалось обновить origin/main"},
		{name: "dashboard-diverged", want: "простым fast-forward"},
		{name: "dashboard-behind", want: "доска обновилась"},
		{name: "dashboard-direct", want: "доска обновилась"},
		{name: "dashboard-prepared", want: "доска обновилась"},
		{name: "invalid-push", want: "--push работает только вместе с -m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := setup(t)
			gitSetup(t, root)
			upstream := filepath.Join(t.TempDir(), "origin.git")
			gitOut(t, root, "init", "--bare", "-q", "-b", "main", upstream)
			gitOut(t, root, "remote", "add", "origin", upstream)
			gitOut(t, root, "push", "-qu", "origin", "main")
			peer := filepath.Join(t.TempDir(), "peer")
			gitOut(t, root, "clone", "-q", upstream, peer)
			if tc.name != "ahead" {
				gitOut(t, peer, "-c", "user.name=Peer", "-c", "user.email=peer@example.test",
					"commit", "--allow-empty", "-qm", "изменение соседа")
				gitOut(t, peer, "push", "-q")
			}
			parent := gitOut(t, peer, "rev-parse", "HEAD")
			switch tc.name {
			case "ahead", "diverged", "dashboard-diverged":
				gitOut(t, root, "commit", "--allow-empty", "-qm", "локальная запись")
			case "dirty":
				p := filepath.Join(root, "docs", "TASKS.md")
				if err := os.WriteFile(p, append(readSyncBoard(t, root), '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
			case "offline":
				gitOut(t, root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "absent.git"))
			}
			before := string(readSyncBoard(t, root))
			head := gitOut(t, root, "rev-parse", "HEAD")
			if tc.name == "ahead" {
				parent = head
			}
			args := []string{"-C", root, "move", "XR-004", "in-progress"}
			if strings.HasPrefix(tc.name, "dashboard-") {
				t.Setenv("DEVKIT_BOARD_SYNC", "1")
			} else {
				args = append(args, "-m", "docs(tasks): XR-004 в работу", "--push")
			}
			if tc.name == "dashboard-direct" {
				args = []string{"sync-before-write", "-C", root}
			}
			if tc.name == "dashboard-prepared" {
				args = []string{"draft", "prepared", "adopt", "XR-004", "-C", root}
			}
			if tc.name == "invalid-push" {
				args = []string{"-C", root, "move", "XR-004", "in-progress", "--push"}
			}
			raw, err := exec.Command(bin, args...).CombinedOutput()
			out := string(raw)
			if tc.want != "" {
				deferred := strings.Contains(out, "запись доски отложена")
				if err == nil || !strings.Contains(out, tc.want) || deferred != (tc.name != "invalid-push") {
					t.Fatalf("нет отказа с причиной %q: %v\n%s", tc.want, err, out)
				}
				if after := string(readSyncBoard(t, root)); after != before {
					t.Fatal("доска изменилась после отказа")
				}
				if tc.want == "доска обновилась" {
					head = parent
				}
				if got := gitOut(t, root, "rev-parse", "HEAD"); got != head {
					t.Fatalf("HEAD изменился после отказа: %s -> %s", head, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("запись после догона: %v\n%s", err, out)
			}
			if got := gitOut(t, root, "rev-parse", "HEAD^"); got != parent {
				t.Fatalf("неверный родитель записи: %s, ждём %s", got, parent)
			}
			if published := gitOut(t, upstream, "rev-parse", "main"); published != gitOut(t, root, "rev-parse", "HEAD") {
				t.Fatalf("origin не принял запись: %s", published)
			}
			board, err := LoadBoard(boardPath(root))
			if err != nil {
				t.Fatal(err)
			}
			if row := board.find("XR-004"); row == nil || row.Sect != SectInProgress {
				t.Fatal("запись статуса отсутствует")
			}
		})
	}
}

func readSyncBoard(t *testing.T, root string) []byte {
	t.Helper()
	b, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCleanBoardCommitRefusesBusyIndexBeforeMove(t *testing.T) {
	bin := buildTaskctl(t)
	root := setup(t)
	const card = "docs/tasks/XR-005.md"
	doc := "# XR-005\n" + fixtureTaskBody + "\n## Ход работы\n\n- Исключение: обкатка (тест занятого индекса).\n" + fixtureScenario
	if err := os.WriteFile(filepath.Join(root, card), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	gitSetup(t, root)
	base := gitOut(t, root, "rev-parse", "HEAD")
	lock := filepath.Join(root, ".git", "index.lock")
	if err := os.WriteFile(lock, []byte("владелец"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func() ([]byte, error) {
		return exec.Command(bin, "-C", root, "move", "XR-005", "check", "-m", "docs(tasks): XR-005 в Check", "--clean-commit").CombinedOutput()
	}
	out, err := run()
	if err == nil || !strings.Contains(string(out), "index.lock") {
		t.Fatalf("ожидался отказ из-за занятого индекса: %v, %s", err, out)
	}
	if data, err := os.ReadFile(lock); err != nil || string(data) != "владелец" {
		t.Fatalf("чужая блокировка изменилась: %v, %q", err, data)
	}
	if diff := gitOut(t, root, "diff", "--name-only", base, "--", "docs"); diff != "" {
		t.Fatalf("занятый индекс оставил правки: %s", diff)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err != nil || sectOf(t, root, "XR-005") != SectCheck {
		t.Fatalf("повтор не перевёл строку в Check: %v, %s", err, out)
	}
	if status := gitOut(t, root, "status", "--short", "--", "docs"); status != "" {
		t.Fatalf("правки после повтора: %s", status)
	}
}
