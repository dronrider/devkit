package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrdinaryFirstDeploymentResumesPublication(t *testing.T) {
	for _, outcome := range []string{"installed", "unknown"} {
		for _, permission := range []string{"push", "autonomous"} {
			t.Run(outcome+"/"+permission, func(t *testing.T) {
				firstDeploymentResumesPublication(t, outcome, permission)
			})
		}
	}
}

func firstDeploymentResumesPublication(t *testing.T, outcome, permission string) {
	t.Helper()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	firstDeployMoveFixture(t)
	taskWithScenario(t, root, "XR-003")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	dir := t.TempDir()
	armed := filepath.Join(dir, "deny-push")
	evidence := filepath.Join(dir, "outcome-before-push")
	journal := filepath.Join(root, ".git/devkit/first-deploy-result.json")
	hook := fmt.Sprintf("#!/bin/sh\n[ -f %q ] || exit 0\ncp %q %q\necho 'результат временно запрещён сервером' >&2\nexit 1\n",
		armed, journal, evidence)
	if err := os.WriteFile(filepath.Join(root, ".git/hooks/pre-push"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	deploy := fmt.Sprintf("touch %q", armed)
	if outcome == "unknown" {
		deploy += "; exit 27"
	}
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: deploy})
	if err == nil || !strings.Contains(err.Error(), "результат временно запрещён сервером") {
		t.Fatalf("ожидался исходный отказ публикации: %v", err)
	}
	data, err := os.ReadFile(evidence)
	if err != nil {
		t.Fatalf("до первого сетевого обращения итог должен быть сохранён на диске: %v", err)
	}
	var receipt struct{ Task, SHA, Outcome string }
	if err := json.Unmarshal(data, &receipt); err != nil || receipt.Task != "XR-001" || receipt.Outcome != outcome ||
		receipt.SHA != gitT(t, origin, "rev-parse", "main") {
		t.Fatalf("запись, прочитанная хуком до отказа: %s, %v", data, err)
	}
	peer := firstDeployPeer(t, origin)
	queueBranch(t, peer, "XR-003", "xr-003-fix", "other.txt")
	next := queueJSONItems(t, peer, QueueParams{Drain: true, Push: true, Test: "true"})
	if len(next) != 1 || !next[0].Merged {
		t.Fatalf("соседний клон должен слить независимую задачу: %+v", next)
	}
	duplicate := filepath.Join(dir, "second-deploy")
	retry := fmt.Sprintf("touch %q", duplicate)
	if msg, err := cmdShip(peer, ShipParams{Drain: true, Deploy: retry}); err != nil ||
		!strings.Contains(msg, "занят одиночный выкат XR-001") {
		t.Fatalf("соседний клон должен дождаться результата: %s, %v", msg, err)
	}
	if err := os.Remove(armed); err != nil {
		t.Fatal(err)
	}
	mainBefore := gitT(t, origin, "rev-parse", "main")
	tagBefore := gitT(t, origin, "rev-parse", "deployed")
	if _, err := cmdShip(root, ShipParams{ResolveFirst: "XR-003", Outcome: "not-installed", Push: true}); err == nil ||
		!strings.Contains(err.Error(), "сверенный исход XR-001") {
		t.Fatalf("явная сверка другой задачи должна быть отклонена: %v", err)
	}
	if gitT(t, origin, "rev-parse", "main") != mainBefore {
		t.Fatal("сверка другой задачи изменила origin")
	}
	if msg, err := cmdShip(root, ShipParams{Drain: true, Deploy: retry}); err != nil ||
		!strings.Contains(msg, "ждёт --push или autonomous=true") {
		t.Fatalf("повтор без разрешения: %s, %v", msg, err)
	}
	if _, err := os.Stat(journal); err != nil ||
		gitT(t, origin, "rev-parse", "main") != mainBefore || gitT(t, origin, "rev-parse", "deployed") != tagBefore {
		t.Fatalf("без разрешения нужно сохранить журнал и обе удалённые ссылки: %v", err)
	}
	approved := ShipParams{Drain: true, Push: true, Deploy: retry}
	if permission == "autonomous" {
		write(t, root, ".devkit/deploy.local", "deploy = "+retry+"\nautonomous = true\n")
		approved = ShipParams{Drain: true}
	}
	if msg, err := cmdShip(root, approved); err != nil ||
		!strings.Contains(msg, "результат первого выката опубликован") {
		t.Fatalf("штатный повтор в исходном клоне: %s, %v", msg, err)
	}
	if _, err := os.Stat(duplicate); !os.IsNotExist(err) {
		t.Fatalf("восстановление запустило установку: %v", err)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("завершённая запись журнала не снята: %v", err)
	}
	card := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
	if outcome == "installed" {
		if !strings.Contains(card, "- подтверждён первый выкат "+receipt.SHA) ||
			gitT(t, origin, "rev-parse", "deployed") != receipt.SHA {
			t.Fatalf("подтверждённая установка потеряна: %s", card)
		}
	} else if !strings.Contains(card, "- требуется сверка первого выката ") {
		t.Fatalf("неизвестный исход должен ждать сверки: %s", card)
	}
	gitT(t, origin, "cat-file", "-e", "main:other.txt")
}

