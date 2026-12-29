package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/stage"
)

// gitSetup превращает временную доску в git-репозиторий с начальным коммитом.
func gitSetup(t *testing.T, root string) {
	t.Helper()
	gitOut(t, root, "init", "-q", "-b", "main")
	gitOut(t, root, "config", "user.email", "test@test")
	gitOut(t, root, "config", "user.name", "test")
	gitOut(t, root, "add", ".")
	gitOut(t, root, "commit", "-q", "-m", "init")
}

func gitOut(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCommitFlagLeavesIndexAlone(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	// Чужой staged-файл не должен попасть в коммит доски.
	if err := os.WriteFile(filepath.Join(root, "stray.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "stray.txt")
	msg, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{Msg: "docs(tasks): XR-004 в работу"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, ", коммит ") {
		t.Fatalf("сообщение без хеша коммита: %q", msg)
	}
	if subj := gitOut(t, root, "log", "-1", "--pretty=%s"); subj != "docs(tasks): XR-004 в работу" {
		t.Fatalf("тема коммита: %q", subj)
	}
	if files := gitOut(t, root, "show", "--name-only", "--pretty="); files != "docs/TASKS.md\ndocs/tasks/XR-004-plan.json" {
		t.Fatalf("в коммите не только доска: %q", files)
	}
	if cached := gitOut(t, root, "diff", "--cached", "--name-only"); cached != "stray.txt" {
		t.Fatalf("чужой индекс тронут: %q", cached)
	}
}

func TestCleanBoardCommitPreservesLateForeignEdit(t *testing.T) {
	bin := buildTaskctl(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		card string
	}{
		{name: "file", args: []string{"file", "XR-004"}, card: "docs/tasks/XR-004.md"},
		{name: "move", args: []string{"move", "XR-005", "check"}, card: "docs/tasks/XR-005.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := setup(t)
			if tc.name == "file" {
				if err := os.Remove(filepath.Join(root, tc.card)); err != nil {
					t.Fatal(err)
				}
			} else {
				card := "# XR-005\n" + fixtureTaskBody + "\n## Ход работы\n\n- Исключение: обкатка (тест поздней правки).\n" + fixtureScenario
				if err := os.WriteFile(filepath.Join(root, tc.card), []byte(card), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			gitSetup(t, root)
			if err := os.WriteFile(filepath.Join(root, "stray.txt"), []byte("чужой индекс\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitOut(t, root, "add", "stray.txt")
			wrapper := t.TempDir()
			script := `#!/bin/sh
if [ "$3" = commit ]; then
    printf '%s\n' '<!-- late foreign change -->' >> "$2/docs/TASKS.md" || exit
fi
exec "$TEST_REAL_GIT" "$@"
`
			if err := os.WriteFile(filepath.Join(wrapper, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_REAL_GIT", realGit)
			args := append([]string{"-C", root}, tc.args...)
			args = append(args, "-m", "docs(tasks): проверка снимка", "--clean-commit")
			if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
				t.Fatalf("taskctl %s: %v\n%s", tc.name, err, out)
			}
			const marker = "<!-- late foreign change -->"
			if files := gitOut(t, root, "show", "--name-only", "--pretty="); files != "docs/TASKS.md\n"+tc.card {
				t.Errorf("состав коммита: %s", files)
			}
			if got := gitOut(t, root, "show", "HEAD:docs/TASKS.md"); strings.Contains(got, marker) {
				t.Errorf("чужая правка попала в коммит: %s", got)
			}
			if got := gitOut(t, root, "diff", "--cached", "--name-only"); got != "stray.txt" {
				t.Errorf("чужой индекс изменился: %s", got)
			}
			if got, err := os.ReadFile(boardPath(root)); err != nil || !strings.Contains(string(got), marker) {
				t.Errorf("поздняя чужая правка потерялась: %q, %v", got, err)
			}
		})
	}
}

func TestCleanBoardCommitRefusesCardEditBeforeStageFlush(t *testing.T) {
	bin := buildTaskctl(t)
	t.Run("move", func(t *testing.T) {
		checkLateCardEdit(t, bin, false)
	})
	t.Run("wake", func(t *testing.T) {
		checkLateCardEdit(t, bin, true)
	})
}

func checkLateCardEdit(t *testing.T, bin string, wake bool) {
	t.Helper()
	root := setup(t)
	const id = "XR-005"
	const rel = "docs/tasks/XR-005.md"
	const marker = "<!-- чужая правка карточки при переводе -->"
	card := "# XR-005\n" + fixtureTaskBody + "\n## Ход работы\n\n- Исключение: обкатка (тест поздней правки).\n" + fixtureScenario
	path := filepath.Join(root, rel)
	if err := os.WriteFile(path, []byte(card), 0o644); err != nil {
		t.Fatal(err)
	}
	from, into := SectInProgress, SectCheck
	args := []string{"move", id, "check", "-m", "docs(tasks): XR-005 в Check", "--clean-commit"}
	if wake {
		replaceInBoard(t, root, "| XR-005 | Задача в работе |", "| XR-005 | Цель: задача в работе |")
		parkRow(t, root, id, "закрытие: XR-002")
		from, into = SectBlocked, SectInProgress
		args = []string{"wake", id, "--clean-commit"}
	}
	gitSetup(t, root)
	base := gitOut(t, root, "rev-parse", "HEAD")
	home, main := stage.Home(), stage.MainRoot(root)
	if err := stage.Open(home, main, id, stage.Review, "проверка", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Open(stage.Path(home, main, id) + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append([]string{"-C", root}, args...)...)
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := cmd.CombinedOutput()
		done <- result{out, err}
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		board, err := LoadBoard(boardPath(root))
		if err == nil && board.find(id) != nil && board.find(id).Sect == into {
			break
		}
		select {
		case res := <-done:
			t.Fatalf("перевод завершился раньше переноса этапов: %v\n%s", res.err, res.out)
		case <-ctx.Done():
			t.Fatalf("доска не дошла до записи %s", into)
		case <-ticker.C:
		}
	}
	foreign := card + "\n" + marker + "\n"
	if err := os.WriteFile(path, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.err == nil || !strings.Contains(string(res.out), rel) {
		t.Errorf("ожидал отказ с путём карточки: %v\n%s", res.err, res.out)
	}
	if head := gitOut(t, root, "rev-parse", "HEAD"); head != base {
		t.Errorf("конфликтный перевод сдвинул HEAD с %s на %s", base, head)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != foreign {
		t.Errorf("чужая правка карточки изменилась: %q, %v", got, err)
	}
	if got := sectOf(t, root, id); got != from {
		t.Errorf("отказ оставил строку в %s", got)
	}
	if rec, err := stage.Load(stage.Path(home, main, id)); err != nil || len(rec.Stages) == 0 {
		t.Error("отказ потерял ещё не перенесённые этапы")
	}
}

func TestCleanBoardCommitRefusesCardCreatedDuringStatus(t *testing.T) {
	bin := buildTaskctl(t)
	root := setup(t)
	const card = "docs/tasks/XR-004.md"
	if err := os.Remove(filepath.Join(root, card)); err != nil {
		t.Fatal(err)
	}
	gitSetup(t, root)
	base := gitOut(t, root, "rev-parse", "HEAD")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := t.TempDir()
	const marker = "# Карточка из соседней сессии"
	script := `#!/bin/sh
if [ "$3" = status ] && [ ! -e "$2/` + card + `" ]; then
    "$TEST_REAL_GIT" "$@" || exit
    printf '%s\n' '` + marker + `' > "$2/` + card + `"
    exit
fi
exec "$TEST_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(wrapper, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_REAL_GIT", realGit)
	out, err := exec.Command(bin, "-C", root, "file", "XR-004", "-m", "docs(tasks): XR-004 карточка", "--clean-commit").CombinedOutput()
	if err == nil || !strings.Contains(string(out), card) {
		t.Errorf("ожидал отказ с путём карточки: %v\n%s", err, out)
	}
	if head := gitOut(t, root, "rev-parse", "HEAD"); head != base {
		t.Errorf("конфликтное создание сдвинуло HEAD с %s на %s", base, head)
	}
	if got, err := os.ReadFile(filepath.Join(root, card)); err != nil || string(got) != marker+"\n" {
		t.Errorf("чужая карточка изменилась: %q, %v", got, err)
	}
}

func TestCleanBoardCommitRetriesRejectedPublication(t *testing.T) {
	bin := buildTaskctl(t)
	for _, action := range []string{"file", "move", "late edit"} {
		t.Run(action, func(t *testing.T) {
			root := setup(t)
			const id = "XR-004"
			const card = "docs/tasks/XR-004.md"
			const marker = "Ревью из журнала"
			const late = "<!-- поздняя правка карточки -->"
			args := []string{"-C", root, "move", id, "in-progress"}
			if action == "file" {
				args = []string{"-C", root, "file", id}
				if err := os.Remove(filepath.Join(root, card)); err != nil {
					t.Fatal(err)
				}
			}
			gitSetup(t, root)
			base := gitOut(t, root, "rev-parse", "HEAD")
			home, main := stage.Home(), stage.MainRoot(root)
			if action != "file" {
				if err := stage.Open(home, main, id, stage.Review, marker, time.Now().Add(-time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			args = append(args, "-m", "docs(tasks): XR-004 проверка отказа", "--clean-commit")
			t.Setenv("TEST_COMMIT_FAILURE", action)
			cleanWakeGitWrapper(t, `#!/bin/sh
if [ "$3" = commit ] && [ -n "$TEST_COMMIT_FAILURE" ]; then
    if [ "$TEST_COMMIT_FAILURE" = "late edit" ]; then
        printf '\n%s\n' '<!-- поздняя правка карточки -->' >> "$2/docs/tasks/XR-004.md" || exit
    fi
    exit 1
fi
exec "$TEST_REAL_GIT" "$@"
`)
			if out, err := exec.Command(bin, args...).CombinedOutput(); err == nil {
				t.Fatalf("ожидал отказ публикации: %s", out)
			}
			if head := gitOut(t, root, "rev-parse", "HEAD"); head != base {
				t.Errorf("отказ сдвинул HEAD с %s на %s", base, head)
			}
			if action == "late edit" {
				if data, err := os.ReadFile(filepath.Join(root, card)); err != nil || !strings.Contains(string(data), late) {
					t.Errorf("при отказе исчезла поздняя правка: %q, %v", data, err)
				}
				if got := sectOf(t, root, id); got != SectInProgress {
					t.Errorf("при конфликте откатил часть рабочего состояния: %s", got)
				}
				return
			}
			if status := gitOut(t, root, "status", "--porcelain", "--", "docs"); status != "" {
				t.Errorf("отказ оставил правки доски, карточки или плана: %s", status)
			}
			if action == "move" {
				record, err := stage.Load(stage.Path(home, main, id))
				if err != nil || len(record.Stages) != 1 || record.Stages[0].Note != marker {
					t.Errorf("отказ потерял этап: %+v, %v", record, err)
				}
			}
			t.Setenv("TEST_COMMIT_FAILURE", "")
			if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
				t.Fatalf("повтор после отказа: %v\n%s", err, out)
			}
			if status := gitOut(t, root, "status", "--porcelain", "--", "docs"); status != "" {
				t.Errorf("повтор оставил рабочие правки: %s", status)
			}
			if head := gitOut(t, root, "rev-parse", "HEAD"); head == base {
				t.Error("повтор не создал коммит")
			}
			if action == "move" {
				if got := gitOut(t, root, "show", "HEAD:"+card); strings.Count(got, marker) != 1 {
					t.Errorf("этап потерялся или повторился в карточке: %s", got)
				}
				if _, err := os.Stat(stage.Path(home, main, id)); !os.IsNotExist(err) {
					t.Errorf("успех оставил перенесённый пакет этапов: %v", err)
				}
			}
		})
	}
}

func TestCommitRetriesBusyIndexOnAdd(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		wantCalls string
	}{
		{"transient", "add\nadd\ncommit\n"},
		{"persistent", "add\nadd\nadd\nadd\n"},
		{"unrelated", "add\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := setup(t)
			gitSetup(t, root)
			if err := os.WriteFile(filepath.Join(root, "stray.txt"), []byte("чужая правка\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitOut(t, root, "add", "stray.txt")
			const script = `#!/bin/sh
case "$3" in add|commit) printf '%s\n' "$3" >> "$2/.git/test-git-calls";; esac
if [ "$3" = add ] && [ ! -e "$2/.git/test-first-add" ]; then
    if [ "$TEST_INDEX_LOCK" = unrelated ]; then
        echo "fatal: Unable to create '$2/.git/other.lock': File exists." >&2
        exit 128
    fi
    touch "$2/.git/test-first-add" || exit
    printf '%s\n' 'чужой замок' > "$2/.git/index.lock" || exit
    "$TEST_REAL_GIT" "$@"
    result=$?
    if [ "$TEST_INDEX_LOCK" = transient ]; then rm "$2/.git/index.lock" || exit; fi
    exit "$result"
fi
exec "$TEST_REAL_GIT" "$@"
`
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_REAL_GIT", realGit)
			t.Setenv("TEST_INDEX_LOCK", tc.name)
			_, err := cmdMove(root, "XR-005", SectBlocked, "ждём ответа", CommitOpts{Msg: "docs(tasks): XR-005 ждёт ответа"})
			if tc.name == "transient" {
				if err != nil {
					t.Fatalf("переход после освобождения индекса: %v", err)
				}
				if status := gitOut(t, root, "status", "--porcelain", "docs"); status != "" {
					t.Fatalf("после перехода осталась незакоммиченная правка:\n%s", status)
				}
			} else if tc.name == "unrelated" {
				if err == nil || !strings.Contains(err.Error(), "other.lock") {
					t.Fatalf("посторонняя ошибка add не передана вызывающему коду: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), "index.lock") {
					t.Fatalf("переход с занятым индексом: %v", err)
				}
				lock, err := os.ReadFile(filepath.Join(root, ".git", "index.lock"))
				if err != nil || string(lock) != "чужой замок\n" {
					t.Fatalf("чужой замок изменился: %q, %v", lock, err)
				}
			}
			if staged := gitOut(t, root, "diff", "--cached", "--name-only"); staged != "stray.txt" {
				t.Fatalf("состав индекса изменился: %q", staged)
			}
			calls, err := os.ReadFile(filepath.Join(root, ".git", "test-git-calls"))
			if err != nil || string(calls) != tc.wantCalls {
				t.Fatalf("вызовы git: %q, ошибка %v, жду %q", calls, err, tc.wantCalls)
			}
		})
	}
}

func TestCloseCommitIncludesRename(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	p := CloseParams{ID: "XR-005", Date: "2026-07-08", Commit: CommitOpts{Msg: "docs(tasks): XR-005 закрыта"}}
	if _, err := cmdClose(root, p); err != nil {
		t.Fatal(err)
	}
	files := gitOut(t, root, "show", "--name-status", "--pretty=", "-M")
	for _, want := range []string{"docs/TASKS.md", "docs/TASKS-archive.md", "tasks/archive/2026/XR-005.md"} {
		if !strings.Contains(files, want) {
			t.Errorf("в коммите нет %s:\n%s", want, files)
		}
	}
	if st := gitOut(t, root, "status", "--porcelain", "docs"); st != "" {
		t.Fatalf("после close -m в docs/ осталось незакоммиченное: %q", st)
	}
}

// TestFileIdempotentSkipsEmptyCommit: холостой второй вызов file возвращается
// раньше c.apply, поэтому с -m и --push он не плодит пустой коммит и не падает
// на «git commit» без изменений (тот отдаёт код 1 сам по себе).
func TestFileIdempotentSkipsEmptyCommit(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	if _, err := cmdFile(root, "XR-001", CommitOpts{Msg: "docs(tasks): XR-001 файл"}); err != nil {
		t.Fatal(err)
	}
	head1 := gitOut(t, root, "rev-parse", "HEAD")

	msg, err := cmdFile(root, "XR-001", CommitOpts{Msg: "docs(tasks): XR-001 файл", Push: true})
	if err != nil {
		t.Fatalf("холостой file с -m/--push не должен падать: %v", err)
	}
	if !strings.Contains(msg, "уже есть и файл, и ссылка") {
		t.Fatalf("сообщение: %q", msg)
	}
	if strings.Contains(msg, ", коммит ") {
		t.Fatalf("холостой вызов не должен коммитить: %q", msg)
	}
	head2 := gitOut(t, root, "rev-parse", "HEAD")
	if head1 != head2 {
		t.Fatalf("холостой вызов создал новый коммит: %s -> %s", head1, head2)
	}
}

// TestCommitMsgRejectsFlagValue: flag.StringVar берёт значением -m следующий
// аргумент, даже если тот сам флаг, поэтому вызов «... -m --push» даёт
// Msg "--push", а сам --push остаётся невыставленным. validate отбивает такое
// до записи на диск: иначе коммит получал бы subject "--push", пуш молча
// пропадал, и доска отставала от origin.
func TestCommitMsgRejectsFlagValue(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	before, _ := os.ReadFile(boardPath(root))
	head0 := gitOut(t, root, "rev-parse", "HEAD")
	_, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{Msg: "--push"})
	if err == nil {
		t.Fatal("значение -m, начинающееся с дефиса, должно отбиваться")
	}
	if after, _ := os.ReadFile(boardPath(root)); string(after) != string(before) {
		t.Fatal("доска изменилась при отбитом -m")
	}
	if head1 := gitOut(t, root, "rev-parse", "HEAD"); head1 != head0 {
		t.Fatalf("отбитый -m создал коммит: %s -> %s", head0, head1)
	}
}

// TestCommitOptsValidate: границы проверки -m. Дефис в начале это проглоченный
// флаг (отказ), дефис в середине текста и рабочие формы с пушем проходят.
func TestCommitOptsValidate(t *testing.T) {
	cases := []struct {
		name string
		c    CommitOpts
		ok   bool
	}{
		{"пустое сообщение", CommitOpts{}, true},
		{"рабочее сообщение", CommitOpts{Msg: "docs(tasks): XR-004 в работу"}, true},
		{"дефис в середине текста", CommitOpts{Msg: "docs: -Werror потушен"}, true},
		{"-m --push проглочен", CommitOpts{Msg: "--push"}, false},
		{"-m -x проглочен", CommitOpts{Msg: "-x"}, false},
		{"--push без -m", CommitOpts{Push: true}, false},
		{"рабочее сообщение с пушем", CommitOpts{Msg: "docs: правка", Push: true}, true},
	}
	for _, tc := range cases {
		err := tc.c.validate()
		if tc.ok && err != nil {
			t.Errorf("%s: ждал успех, получил %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: ждал отказ, получил успех", tc.name)
		}
	}
}

func TestPush(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	// --push без -m отбивается до записи на диск.
	before, _ := os.ReadFile(boardPath(root))
	if _, err := cmdMove(root, "XR-004", SectCheck, "", CommitOpts{Push: true}); err == nil {
		t.Fatal("--push без -m должен падать")
	}
	if after, _ := os.ReadFile(boardPath(root)); string(after) != string(before) {
		t.Fatal("доска изменилась при отбитом --push")
	}
	remote := t.TempDir()
	gitOut(t, remote, "init", "-q", "--bare", "-b", "main")
	gitOut(t, root, "remote", "add", "origin", remote)
	gitOut(t, root, "push", "-q", "-u", "origin", "main")
	giveScenario(t, root, "XR-004")
	markRehearsed(t, root)
	c := CommitOpts{Msg: "docs(tasks): XR-004 в Check", Push: true}
	if _, err := cmdMove(root, "XR-004", SectCheck, "", c); err != nil {
		t.Fatal(err)
	}
	if subj := gitOut(t, remote, "log", "-1", "--pretty=%s"); subj != "docs(tasks): XR-004 в Check" {
		t.Fatalf("коммит не доехал до remote: %q", subj)
	}
}

// reviewJournal кладёт журнал чужого ревью рядом с файлом задачи: так его
// оставляют `review draft` и `publish` к моменту закрытия строки.
func reviewJournal(t *testing.T, root, id string) {
	t.Helper()
	body := "# Замечания ревью " + id + "\n\n" +
		"- MR: https://gl.example.com/group/proj/-/merge_requests/42\n" +
		"- ревью до: a1b2c3d\n- уровень: 2\n\n## Замечание 1\n\n" +
		"- метка: issue\n- состояние: снято, тред d1, MR закрыт\n\nворота merge не видят раздел\n"
	if err := os.WriteFile(reviewDraftAbs(root, id), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCloseCommitCarriesReviewJournal: журнал чужого ревью уезжает в архив
// вместе с файлом задачи, и его переименование обязано войти в коммит
// закрытия. Без своего пути в pathspec `git commit -- <пути>` переименование
// остаётся в индексе, дерево доски стоит грязным, и следующий merge отбивается
// предполётом (хвост DK-758, починен DK-759).
func TestCloseCommitCarriesReviewJournal(t *testing.T) {
	root := setup(t)
	reviewJournal(t, root, "XR-005")
	gitSetup(t, root)
	p := CloseParams{ID: "XR-005", Date: "2026-07-08", Commit: CommitOpts{Msg: "docs(tasks): XR-005 закрыта"}}
	if _, err := cmdClose(root, p); err != nil {
		t.Fatal(err)
	}
	files := gitOut(t, root, "show", "--name-status", "--pretty=", "-M")
	for _, want := range []string{"docs/tasks/XR-005.review.md", "docs/tasks/archive/2026/XR-005.review.md"} {
		if !strings.Contains(files, want) {
			t.Errorf("в коммите закрытия нет %s:\n%s", want, files)
		}
	}
	if st := gitOut(t, root, "status", "--porcelain"); st != "" {
		t.Fatalf("после close -m дерево не чистое: %q", st)
	}
}

// TestCloseCommitWithoutJournalUnchanged: у задачи без чужого ревью закрытие
// осталось прежним. Пути журнала в pathspec появляются только там, где журнал
// был, иначе `git commit` падал бы на несуществующем пути.
func TestCloseCommitWithoutJournalUnchanged(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	p := CloseParams{ID: "XR-005", Date: "2026-07-08", Commit: CommitOpts{Msg: "docs(tasks): XR-005 закрыта"}}
	if _, err := cmdClose(root, p); err != nil {
		t.Fatal(err)
	}
	files := gitOut(t, root, "show", "--name-status", "--pretty=", "-M")
	if strings.Contains(files, ".review.md") {
		t.Errorf("в коммите закрытия взялся журнал ревью:\n%s", files)
	}
	if st := gitOut(t, root, "status", "--porcelain"); st != "" {
		t.Fatalf("после close -m дерево не чистое: %q", st)
	}
}

// TestPushSetsUpstreamOnFreshBranch: ветка задачи заводится свежей, upstream у
// неё нет ни у кого, и голый git push на такой ветке отказывает «no upstream».
// Коммиты ревью оставались локальными и вылезали конфликтом ребейза (DK-597),
// поэтому --push ставит upstream сам и говорит об этом строкой вывода.
func TestPushSetsUpstreamOnFreshBranch(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	remote := t.TempDir()
	gitOut(t, remote, "init", "-q", "--bare", "-b", "main")
	gitOut(t, root, "remote", "add", "origin", remote)
	gitOut(t, root, "push", "-q", "-u", "origin", "main")
	gitOut(t, root, "checkout", "-q", "-b", "xr-005")
	if _, err := cmdReviewAdd(root, "XR-005", "гонка в close", "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	c := CommitOpts{Msg: "docs(tasks): XR-005 замечание ревью", Push: true}
	msg, err := cmdReviewResolve(root, "XR-005", 1, "fixed", "", c)
	if err != nil {
		t.Fatalf("review resolve --push на ветке без upstream: %v", err)
	}
	if !strings.Contains(msg, "upstream") {
		t.Fatalf("про поставленный upstream в выводе не сказано: %q", msg)
	}
	if subj := gitOut(t, remote, "log", "-1", "--pretty=%s", "xr-005"); subj != c.Msg {
		t.Fatalf("коммит не доехал до remote: %q", subj)
	}
	if up := gitOut(t, root, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); up != "origin/xr-005" {
		t.Fatalf("upstream ветки: %q", up)
	}
}

// TestPushKeepsExistingUpstream: у ветки с готовым upstream пуш остаётся
// прежним, лишней правки конфигурации и лишних слов в выводе нет.
func TestPushKeepsExistingUpstream(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	remote := t.TempDir()
	gitOut(t, remote, "init", "-q", "--bare", "-b", "main")
	gitOut(t, root, "remote", "add", "origin", remote)
	gitOut(t, root, "push", "-q", "-u", "origin", "main")
	if _, err := cmdReviewAdd(root, "XR-005", "гонка в close", "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	c := CommitOpts{Msg: "docs(tasks): XR-005 замечание ревью", Push: true}
	msg, err := cmdReviewResolve(root, "XR-005", 1, "fixed", "", c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg, "upstream") {
		t.Fatalf("upstream был на месте, а команда о нём говорит: %q", msg)
	}
	if subj := gitOut(t, remote, "log", "-1", "--pretty=%s", "main"); subj != c.Msg {
		t.Fatalf("коммит не доехал до remote: %q", subj)
	}
}
