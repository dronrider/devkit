package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/uigate"
)

func TestUIConsoleDelivery(t *testing.T) {
	board := setup(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	code, remote, reader := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(code, "README.md"), "# Тестовый проект\n")
	gitSetup(t, code)
	gitOut(t, code, "config", "devkit.local", board)
	base := gitOut(t, code, "rev-parse", "HEAD")
	gitOut(t, remote, "init", "--bare", "-q", "-b", "main")
	gitOut(t, code, "remote", "add", "project", "file://"+remote)
	gitOut(t, code, "push", "-q", "project", "main")
	gitOut(t, reader, "clone", "-q", "file://"+remote, ".")

	bin := os.Getenv("DEVKIT_TASKCTL_ARTIFACT")
	if bin == "" {
		bin = filepath.Join(t.TempDir(), "taskctl")
		build := exec.Command("go", "build", "-o", bin, ".")
		build.Env = append(os.Environ(), "GOWORK=off")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("сборка taskctl: %v\n%s", err, out)
		}
	}
	const task = "XR-005"
	const first, second, style = "design/offer's first.html", "design/second.html", "design/assets/style.css"
	const preview = "<link rel=stylesheet href=assets/style.css><button id=confirm data-edition=canonical>Подтвердить</button>"
	const revised = "<link rel=stylesheet href=assets/style.css><button id=confirm>Оплатить</button>"
	const secondPreview = "<link rel=stylesheet href=assets/style.css><a id=details>Детали заказа</a>"
	const resource = "button { color: navy; }"
	run := func(status int, args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, append([]string{"-C", code}, args...)...).CombinedOutput()
		if status == 0 && err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if status != 0 {
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != status {
				t.Fatalf("%v: ожидался код %d, получено %v\n%s", args, status, err, out)
			}
		}
		return string(out)
	}
	contains := func(out, want string) {
		t.Helper()
		if !strings.Contains(out, want) {
			t.Fatalf("ожидалось %q в выводе\n%s", want, out)
		}
	}
	classify := func(content string) string {
		t.Helper()
		write(filepath.Join(code, first), content)
		gitOut(t, code, "add", "design", ".gitattributes")
		gitOut(t, code, "commit", "-qm", "Редакция макетов")
		commit := gitOut(t, code, "rev-parse", "HEAD")
		config := uigate.Classification{
			Version: 1, Role: uigate.Implementation, Basis: uigate.Design,
			Subject: &uigate.Subject{
				Summary:     "Экран заказа",
				Scenarios:   map[string]string{"order": "Покупатель открывает заказ"},
				Elements:    map[string]string{"confirm": "Кнопка", "details": "Ссылка"},
				Constraints: map[string]string{"contrast": "Сохранить контраст"},
				Consumers:   map[string]string{"order": "Покупатель"},
				Changes:     map[string]string{"action": "Добавить действия для заказа"},
			},
			Material: &uigate.Material{
				Commit: commit, Files: []string{first, second, style},
				Elements: map[string]string{"confirm": first + "#confirm", "details": second + "#details"},
				View:     "Откройте " + first + " и " + second + " в браузере",
			},
		}
		raw, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(board, "classification.json")
		write(path, string(raw))
		run(0, "ui", "set", task, "--file", path)
		return commit
	}
	deliver := func(status int) string {
		t.Helper()
		return run(status, "ui", "deliver", task, "--remote", "project")
	}
	present := func(status int) string {
		t.Helper()
		return run(status, "decide", task, "--ui-present", "--ui-remote", "project", "--json")
	}
	answer := func(status int, snapshot string) {
		t.Helper()
		run(status, "decide", task, "--ui-answer", snapshot, "--ui-verdict", "approve",
			"--source", "Ответ читателя с другого компьютера", "--by", "человек", "Я открыл оба макета и согласен")
	}
	parse := func(out, commit string) uigate.Snapshot {
		t.Helper()
		var shown uigate.Snapshot
		if err := json.Unmarshal([]byte(out), &shown); err != nil || shown.Classification.Material == nil ||
			shown.ID == "" || shown.Classification.Material.Commit != commit {
			t.Fatalf("снимок коммита %s: %v\n%s", commit, err, out)
		}
		return shown
	}
	tag := func(commit string) string { return "refs/tags/devkit-ui/" + task + "/" + commit }
	view := func(instructions string, success bool) string {
		t.Helper()
		_, rest, ok := strings.Cut(instructions, "\n\ngit fetch ")
		if !ok {
			t.Fatalf("нет команд просмотра\n%s", instructions)
		}
		script, _, _ := strings.Cut(rest, "\n\n")
		cmd := exec.Command("sh", "-c", "git fetch "+script)
		cmd.Dir = reader
		out, err := cmd.CombinedOutput()
		if (err == nil) != success {
			t.Fatalf("команды просмотра дали %v\n%s\n%s", err, script, out)
		}
		if !success {
			return ""
		}
		_, dir, found := strings.Cut(strings.TrimSpace(string(out)), "Каталог с макетами ")
		if !found || !strings.HasPrefix(dir, "devkit-ui-"+task+"-") {
			t.Fatalf("нет каталога с макетами\n%s", out)
		}
		return filepath.Join(reader, dir)
	}
	read := func(root, path, want string) {
		t.Helper()
		out, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(out) != want {
			t.Fatalf("файл %s: %q, %v", path, out, err)
		}
	}

	if err := os.MkdirAll(filepath.Join(code, "design", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(code, second), secondPreview)
	write(filepath.Join(code, style), resource)
	write(filepath.Join(code, "design", "unlisted.txt"), "Файл вне комплекта")
	write(filepath.Join(code, ".gitattributes"), "*.html filter=uidelivery\n")
	gitOut(t, reader, "config", "filter.uidelivery.smudge", "sed s/canonical/filtered/g")
	old := classify(preview)
	card := readTask(t, board, task)
	contains(run(1, "ui", "check", task), "consent-required")
	contains(present(1), "taskctl ui deliver")
	if readTask(t, board, task) != card || gitOut(t, remote, "tag", "--list") != "" {
		t.Fatal("проверка предъявления до доставки изменила карточку или удалённый репозиторий")
	}
	if cmd := exec.Command("git", "-C", reader, "cat-file", "-e", old); cmd.Run() == nil {
		t.Fatal("макеты попали в копию получателя до доставки")
	}
	firstDelivery := deliver(0)
	away := filepath.Join(t.TempDir(), "нет-репозитория")
	gitOut(t, code, "remote", "set-url", "--push", "project", "file://"+away)
	if got := deliver(0); got != firstDelivery {
		t.Fatalf("повтор доступной доставки изменил вывод\n%s", got)
	}
	gitOut(t, code, "remote", "set-url", "--push", "project", "file://"+remote)
	if readTask(t, board, task) != card || gitOut(t, remote, "rev-parse", "main") != base {
		t.Fatal("доставка изменила карточку или основную ветку")
	}
	oldDir := view(firstDelivery, true)
	read(oldDir, first, preview)
	read(oldDir, second, secondPreview)
	read(oldDir, style, resource)
	if _, err := os.Stat(filepath.Join(oldDir, "design", "unlisted.txt")); !os.IsNotExist(err) {
		t.Fatalf("файл вне комплекта попал в каталог выдачи: %v", err)
	}
	filteredTree := filepath.Join(reader, "filtered")
	gitOut(t, reader, "worktree", "add", "--detach", filteredTree, old)
	read(filteredTree, first, strings.ReplaceAll(preview, "canonical", "filtered"))
	shown := parse(present(0), old)
	answer(0, shown.ID)
	contains(run(0, "ui", "check", task), "design-approved")
	t.Log("Получены два макета и общий ресурс до слияния. Фильтр Git изменил обычный checkout, байты выдачи совпали с коммитом")

	current := classify(revised)
	card = readTask(t, board, task)
	contains(run(1, "ui", "check", task), "material-changed")
	gitOut(t, code, "remote", "set-url", "project", "file://"+away)
	contains(deliver(1), "Проверьте доступность удалённого репозитория")
	contains(present(1), "Проверьте доступность удалённого репозитория")
	contains(run(1, "ui", "check", task), "material-changed")
	answer(1, shown.ID)
	if readTask(t, board, task) != card {
		t.Fatal("при недоступной доставке изменился снимок или ответ")
	}
	gitOut(t, code, "remote", "set-url", "project", "file://"+remote)
	otherRemote := t.TempDir()
	gitOut(t, otherRemote, "init", "--bare", "-q")
	gitOut(t, code, "remote", "set-url", "--push", "project", "file://"+otherRemote)
	contains(deliver(1), "Выберите другой настроенный удалённый репозиторий проекта")
	if gitOut(t, otherRemote, "tag", "--list") != "" {
		t.Fatal("тег отправлен в другой репозиторий")
	}
	gitOut(t, code, "remote", "set-url", "--push", "project", "file://"+remote)
	gitOut(t, remote, "config", "receive.hideRefs", "refs/tags/devkit-ui")
	contains(deliver(1), "Проверьте право отправки тегов")
	if readTask(t, board, task) != card {
		t.Fatal("при отказе публикации изменилась карточка")
	}
	gitOut(t, remote, "config", "--unset", "receive.hideRefs")
	newDelivery := deliver(0)
	read(view(newDelivery, true), first, revised)
	updated := parse(present(0), current)
	if updated.ID == shown.ID {
		t.Fatal("изменение комплекта не изменило снимок")
	}
	answer(1, shown.ID)
	answer(0, updated.ID)
	contains(run(0, "ui", "check", task), "design-approved")
	t.Log("Потеря доступа сохранила карточку, после восстановления согласована новая редакция")

	anotherDir := view(firstDelivery, true)
	if anotherDir == oldDir {
		t.Fatal("повторное открытие использовало существующий каталог")
	}
	read(oldDir, first, preview)
	read(anotherDir, first, preview)
	if got := gitOut(t, remote, "rev-parse", tag(old)); got != old {
		t.Fatalf("прежний тег изменился: %s", got)
	}

	gitOut(t, remote, "update-ref", tag(current), old)
	card = readTask(t, board, task)
	contains(deliver(1), "Восстановите исходный тег")
	contains(present(1), "Восстановите исходный тег")
	if got := gitOut(t, remote, "rev-parse", tag(current)); got != old || readTask(t, board, task) != card {
		t.Fatal("при конфликте изменился тег или снимок")
	}
	view(newDelivery, false)
	t.Log("Старая редакция открывается повторно. Подмена тега обнаруживается и у отправителя, и у получателя")

	currentConfig := filepath.Join(board, "current-classification.json")
	nextConfig := filepath.Join(board, "classification.json")
	if err := os.Rename(nextConfig, currentConfig); err != nil {
		t.Fatal(err)
	}
	next := classify("<button id=confirm>Продолжить</button>")
	gitOut(t, code, "checkout", "--detach", "-q", current)
	run(0, "ui", "set", task, "--file", currentConfig)
	gitOut(t, remote, "update-ref", "-d", tag(current))

	t.Setenv("DEVKIT_UI_TEST_COMMIT", next)
	t.Setenv("DEVKIT_UI_TEST_TASKCTL", bin)
	t.Setenv("DEVKIT_UI_TEST_CLASSIFICATION", nextConfig)
	hook := `#!/bin/sh
git checkout --detach -q "$DEVKIT_UI_TEST_COMMIT" &&
exec "$DEVKIT_UI_TEST_TASKCTL" ui set XR-005 --file "$DEVKIT_UI_TEST_CLASSIFICATION"
`
	if err := os.WriteFile(filepath.Join(code, ".git", "hooks", "pre-push"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	read(view(deliver(0), true), first, revised)
	contains(present(1), tag(next))
}

func TestUIConsoleDeliveryPathCollisions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := t.TempDir()
	const first, second = "<p>Первый макет</p>", "<p>Второй макет</p>"
	for name, content := range map[string]string{"first.html": first, "second.html": second} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitSetup(t, repo)
	gitOut(t, repo, "config", "core.ignorecase", "false")
	firstBlob := gitOut(t, repo, "rev-parse", "HEAD:first.html")
	secondBlob := gitOut(t, repo, "rev-parse", "HEAD:second.html")
	cases := []struct {
		name, first, second string
	}{
		{"files", "design/offer's first.html", "design/OFFER'S FIRST.HTML"},
		{"directories", "layouts/small/first.html", "layouts/SMALL/second.html"},
		{"file-before-directory", "views/asset", "views/ASSET/second.html"},
		{"directory-before-file", "screens/sample/first.html", "screens/SAMPLE"},
	}
	for _, tc := range cases {
		gitOut(t, repo, "update-index", "--add", "--cacheinfo", "100644", firstBlob, tc.first)
		gitOut(t, repo, "update-index", "--add", "--cacheinfo", "100644", secondBlob, tc.second)
	}
	tree := gitOut(t, repo, "write-tree")
	commit := gitOut(t, repo, "commit-tree", tree, "-m", "Разные Git-пути макетов")
	ref := "refs/tags/devkit-ui/XR-005/" + commit
	gitOut(t, repo, "update-ref", ref, commit)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader := t.TempDir()
			gitOut(t, reader, "clone", "-q", "--no-tags", "file://"+repo, ".")
			probe := filepath.Join(reader, "case-probe")
			if err := os.WriteFile(probe, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			_, probeErr := os.Stat(filepath.Join(reader, "CASE-PROBE"))
			if probeErr != nil && !os.IsNotExist(probeErr) {
				t.Fatal(probeErr)
			}
			caseInsensitive := probeErr == nil

			delivery := uiDelivery{
				task: "XR-005", remote: "origin", commit: commit, ref: ref,
				files: []string{tc.first, tc.second},
			}
			_, script, _ := strings.Cut(delivery.instructions(), "\n\n")
			cmd := exec.Command("sh", "-c", script)
			cmd.Dir = reader
			out, err := cmd.CombinedOutput()
			if caseInsensitive {
				if err == nil || !strings.Contains(string(out), "Коллизия путей") ||
					strings.Contains(string(out), "Каталог с макетами") {
					t.Fatalf("ожидался отказ при совпадении путей на диске, получено %v\n%s", err, out)
				}
			} else if err != nil || !strings.Contains(string(out), "Каталог с макетами") {
				t.Fatalf("на регистрозависимом диске оба пути должны остаться доступны: %v\n%s", err, out)
			}
			dirs, err := filepath.Glob(filepath.Join(reader, "devkit-ui-*"))
			if err != nil || len(dirs) != 1 {
				t.Fatalf("ожидался один каталог выдачи, получено %v, %v", dirs, err)
			}
			got, err := os.ReadFile(filepath.Join(dirs[0], tc.first))
			if err != nil || string(got) != first {
				t.Fatalf("первый файл в каталоге выдачи изменился: %q, %v", got, err)
			}
			if !caseInsensitive {
				got, err := os.ReadFile(filepath.Join(dirs[0], tc.second))
				if err != nil || string(got) != second {
					t.Fatalf("второй файл в каталоге выдачи отличается: %q, %v", got, err)
				}
			}
			t.Logf("регистронезависимый диск: %t", caseInsensitive)
		})
	}
}