func TestOrdinaryFirstDeploymentCanConfirmAfterJournalWriteFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod не запрещает запись суперпользователю")
	}
	for _, outcome := range []string{"installed", "unknown"} {
		for _, permission := range []string{"push", "autonomous"} {
			t.Run(outcome+"/"+permission, func(t *testing.T) {
				firstDeploymentCanConfirmAfterJournalWriteFailure(t, outcome, permission)
			})
		}
	}
}

func TestOrdinaryFirstDeploymentHandsOffWhenJournalCannotStart(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	path := filepath.Join(root, ".git/devkit/first-deploy-result.json")
	hook := fmt.Sprintf("#!/bin/sh\nmkdir -p %q\n", path)
	if err := os.WriteFile(filepath.Join(root, ".git/hooks/pre-push"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "installed")
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: fmt.Sprintf("touch %q", marker)})
	if err == nil || !strings.Contains(err.Error(), "установка не запускалась, задача передана в поезд") {
		t.Fatalf("без записи начала установка запрещена: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("установка не должна запускаться: %v", err)
	}
	card := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
	if !strings.Contains(card, "- начало первого выката ") || strings.Contains(card, "- одиночный выкат от ") {
		t.Fatalf("в origin должна появиться передача в поезд: %s", card)
	}
}

func firstDeploymentCanConfirmAfterJournalWriteFailure(t *testing.T, outcome, permission string) {
	t.Helper()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	firstDeployMoveFixture(t)
	taskWithScenario(t, root, "XR-003")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	journalDir := filepath.Join(root, ".git/devkit")
	if err := os.MkdirAll(journalDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(journalDir, 0755) })
	deploy := fmt.Sprintf("chmod 500 %q", journalDir)
	verified := "installed"
	if outcome == "unknown" {
		deploy += "; exit 27"
		verified = "not-installed"
	}
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: deploy})
	if err == nil || !strings.Contains(err.Error(), "не сохран") {
		t.Fatalf("результат команды должен сообщить отказ журнала: %v", err)
	}
	if err := os.Chmod(journalDir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(journalDir, "first-deploy-result.json")
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `"Outcome":"installing"`) {
		t.Fatalf("должна сохраниться исходная запись установки: %s, %v", data, err)
	}
	peer := firstDeployPeer(t, origin)
	queueBranch(t, peer, "XR-003", "xr-003-fix", "other.txt")
	if next := queueJSONItems(t, peer, QueueParams{Drain: true, Push: true, Test: "true"}); len(next) != 1 || !next[0].Merged {
		t.Fatalf("соседняя задача должна сливаться: %+v", next)
	}
	mainBefore := gitT(t, origin, "rev-parse", "main")
	tagBefore := gitT(t, origin, "rev-parse", "deployed")
	duplicate := filepath.Join(t.TempDir(), "second-deploy")
	execute := fmt.Sprintf("touch %q", duplicate)
	if msg, err := cmdShip(peer, ShipParams{Drain: true, Deploy: execute}); err != nil ||
		!strings.Contains(msg, "занят одиночный выкат XR-001") {
		t.Fatalf("соседний клон должен ждать сверку: %s, %v", msg, err)
	}
	if msg, err := cmdShip(root, ShipParams{Drain: true, Push: true, Deploy: execute}); err != nil ||
		!strings.Contains(msg, "исход первого выката XR-001 не записан") {
		t.Fatalf("автоматический повтор до сверки: %s, %v", msg, err)
	}
	confirm := ShipParams{ResolveFirst: "XR-001", Outcome: verified}
	if _, err := cmdShip(root, confirm); err == nil || !strings.Contains(err.Error(), "ждёт --push или autonomous=true") ||
		gitT(t, origin, "rev-parse", "main") != mainBefore || gitT(t, origin, "rev-parse", "deployed") != tagBefore {
		t.Fatalf("сверка без разрешения изменила удалённое состояние: %v", err)
	}
	if permission == "autonomous" {
		write(t, root, ".devkit/deploy.local", "deploy = "+execute+"\nautonomous = true\n")
	} else {
		confirm.Push = true
	}
	if msg, err := cmdShip(root, confirm); err != nil || !strings.Contains(msg, "результат первого выката опубликован") {
		t.Fatalf("публикация результата после ручной сверки: %s, %v", msg, err)
	}
	if _, err := os.Stat(duplicate); !os.IsNotExist(err) {
		t.Fatalf("сверка не должна запускать установку: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("журнал не снят после разрешённой публикации: %v", err)
	}
	card := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
	if verified == "installed" {
		gitT(t, origin, "cat-file", "-e", "deployed:feature.txt")
		if !strings.Contains(card, "- подтверждён первый выкат ") || !strings.Contains(card, "перевод в Check отбит") {
			t.Fatalf("подтверждение и хвост Check должны доехать: %s", card)
		}
	} else if !strings.Contains(card, "- начало первого выката ") || gitT(t, origin, "rev-parse", "deployed") != tagBefore {
		t.Fatalf("если установки не было, исходная граница остаётся: %s", card)
	}
}

func TestOrdinaryFailedFirstDeploymentNeedsConfirmation(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "shipctl")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("сборка shipctl: %v\n%s", err, out)
	}
	for _, outcome := range []string{"installed", "not-installed"} {
		t.Run(outcome, func(t *testing.T) {
			root, _ := setup(t, rowInProg+rowInProg3, "")
			firstDeployMoveFixture(t)
			taskWithScenario(t, root, "XR-003")
			origin := addRemote(t, root)
			base := gitT(t, origin, "rev-parse", "main")
			queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
			if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "exit 27"}); err == nil ||
				!strings.Contains(err.Error(), "выкат упал") {
				t.Fatalf("первый выкат должен вернуть ошибку: %v", err)
			}
			peer := firstDeployPeer(t, origin)
			queueBranch(t, peer, "XR-003", "xr-003-fix", "other.txt")
			next := queueJSONItems(t, peer, QueueParams{Drain: true, Push: true, Test: "true"})
			if len(next) != 1 || !next[0].Merged || gitT(t, origin, "rev-parse", "deployed") != base {
				t.Fatalf("второй клон должен слить независимую задачу и сохранить границу: %+v", next)
			}
			marker := filepath.Join(t.TempDir(), "deployed")
			deploy := fmt.Sprintf("touch %q", marker)
			before, err := cmdShip(peer, ShipParams{Drain: true, Deploy: deploy})
			if err != nil || !strings.Contains(before, "исход первого выката XR-001 неизвестен") {
				t.Fatalf("разлив до сверки: %s, %v", before, err)
			}
			if _, err := cmdShip(peer, ShipParams{Deploy: deploy}); err == nil || !strings.Contains(err.Error(), "исход первого выката XR-001 неизвестен") {
				t.Fatalf("ручной выкат до сверки: %v", err)
			}
			write(t, peer, ".devkit/deploy.local", "deploy = "+deploy+"\n")
			confirm := exec.Command(bin, "-C", peer, "ship", "--resolve-first", "XR-001", "--outcome", outcome, "--push")
			if out, err := confirm.CombinedOutput(); err != nil {
				t.Fatalf("подтверждение %s: %v\n%s", outcome, err, out)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("подтверждение запускало выкат: %v", err)
			}
			if outcome == "installed" {
				gitT(t, origin, "cat-file", "-e", "deployed:feature.txt")
				if _, err := git(origin, "cat-file", "-e", "deployed:other.txt"); err == nil {
					t.Fatal("подтверждение одного выката захватило вторую задачу")
				}
				if _, err := cmdSmoke(peer, SmokeParams{ID: "XR-001", Push: true}); err != nil {
					t.Fatalf("smoke подтверждённой задачи: %v", err)
				}
			}
			want := "XR-001, XR-003"
			if outcome == "installed" {
				want = "XR-003"
			}
			msg, err := cmdShip(peer, ShipParams{Drain: true, Deploy: deploy})
			if err != nil || !strings.Contains(msg, "поезд выкачен ("+want+")") {
				t.Fatalf("выкат после сверки: %s, %v", msg, err)
			}
		})
	}
}

func TestOrdinaryFirstDeploymentCompletesAfterCheckPushRace(t *testing.T) {
	root, _ := setup(t, rowInProg+rowInProg3, "")
	firstDeployMoveFixture(t)
	taskWithScenario(t, root, "XR-003")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	dir := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	arm, started := filepath.Join(dir, "arm"), filepath.Join(dir, "started")
	hook := fmt.Sprintf("#!/bin/sh\n[ -f %[1]q ] || exit 0\nmv %[1]q %[2]q\nDEVKIT_TEST_DEPLOY_ORIGIN=%[3]q DEVKIT_TEST_DEPLOY_DIR=%[4]q %[5]q -test.run '^TestOrdinaryFirstDeploymentPeer$' > %[4]q/helper.log 2>&1\n", arm, started, origin, dir, bin)
	if err := os.WriteFile(filepath.Join(root, ".git", "hooks", "pre-push"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: fmt.Sprintf("touch %q", arm)})
	helper, _ := os.ReadFile(filepath.Join(dir, "helper.log"))
	if err != nil {
		t.Fatalf("публикация Check после выката: %s, %v; второй клон: %s", msg, err, helper)
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatalf("хук публикации Check не запустил второй клон: %v", err)
	}
	gitT(t, origin, "cat-file", "-e", "main:other.txt")
	gitT(t, origin, "cat-file", "-e", "deployed:feature.txt")
	if _, err := git(origin, "cat-file", "-e", "deployed:other.txt"); err == nil {
		t.Fatal("точка выката захватила независимую задачу")
	}
	peer := firstDeployPeer(t, origin)
	if _, err := cmdSmoke(peer, SmokeParams{ID: "XR-001", Push: true}); err != nil {
		t.Fatalf("первая задача должна ждать smoke в Check: %v", err)
	}
	if result, err := cmdShip(peer, ShipParams{Deploy: "true"}); err != nil || !strings.Contains(result, "поезд выкачен (XR-003)") {
		t.Fatalf("следующий выкат должен взять только XR-003: %s, %v", result, err)
	}
}

func firstDeployPeer(t *testing.T, origin string) string {
	t.Helper()
	peer := t.TempDir()
	gitT(t, peer, "clone", origin, ".")
	devkitDir(t, peer)
	gitT(t, peer, "config", "user.name", "peer")
	gitT(t, peer, "config", "user.email", "peer@test")
	return peer
}

func firstDeployMoveFixture(t *testing.T) {
	t.Helper()
	bin := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))[0]
	path := filepath.Join(bin, "taskctl")
	stub, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$3" = move ] && [ "$5" = check ] && [ "$6" != --dry-run ]; then
  python3 - "$2/docs/TASKS.md" "$4" <<'PY'
from pathlib import Path
import sys
path = Path(sys.argv[1])
board = path.read_text()
row = next(line for line in board.splitlines(keepends=True) if line.startswith("| " + sys.argv[2] + " |"))
board = board.replace(row, "", 1)
if "## Check\n\nНет.\n" in board:
    table = "| ID | Задача | Тип | P | R | Ссылка |\n|--------|--------|-----|---|---|--------|\n"
    board = board.replace("## Check\n\nНет.\n", "## Check\n\n" + table + row, 1)
else:
    board = board.replace("\n## Backlog", row + "\n## Backlog", 1)
path.write_text(board)
PY
  exit $?
fi
`
	if err := os.WriteFile(path, append([]byte(script), stub...), 0755); err != nil {
		t.Fatal(err)
	}
}
