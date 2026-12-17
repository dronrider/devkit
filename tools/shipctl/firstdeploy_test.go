package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/stage"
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
	rejected := filepath.Join(dir, "rejected-main-sha")
	journal := filepath.Join(root, ".git/devkit/first-deploy-result.json")
	hook := fmt.Sprintf(`#!/bin/sh
[ -f %q ] || exit 0
read -r ref sha target old && [ "$target" = refs/heads/main ] || exit 0
cp %q %q
printf '%%s\n' "$sha" > %q
echo 'результат временно запрещён сервером' >&2
exit 1
`, armed, journal, evidence, rejected)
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
	mainBefore := gitT(t, origin, "rev-parse", "main")
	tagBefore := gitT(t, origin, "rev-parse", "deployed")
	if outcome == "installed" {
		want := "- подтверждён первый выкат " + receipt.SHA
		local := gitT(t, root, "show", "HEAD:docs/tasks/XR-001.md")
		remote := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
		if !strings.Contains(local, want) || strings.Contains(remote, want) {
			t.Fatalf("повтор должен начаться с локального подтверждения и активной записи в origin: %s", remote)
		}
	}
	if err := os.Remove(rejected); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(root, ShipParams{Drain: true, Push: true, Deploy: retry}); err == nil ||
		!strings.Contains(err.Error(), "результат временно запрещён сервером") {
		t.Fatalf("повтор при действующем запрете должен вернуть исходный отказ: %v", err)
	}
	if outcome == "installed" {
		sha, err := os.ReadFile(rejected)
		if err != nil {
			t.Fatalf("хук должен увидеть повторную публикацию Check: %v", err)
		}
		if subject := gitT(t, root, "show", "-s", "--format=%s", strings.TrimSpace(string(sha))); subject != "docs(tasks): XR-001 в Check" {
			t.Fatalf("отклонённый коммит должен быть повтором Check через boardpush: %s", subject)
		}
	}
	if gitT(t, origin, "rev-parse", "main") != mainBefore || gitT(t, origin, "rev-parse", "deployed") != tagBefore {
		t.Fatal("при запрете запись результата и граница выката остаются в origin")
	}
	if err := os.Remove(armed); err != nil {
		t.Fatal(err)
	}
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
	firstDeploymentHandsOff(t, false)
}

func TestOrdinaryFirstDeploymentResumesRefusedHandoff(t *testing.T) {
	firstDeploymentHandsOff(t, true)
}

func firstDeploymentHandsOff(t *testing.T, denyHandoff bool) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("chmod не запрещает запись суперпользователю")
	}
	root, _ := setup(t, rowInProg+rowInProg3, "")
	firstDeployMoveFixture(t)
	taskWithScenario(t, root, "XR-003")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	dir := t.TempDir()
	journalDir := filepath.Join(root, ".git/devkit")
	path := filepath.Join(journalDir, "first-deploy-result.json")
	t.Cleanup(func() { _ = os.Chmod(journalDir, 0755) })
	captured, pushed, deny := filepath.Join(dir, "prepared"), filepath.Join(dir, "sha"), filepath.Join(dir, "deny")
	if denyHandoff {
		write(t, dir, "deny", "публикация передачи запрещена\n")
	}
	hook := fmt.Sprintf(`#!/bin/sh
set -e
if [ ! -f %[1]q ]; then
  read local_ref local_sha target_ref old_sha
  cp %[2]q %[3]q
  printf '%%s\n' "$local_sha" > %[1]q
  chmod 500 %[4]q
  exit 0
fi
if [ -f %[5]q ]; then
  cat %[5]q >&2
  exit 1
fi
`, pushed, path, captured, journalDir, deny)
	if err := os.WriteFile(filepath.Join(root, ".git/hooks/pre-push"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "installed")
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: fmt.Sprintf("touch %q", marker)})
	if err == nil || !strings.Contains(err.Error(), "установка не запускалась") {
		t.Fatalf("без перехода в installing установка запрещена: %v", err)
	}
	if err := os.Chmod(journalDir, 0755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(captured)
	if err != nil {
		t.Fatalf("хук первого пуша должен увидеть подготовку: %v", err)
	}
	sha, err := os.ReadFile(pushed)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]string
	if err := json.Unmarshal(data, &saved); err != nil || saved["Task"] != "XR-001" ||
		saved["SHA"] != strings.TrimSpace(string(sha)) || saved["Outcome"] != "prepared" {
		t.Fatalf("первому пушу предшествует журнал для того же ID и SHA: %s, %v", data, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("установка не должна запускаться: %v", err)
	}
	if denyHandoff {
		if err := os.Remove(deny); err != nil {
			t.Fatal(err)
		}
		peer := firstDeployPeer(t, origin)
		queueBranch(t, peer, "XR-003", "xr-003-fix", "other.txt")
		if next := queueJSONItems(t, peer, QueueParams{Drain: true, Push: true, Test: "true"}); len(next) != 1 || !next[0].Merged {
			t.Fatalf("соседний клон должен слить независимую задачу: %+v", next)
		}
		deploy := fmt.Sprintf("touch %q", marker)
		if msg, err := cmdShip(peer, ShipParams{Drain: true, Push: true, Deploy: deploy}); err != nil ||
			!strings.Contains(msg, "занят одиночный выкат XR-001") {
			t.Fatalf("чужой клон не может снять признак: %s, %v", msg, err)
		}
		tip := gitT(t, origin, "rev-parse", "main")
		gitT(t, root, "fetch", "origin", "main")
		for field, invalid := range map[string]string{"Task": "XR-003", "SHA": tip} {
			bad := make(map[string]string)
			for k, v := range saved {
				bad[k] = v
			}
			bad[field] = invalid
			out, err := json.Marshal(bad)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, out, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := cmdShip(root, ShipParams{Drain: true, Push: true, Deploy: deploy}); err == nil ||
				!strings.Contains(err.Error(), "не соответствуют подготовленному SHA") || gitT(t, origin, "rev-parse", "main") != tip {
				t.Fatalf("повреждённое поле %s не должно допускать публикацию: %v", field, err)
			}
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if msg, err := cmdShip(root, ShipParams{Drain: true, Deploy: deploy}); err != nil ||
			!strings.Contains(msg, "ждёт --push или autonomous=true") || gitT(t, origin, "rev-parse", "main") != tip {
			t.Fatalf("передача без разрешения: %s, %v", msg, err)
		}
		if msg, err := cmdShip(root, ShipParams{Drain: true, Push: true, Deploy: deploy}); err != nil ||
			!strings.Contains(msg, "первый выкат передан в поезд") {
			t.Fatalf("штатный повтор должен передать выкат: %s, %v", msg, err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("передача не запускает установку: %v", err)
		}
		gitT(t, origin, "cat-file", "-e", "main:other.txt")
		peer = firstDeployPeer(t, origin)
		if msg, err := cmdShip(peer, ShipParams{Drain: true, Deploy: deploy}); err != nil ||
			!strings.Contains(msg, "поезд выкачен (XR-001, XR-003)") {
			t.Fatalf("после передачи поезд должен содержать обе задачи: %s, %v", msg, err)
		}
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

func TestOrdinaryFirstDeploymentVerifiesPublishedDecision(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod не запрещает удалять журнал суперпользователю")
	}
	for _, outcome := range []string{"installed", "not-installed"} {
		for _, remote := range []string{"unknown", "same", "different"} {
			t.Run(outcome+"/"+remote, func(t *testing.T) {
				verifyPublishedFirstDeployment(t, outcome, remote)
			})
		}
	}
}

func TestOrdinaryInstalledFirstDeploymentResumesAfterCleanupFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod не запрещает удалять журнал суперпользователю")
	}
	verifyPublishedFirstDeployment(t, "installed", "already-installed")
}

func verifyPublishedFirstDeployment(t *testing.T, outcome, remote string) {
	t.Helper()
	const id = "XR-001"
	root, _ := setup(t, rowInProg, "")
	firstDeployMoveFixture(t)
	origin := addRemote(t, root)
	base := gitT(t, origin, "rev-parse", "main")
	queueBranch(t, root, id, "xr-001-fix", "feature.txt")
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	duplicate := filepath.Join(dir, "duplicate")
	journalDir := filepath.Join(root, ".git/devkit")
	journal := filepath.Join(journalDir, "first-deploy-result.json")
	hook := filepath.Join(root, ".git/hooks/pre-push")
	write(t, root, ".devkit/deploy.local", fmt.Sprintf("deploy = touch %q\nautonomous = true\n", duplicate))
	t.Cleanup(func() { _ = os.Chmod(journalDir, 0700) })
	if err := os.WriteFile(hook, []byte(fmt.Sprintf("#!/bin/sh\n[ ! -f %q ] || chmod 500 %q\n", started, journalDir)), 0755); err != nil {
		t.Fatal(err)
	}
	deploy := fmt.Sprintf("touch %q", started)
	initial := "installed"
	if remote != "already-installed" {
		deploy += "; exit 27"
		initial = "unknown"
	}
	if _, err := cmdMerge(root, MergeParams{ID: id, Push: true, Test: "true", Deploy: deploy}); err == nil ||
		!strings.Contains(err.Error(), "журнал первого выката не снят") {
		t.Fatalf("исход должен быть опубликован до отказа очистки: %v", err)
	}
	var receipt struct{ Task, Base, SHA, Outcome string }
	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &receipt); err != nil || receipt.Task != id ||
		receipt.Base != base || receipt.Outcome != initial {
		t.Fatalf("после отказа должен сохраниться исходный журнал: %s, %v", data, err)
	}
	card := func() string { return gitT(t, origin, "show", "main:docs/tasks/XR-001.md") }
	initialRecord := "- требуется сверка первого выката " + base + " " + receipt.SHA
	if initial == "installed" {
		initialRecord = "- подтверждён первый выкат " + receipt.SHA
	}
	if !strings.Contains(card(), initialRecord) {
		t.Fatalf("в origin должна быть сверка для точного снимка: %s", card())
	}
	if err := os.Chmod(journalDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}

	expected := outcome
	if remote == "different" {
		expected = "not-installed"
		if outcome == "not-installed" {
			expected = "installed"
		}
	}
	if remote == "same" || remote == "different" {
		peer := firstDeployPeer(t, origin)
		if msg, err := cmdShip(peer, ShipParams{ResolveFirst: id, Outcome: expected, Push: true}); err != nil {
			t.Fatalf("публикация решения коллегой: %s, %v", msg, err)
		}
	}
	before := gitT(t, origin, "rev-parse", "main")
	params := ShipParams{ResolveFirst: id, Outcome: outcome, Push: true}
	if initial == "installed" {
		params = ShipParams{Push: true}
	}
	msg, err := cmdShip(root, params)
	after := gitT(t, origin, "rev-parse", "main")
	if remote == "different" {
		if err == nil || msg != "" || !strings.Contains(err.Error(), "запись первого выката в origin не совпадает") {
			t.Fatalf("несовпадение должно вернуть отказ: %s, %v", msg, err)
		}
		if _, err := os.Stat(journal); err != nil || before != after {
			t.Fatalf("отказ должен сохранить журнал и решение коллеги: %v", err)
		}
		if _, err := cmdShip(root, ShipParams{Push: true}); err == nil ||
			gitT(t, origin, "rev-parse", "main") != before {
			t.Fatalf("обычный повтор не должен заменить решение коллеги: %v", err)
		}
	} else {
		if err != nil || !strings.Contains(msg, "результат первого выката опубликован") {
			t.Fatalf("сверка должна подтвердить исход: %s, %v", msg, err)
		}
		if _, err := os.Stat(journal); !os.IsNotExist(err) || (before == after) != (remote == "same" || initial == "installed") {
			t.Fatalf("повтор должен очистить журнал, совпавший итог не коммитится повторно: %v", err)
		}
	}
	want := "- начало первого выката " + base + " " + receipt.SHA
	if expected == "installed" {
		want = "- подтверждён первый выкат " + receipt.SHA
	}
	doc := card()
	if !strings.Contains(doc, want) || strings.Contains(doc, "- требуется сверка первого выката ") {
		t.Fatalf("проверка записи в origin для %s на %s: %s", id, receipt.SHA, doc)
	}
	if _, err := os.Stat(duplicate); !os.IsNotExist(err) {
		t.Fatalf("разрешение исхода запустило повторную установку: %v", err)
	}
}

func TestManualFirstMergeResumesCheck(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod не запрещает удалять журнал суперпользователю")
	}
	for _, fault := range []string{"push", "cleanup"} {
		t.Run(fault, func(t *testing.T) {
			root, _ := setup(t, rowInProg, "")
			firstDeployMoveFixture(t)
			origin := addRemote(t, root)
			queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
			armed := filepath.Join(t.TempDir(), "initial-push")
			journalDir := filepath.Join(root, ".git/devkit")
			journal := filepath.Join(journalDir, "first-deploy-result.json")
			hook := filepath.Join(root, ".git/hooks/pre-push")
			t.Cleanup(func() { _ = os.Chmod(journalDir, 0700) })
			refusal := "журнал первого выката не снят"
			action := fmt.Sprintf("chmod 500 %q", journalDir)
			if fault == "push" {
				refusal = "публикация Check запрещена"
				action = "echo 'публикация Check запрещена' >&2\nexit 1"
			}
			script := fmt.Sprintf(`#!/bin/sh
read -r ref sha target old && [ "$target" = refs/heads/main ] || exit 0
if [ ! -f %q ]; then
	touch %q
	exit 0
fi
%s
`, armed, armed, action)
			if err := os.WriteFile(hook, []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true"}); err == nil ||
				!strings.Contains(err.Error(), refusal) {
				t.Fatalf("ручное слияние должно вернуть отказ %q: %v", refusal, err)
			}
			data, err := os.ReadFile(journal)
			if err != nil {
				t.Fatal(err)
			}
			var saved struct{ Task, SHA, Outcome string }
			if err := json.Unmarshal(data, &saved); err != nil || saved.Task != "XR-001" || saved.Outcome != "prepared" {
				t.Fatalf("сохранённая подготовка ручного выката: %s, %v", data, err)
			}
			if err := os.Chmod(journalDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(hook); err != nil {
				t.Fatal(err)
			}
			before := gitT(t, origin, "rev-parse", "main")
			msg, err := cmdShip(root, ShipParams{Push: true})
			after := gitT(t, origin, "rev-parse", "main")
			if err != nil || !strings.Contains(msg, "передача ручного выката в Check подтверждена") || (before == after) != (fault == "cleanup") {
				t.Fatalf("возобновление ручного перехода в Check: %s, %v", msg, err)
			}
			if _, err := os.Stat(journal); !os.IsNotExist(err) {
				t.Fatalf("после сверки с origin журнал должен быть снят: %v", err)
			}
			doc := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
			if !strings.Contains(doc, "- ручной первый выкат передан в Check "+saved.SHA) ||
				strings.Contains(doc, "- подтверждён первый выкат ") {
				t.Fatalf("в origin должен быть переход в Check, установка остаётся за оператором: %s", doc)
			}
		})
	}
}

func TestFirstDeploymentPeerRetriesDecisionPublication(t *testing.T) {
	for _, outcome := range []string{"installed", "not-installed"} {
		for _, peerAlreadyDecided := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/decided=%t", outcome, peerAlreadyDecided), func(t *testing.T) {
				verifyPeerRetriesDecisionPublication(t, outcome, peerAlreadyDecided)
			})
		}
	}
}

func verifyPeerRetriesDecisionPublication(t *testing.T, outcome string, peerAlreadyDecided bool) {
	t.Helper()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	firstDeployMoveFixture(t)
	taskWithScenario(t, root, "XR-003")
	origin := addRemote(t, root)
	base := gitT(t, origin, "rev-parse", "main")
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "exit 27"}); err == nil ||
		!strings.Contains(err.Error(), "выкат упал") {
		t.Fatalf("первый клон должен опубликовать неизвестный исход: %v", err)
	}
	card := func() string { return gitT(t, origin, "show", "main:docs/tasks/XR-001.md") }
	var claim string
	for _, line := range strings.Split(card(), "\n") {
		if sha, ok := strings.CutPrefix(line, "- требуется сверка первого выката "+base+" "); ok {
			claim = sha
		}
	}
	if claim == "" {
		t.Fatalf("у неизвестного исхода должна быть исходная граница %s: %s", base, card())
	}
	peer := firstDeployPeer(t, origin)
	dir := t.TempDir()
	duplicate := filepath.Join(dir, "deployed")
	write(t, peer, ".devkit/deploy.local", fmt.Sprintf("deploy = touch %q\n", duplicate))
	journal := filepath.Join(peer, ".git/devkit/first-deploy-result.json")
	evidence := filepath.Join(dir, "decision-before-push")
	hook := filepath.Join(peer, ".git/hooks/pre-push")
	script := fmt.Sprintf("#!/bin/sh\ncp %q %q\necho 'публикация сверки временно запрещена' >&2\nexit 1\n", journal, evidence)
	if err := os.WriteFile(hook, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	params := ShipParams{ResolveFirst: "XR-001", Outcome: outcome, Push: true}
	before := gitT(t, origin, "rev-parse", "main")
	if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), "публикация сверки временно запрещена") {
		t.Fatalf("второй клон должен вернуть отказ публикации: %v", err)
	}
	var decision struct{ Task, Base, SHA, Outcome string }
	data, readErr := os.ReadFile(evidence)
	if gitT(t, origin, "rev-parse", "main") != before || !strings.Contains(card(), "- требуется сверка первого выката "+base+" "+claim) {
		t.Fatal("при запрете публикации origin должен сохранить неизвестный исход")
	}

	queueBranch(t, root, "XR-003", "xr-003-fix", "other.txt")
	if next := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: "true"}); len(next) != 1 || !next[0].Merged {
		t.Fatalf("третий коммит должен пройти общую очередь: %+v", next)
	}
	if peerAlreadyDecided {
		if msg, err := cmdShip(root, params); err != nil {
			t.Fatalf("другой клон должен опубликовать то же решение: %s, %v", msg, err)
		}
	}
	colleague := gitT(t, origin, "rev-parse", "main")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if msg, err := cmdShip(peer, params); err != nil || !strings.Contains(msg, "результат первого выката опубликован") {
		t.Fatalf("та же команда должна довести публикацию после снятия запрета: %s, %v", msg, err)
	}
	if err := json.Unmarshal(data, &decision); readErr != nil || err != nil || decision.Task != "XR-001" ||
		decision.Base != base || decision.SHA != claim || decision.Outcome != outcome {
		t.Fatalf("до пуша сверка должна быть записана для исходного снимка: %s, %v, %v", data, readErr, err)
	}
	gitT(t, origin, "merge-base", "--is-ancestor", colleague, "main")
	if peerAlreadyDecided && gitT(t, origin, "rev-parse", "main^{tree}") != gitT(t, origin, "rev-parse", colleague+"^{tree}") {
		t.Fatal("при согласовании обеих историй содержимое уже опубликованного решения сохраняется")
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("подтверждённое решение должно снять локальный журнал: %v", err)
	}
	if _, err := os.Stat(duplicate); !os.IsNotExist(err) {
		t.Fatalf("сверка не запускает установку: %v", err)
	}
	want, tag := "- начало первого выката "+base+" "+claim, base
	if outcome == "installed" {
		want, tag = "- подтверждён первый выкат "+claim, claim
		if _, err := cmdSmoke(peer, SmokeParams{ID: "XR-001", Push: true}); err != nil {
			t.Fatalf("подтверждённая задача должна быть в Check: %v", err)
		}
	}
	if !strings.Contains(card(), want) || gitT(t, origin, "rev-parse", "deployed") != tag {
		t.Fatalf("решение должно сохранить точную границу выката %s и запись %q: %s", tag, want, card())
	}
}

func TestFirstDeploymentPeerRetriesRejectedDecisionCommit(t *testing.T) {
	for _, outcome := range []string{"installed", "not-installed"} {
		t.Run(outcome, func(t *testing.T) {
			verifyPeerRetriesRejectedDecisionCommit(t, outcome)
		})
	}
}

func verifyPeerRetriesRejectedDecisionCommit(t *testing.T, outcome string) {
	t.Helper()
	const foreign = "colleague.txt"
	root, _ := setup(t, rowInProg+rowInProg3, "")
	firstDeployMoveFixture(t)
	taskWithScenario(t, root, "XR-003")
	write(t, root, foreign, "исходный текст\n")
	gitT(t, root, "add", "--", foreign)
	gitT(t, root, "commit", "-m", "fixture: файл коллеги")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "exit 27"}); err == nil ||
		!strings.Contains(err.Error(), "выкат упал") {
		t.Fatalf("первый клон должен опубликовать неизвестный исход: %v", err)
	}
	peer := firstDeployPeer(t, origin)
	write(t, peer, foreign, "текст коллеги в индексе\n")
	gitT(t, peer, "add", "--", foreign)
	write(t, peer, foreign, "текст коллеги в рабочем дереве\n")
	staged := gitT(t, peer, "diff", "--cached", "--binary", "--", foreign)
	unstaged := gitT(t, peer, "diff", "--binary", "--", foreign)
	indexBefore := gitT(t, peer, "diff", "--cached", "--binary")
	dir := t.TempDir()
	duplicate := filepath.Join(dir, "duplicate")
	write(t, peer, ".devkit/deploy.local", fmt.Sprintf("deploy = touch %q\n", duplicate))
	hook := filepath.Join(peer, ".git/hooks/pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'коммит сверки временно запрещён' >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	params := ShipParams{ResolveFirst: "XR-001", Outcome: outcome, Push: true}
	mainBefore := gitT(t, origin, "rev-parse", "main")
	localBefore := gitT(t, peer, "rev-parse", "HEAD")
	if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), "коммит сверки временно запрещён") {
		t.Fatalf("pre-commit должен отклонить решение: %v", err)
	}
	indexAfterRefusal := gitT(t, peer, "diff", "--cached", "--binary")
	if gitT(t, peer, "rev-parse", "HEAD") != localBefore || gitT(t, origin, "rev-parse", "main") != mainBefore {
		t.Fatal("отказ коммита не должен менять ссылки")
	}
	if gitT(t, peer, "diff", "--cached", "--binary", "--", foreign) != staged ||
		gitT(t, peer, "diff", "--binary", "--", foreign) != unstaged {
		t.Fatal("отказ коммита изменил правки коллеги")
	}
	journal := filepath.Join(peer, ".git/devkit/first-deploy-result.json")
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("решение должно оставаться в журнале: %v", err)
	}
	queueBranch(t, root, "XR-003", "xr-003-fix", "other.txt")
	if next := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: "true"}); len(next) != 1 || !next[0].Merged {
		t.Fatalf("независимое слияние должно пройти при отказе сверки: %+v", next)
	}
	colleague := gitT(t, origin, "rev-parse", "main")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if outcome == "installed" {
		const boardPath = "docs/TASKS.md"
		preparedBoard, err := os.ReadFile(filepath.Join(peer, boardPath))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(peer, boardPath), []byte(string(preparedBoard)+"\n<!-- правка коллеги -->\n"), 0644); err != nil {
			t.Fatal(err)
		}
		gitT(t, peer, "add", "--", boardPath)
		if err := os.WriteFile(filepath.Join(peer, boardPath), preparedBoard, 0644); err != nil {
			t.Fatal(err)
		}
		mixedIndex := gitT(t, peer, "diff", "--cached", "--binary")
		if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), "незакоммиченное по файлам задачи") {
			t.Fatalf("изменение того же файла в индексе должно остановить публикацию: %v", err)
		}
		if gitT(t, peer, "diff", "--cached", "--binary") != mixedIndex ||
			gitT(t, origin, "rev-parse", "main") != colleague {
			t.Fatal("сверка не должна менять конфликтующий индекс и опубликованный main")
		}
		gitT(t, peer, "restore", "--staged", "--", boardPath)
	}
	msg, err := cmdShip(peer, params)
	if err != nil || !strings.Contains(msg, "результат первого выката опубликован") {
		t.Fatalf("повтор после отказа коммита должен опубликовать сверку: %s, %v", msg, err)
	}
	if indexAfterRefusal != indexBefore || gitT(t, peer, "diff", "--cached", "--binary") != indexBefore ||
		gitT(t, peer, "diff", "--binary", "--", foreign) != unstaged {
		t.Fatal("индекс и незастейдженные правки коллеги должны остаться без изменений")
	}
	if got := gitT(t, origin, "show", "main:"+foreign); got != "исходный текст" {
		t.Fatalf("правки коллеги не входят в публикацию решения: %q", got)
	}
	gitT(t, origin, "merge-base", "--is-ancestor", colleague, "main")
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("после публикации журнал должен быть снят: %v", err)
	}
	if _, err := os.Stat(duplicate); !os.IsNotExist(err) {
		t.Fatalf("сверка не запускает повторную установку: %v", err)
	}
	if outcome == "installed" {
		if _, err := cmdSmoke(peer, SmokeParams{ID: "XR-001", Push: true}); err != nil {
			t.Fatalf("установленная задача должна быть в Check: %v", err)
		}
	}
}

func TestFirstDeploymentPeerResumesInterruptedDecisionPreparation(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod не запрещает запись суперпользователю")
	}
	for _, fault := range []string{"partial", "journal"} {
		t.Run(fault, func(t *testing.T) {
			verifyPeerResumesInterruptedDecisionPreparation(t, fault)
		})
	}
}

func verifyPeerResumesInterruptedDecisionPreparation(t *testing.T, fault string) {
	t.Helper()
	const id = "XR-001"
	root, _ := setup(t, rowInProg, "")
	firstDeployMoveFixture(t)
	write(t, root, "colleague.txt", "исходная версия\n")
	gitT(t, root, "add", "--", "colleague.txt")
	gitT(t, root, "commit", "-m", "fixture: файл коллеги")
	origin := addRemote(t, root)
	queueBranch(t, root, id, "xr-001-fix", "feature.txt")
	if _, err := cmdMerge(root, MergeParams{ID: id, Push: true, Test: "true", Deploy: "exit 27"}); err == nil ||
		!strings.Contains(err.Error(), "выкат упал") {
		t.Fatalf("первый клон должен опубликовать неизвестный исход: %v", err)
	}
	peer := firstDeployPeer(t, origin)
	write(t, peer, "colleague.txt", "правка коллеги в индексе\n")
	gitT(t, peer, "add", "--", "colleague.txt")
	write(t, peer, "colleague.txt", "правка коллеги в рабочем дереве\n")
	index := gitT(t, peer, "diff", "--cached", "--binary")
	work := gitT(t, peer, "diff", "--binary")
	mainBefore := gitT(t, origin, "rev-parse", "main")
	dir := t.TempDir()
	duplicate := filepath.Join(dir, "duplicate")
	write(t, peer, ".devkit/deploy.local", fmt.Sprintf("deploy = touch %q\n", duplicate))
	armed := filepath.Join(dir, "interrupt-preparation")
	write(t, dir, "interrupt-preparation", "armed\n")
	evidence := filepath.Join(dir, "target")
	journalDir := filepath.Join(peer, ".git/devkit")
	journal := filepath.Join(journalDir, "first-deploy-result.json")
	t.Cleanup(func() { _ = os.Chmod(journalDir, 0700) })
	bin := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))[0]
	taskctl := filepath.Join(bin, "taskctl")
	original := filepath.Join(bin, "taskctl-original")
	if err := os.Rename(taskctl, original); err != nil {
		t.Fatal(err)
	}
	action := `printf '\n<!-- частичная подготовка -->\n' >> "$2/docs/TASKS.md"
echo 'подготовка прервана после первой записи' >&2
exit 1`
	expected := "подготовка прервана после первой записи"
	if fault == "journal" {
		action = fmt.Sprintf(`%q "$@" || exit $?
chmod 500 %q
exit $?`, original, journalDir)
		expected = "подготовленные правки сверки не сохранены"
	}
	stub := fmt.Sprintf(`#!/bin/sh
if [ -f %q ] && [ "$3" = move ] && [ "$5" = check ] && [ "$6" != --dry-run ]; then
	printf '%%s\n' "$2" > %q
	%s
fi
exec %q "$@"
`, armed, evidence, action, original)
	if err := os.WriteFile(taskctl, []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	params := ShipParams{ResolveFirst: id, Outcome: "installed", Push: true}
	if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), expected) {
		t.Fatalf("подготовка должна вернуть ожидаемый отказ: %v", err)
	}
	target, err := os.ReadFile(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if gitT(t, peer, "diff", "--cached", "--binary") != index || samePath(strings.TrimSpace(string(target)), peer) {
		t.Fatal("подготовка должна быть изолирована и сохранять чужой индекс")
	}
	if gitT(t, peer, "diff", "--binary") != work || gitT(t, origin, "rev-parse", "main") != mainBefore {
		t.Fatal("частичная подготовка не должна оставлять правки в живом дереве или в origin")
	}
	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Task, Outcome string
		Decision      bool
		Commit        *json.RawMessage
	}
	if err := json.Unmarshal(data, &saved); err != nil || saved.Task != id || saved.Outcome != "installed" ||
		!saved.Decision || saved.Commit != nil {
		t.Fatalf("в журнале должно быть намерение и полный план только перед применением: %s, %v", data, err)
	}
	if err := os.Remove(armed); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(journalDir, 0700); err != nil {
		t.Fatal(err)
	}
	retry := ShipParams{Push: true}
	if fault == "journal" {
		retry = params
	}
	msg, err := cmdShip(peer, retry)
	if err != nil || !strings.Contains(msg, "результат первого выката опубликован") {
		t.Fatalf("повтор восстанавливает подготовку доски и публикует решение: %s, %v", msg, err)
	}
	if gitT(t, peer, "diff", "--cached", "--binary") != index || gitT(t, peer, "diff", "--binary") != work ||
		gitT(t, origin, "show", "main:colleague.txt") != "исходная версия" {
		t.Fatal("после повтора чужие staged и unstaged изменения остаются в клоне")
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("после опубликованного Check журнал должен быть снят: %v", err)
	}
	if _, err := os.Stat(duplicate); !os.IsNotExist(err) {
		t.Fatalf("восстановление не запускает установку: %v", err)
	}
	board := gitT(t, origin, "show", "main:docs/TASKS.md")
	_, check, found := strings.Cut(board, "## Check\n")
	check, _, _ = strings.Cut(check, "## Backlog")
	if !found || !strings.Contains(check, "| XR-001 |") {
		t.Fatalf("опубликованный переход в Check отсутствует: %s", board)
	}
}
func buildFirstDeploymentTaskctl(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "taskctl")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = "../taskctl"
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка taskctl: %v\n%s", err, out)
	}
	return bin
}

func TestFirstDeploymentDecisionPreparesWithRealTaskctl(t *testing.T) {
	bin := buildFirstDeploymentTaskctl(t)
	root, _ := setup(t, rowInProg, "")
	taskWithScenario(t, root, "XR-001")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "exit 27"}); err == nil ||
		!strings.Contains(err.Error(), "выкат упал") {
		t.Fatalf("подготовка неизвестного исхода: %v", err)
	}
	peer := firstDeployPeer(t, origin)
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	home, project := stage.Home(), stage.MainRoot(peer)
	started := time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local)
	note := "накопленный результат ревью перед сверкой"
	review := stage.Stage{Kind: stage.Review, Start: started, End: started.Add(time.Minute), Note: note}
	if err := stage.Put(home, project, "XR-001", review); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(peer, ".git/hooks/pre-push")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'пуш Check временно отклонён' >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	params := ShipParams{ResolveFirst: "XR-001", Outcome: "installed", Push: true}
	if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), "пуш Check временно отклонён") {
		t.Fatalf("сверка должна остановиться на временном запрете пуша: %v", err)
	}
	later := stage.Stage{Kind: stage.Proof, Start: started.Add(2 * time.Minute), Note: "поздняя правка этапов"}
	if err := stage.Put(home, project, "XR-001", later); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if msg, err := cmdShip(peer, params); err != nil {
		t.Fatalf("сверка через настоящий taskctl: %q, %v", msg, err)
	}
	doc := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
	board := gitT(t, origin, "show", "main:docs/TASKS.md")
	_, check, found := strings.Cut(board, "## Check\n")
	check, _, _ = strings.Cut(check, "## Backlog")
	if !found || !strings.Contains(check, "| XR-001 |") || !strings.Contains(doc, "- подтверждён первый выкат ") {
		t.Fatalf("настоящий переход в Check не опубликован: %s\n%s", board, doc)
	}
	if strings.Count(doc, note) != 1 {
		t.Fatalf("накопленный этап должен попасть в опубликованную карточку один раз: %s", doc)
	}
	record, err := stage.Load(stage.Path(home, project, "XR-001"))
	if err != nil || len(record.Stages) != 2 ||
		record.Stages[0].Note != later.Note || record.Stages[1].Kind != stage.WaitHuman {
		t.Fatalf("поздний этап должен остаться перед ожиданием: %+v, %v", record, err)
	}
}

func firstDeploymentWithLiveStages(t *testing.T) (string, string, []stage.Stage) {
	t.Helper()
	bin := buildFirstDeploymentTaskctl(t)
	root, _ := setup(t, rowInProg, "")
	taskWithScenario(t, root, "XR-001")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "exit 27"}); err == nil ||
		!strings.Contains(err.Error(), "выкат упал") {
		t.Fatalf("подготовка неизвестного исхода: %v", err)
	}
	peer := firstDeployPeer(t, origin)
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	start := time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local)
	stages := []stage.Stage{
		{Kind: stage.Review, Start: start, End: start.Add(time.Minute), Note: "готовый результат ревью"},
		{Kind: stage.Dev, Start: start.Add(2 * time.Minute), Note: "открытый этап разработки"},
		{Kind: stage.Proof, Start: start.Add(3 * time.Minute), End: start.Add(4 * time.Minute), Note: "готовый результат проверки"},
	}
	for _, entry := range stages {
		if err := stage.Put(stage.Home(), stage.MainRoot(peer), "XR-001", entry); err != nil {
			t.Fatal(err)
		}
	}
	return peer, origin, stages
}

func TestFirstDeploymentDecisionRefreshesClosedStage(t *testing.T) {
	peer, origin, stages := firstDeploymentWithLiveStages(t)
	remoteBefore := gitT(t, origin, "rev-parse", "main")
	hook := filepath.Join(peer, ".git/hooks/pre-push")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'пуш сверки отклонён' >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	params := ShipParams{ResolveFirst: "XR-001", Outcome: "installed", Push: true}
	if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), "пуш сверки отклонён") {
		t.Fatalf("первая попытка должна остановиться на запрете пуша: %v", err)
	}
	if head := gitT(t, origin, "rev-parse", "main"); head != remoteBefore {
		t.Fatalf("origin изменился после отказа пуша: %s вместо %s", head, remoteBefore)
	}
	home, project := stage.Home(), stage.MainRoot(peer)
	closedNote := "разработка закрылась до повторного пуша"
	end := stages[2].End.Add(time.Minute)
	if closed, err := stage.Close(home, project, "XR-001", stage.Dev, end, closedNote); err != nil || !closed {
		t.Fatalf("закрытие исходного этапа: %v, %v", closed, err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if msg, err := cmdShip(peer, params); err != nil {
		t.Fatalf("повторная сверка: %s, %v", msg, err)
	}
	doc := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
	for _, note := range []string{stages[0].Note, closedNote, stages[2].Note} {
		if strings.Count(doc, note) != 1 {
			t.Fatalf("в карточке нужен ровно один этап %q: %s", note, doc)
		}
	}
	record, err := stage.Load(stage.Path(home, project, "XR-001"))
	if err != nil || len(record.Stages) != 1 || record.Stages[0].Kind != stage.WaitHuman {
		t.Fatalf("после подтверждения опубликованные этапы сняты: %+v, %v", record, err)
	}
}

func TestFirstDeploymentDecisionPreservesStageChangesAfterPush(t *testing.T) {
	peer, origin, stages := firstDeploymentWithLiveStages(t)
	gate := t.TempDir()
	received := filepath.Join(gate, "received")
	release := filepath.Join(gate, "release")
	hook := fmt.Sprintf(`#!/bin/sh
while read -r old new ref; do
    if [ "$ref" = refs/heads/main ]; then
        : > %[1]q
        for i in $(seq 1 400); do
            [ ! -f %[2]q ] || exit 0
            sleep 0.05
        done
        exit 1
    fi
done
`, received, release)
	if err := os.WriteFile(filepath.Join(origin, "hooks/post-receive"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := cmdShip(peer, ShipParams{ResolveFirst: "XR-001", Outcome: "installed", Push: true})
		done <- err
	}()
	finished := false
	t.Cleanup(func() {
		_ = os.WriteFile(release, nil, 0600)
		if !finished {
			<-done
		}
	})
	deadline := time.After(40 * time.Second)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(received); err == nil {
			break
		}
		select {
		case err := <-done:
			finished = true
			t.Fatalf("сверка завершилась до post-receive: %v", err)
		case <-deadline:
			t.Fatal("origin не принял пуш")
		case <-tick.C:
		}
	}
	sent := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
	if !strings.Contains(sent, "подтверждён первый выкат") || !strings.Contains(sent, stages[1].Note) {
		t.Fatalf("origin ещё не принял отправленный снимок: %s", sent)
	}
	home, project := stage.Home(), stage.MainRoot(peer)
	closedNote := "разработка закрылась после приёма пуша"
	end := stages[2].End.Add(time.Minute)
	if closed, err := stage.Close(home, project, "XR-001", stage.Dev, end, closedNote); err != nil || !closed {
		t.Fatalf("позднее закрытие исходного этапа: %v, %v", closed, err)
	}
	later := stage.Stage{Kind: stage.Proof, Start: end.Add(time.Minute), Note: "новый этап после приёма пуша"}
	if err := stage.Put(home, project, "XR-001", later); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	err := <-done
	finished = true
	if err != nil {
		t.Fatalf("подтверждение пуша: %v", err)
	}
	if doc := gitT(t, origin, "show", "main:docs/tasks/XR-001.md"); doc != sent {
		t.Fatalf("подтверждение не должно переписывать карточку: %s", doc)
	}
	record, err := stage.Load(stage.Path(home, project, "XR-001"))
	if err != nil || len(record.Stages) != 3 ||
		record.Stages[0].Kind != stage.Dev || !record.Stages[0].End.Equal(end) ||
		!strings.Contains(record.Stages[0].Note, closedNote) ||
		record.Stages[1].Note != later.Note || record.Stages[2].Kind != stage.WaitHuman {
		t.Fatalf("в реестре остаются только изменённый и новый этапы перед ожиданием: %+v, %v", record, err)
	}
}

func TestFirstDeploymentDecisionKeepsLocalStagesAfterPeerPublication(t *testing.T) {
	t.Run("candidate-present", func(t *testing.T) {
		firstDeploymentDecisionKeepsLocalStagesAfterPeerPublication(t, false)
	})
	t.Run("candidate-collected", func(t *testing.T) {
		firstDeploymentDecisionKeepsLocalStagesAfterPeerPublication(t, true)
	})
}

func firstDeploymentDecisionKeepsLocalStagesAfterPeerPublication(t *testing.T, collect bool) {
	t.Helper()
	peer, origin, stages := firstDeploymentWithLiveStages(t)
	home, project := stage.Home(), stage.MainRoot(peer)
	stages[1].End = stages[1].Start.Add(30 * time.Second)
	if closed, err := stage.Close(home, project, "XR-001", stage.Dev, stages[1].End, ""); err != nil || !closed {
		t.Fatalf("закрытие этапа для одинаковой строки в карточке: %v, %v", closed, err)
	}
	hook := filepath.Join(peer, ".git/hooks/pre-push")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'пуш первого клона отклонён' >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	params := ShipParams{ResolveFirst: "XR-001", Outcome: "installed", Push: true}
	if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), "пуш первого клона отклонён") {
		t.Fatalf("первая копия должна сохранить кандидат после отказа: %v", err)
	}
	if collect {
		data, err := os.ReadFile(filepath.Join(peer, ".git/devkit/first-deploy-result.json"))
		if err != nil {
			t.Fatal(err)
		}
		var journal struct{ Commit struct{ SHA string } }
		if err := json.Unmarshal(data, &journal); err != nil || journal.Commit.SHA == "" {
			t.Fatalf("журнал должен ссылаться на отвергнутый коммит: %v", err)
		}
		gitT(t, peer, "cat-file", "-e", journal.Commit.SHA+"^{commit}")
		gitT(t, peer, "reflog", "expire", "--expire=now", "--all")
		gitT(t, peer, "gc", "--prune=now")
		if _, err := git(peer, "cat-file", "-e", journal.Commit.SHA+"^{commit}"); err == nil {
			t.Fatalf("git gc должен удалить неопубликованный коммит %s", journal.Commit.SHA)
		}
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	other := firstDeployPeer(t, origin)
	for _, entry := range stages {
		entry.Work = "работа-второго-клона"
		if err := stage.Put(home, stage.MainRoot(other), "XR-001", entry); err != nil {
			t.Fatal(err)
		}
	}
	if msg, err := cmdShip(other, params); err != nil {
		t.Fatalf("вторая копия публикует своё решение: %s, %v", msg, err)
	}
	doc := gitT(t, origin, "show", "main:docs/tasks/XR-001.md")
	for _, entry := range stages {
		if !strings.Contains(doc, entry.Note) {
			t.Fatalf("в опубликованной карточке нужна одинаковая строка для %q: %s", entry.Note, doc)
		}
	}
	if msg, err := cmdShip(peer, params); err != nil {
		t.Fatalf("первая копия признаёт уже опубликованный результат: %s, %v", msg, err)
	}
	record, err := stage.Snapshot(home, project, "XR-001")
	if err != nil || len(record) != len(stages)+1 || record[len(stages)].Kind != stage.WaitHuman {
		t.Fatalf("первая копия сохраняет свой пакет и открывает ожидание: %+v, %v", record, err)
	}
	for i, entry := range stages {
		if record[i].Note != entry.Note || record[i].Work != entry.Work {
			t.Fatalf("пакет первой копии изменился: %+v", record)
		}
	}
}

func TestFirstDeploymentDecisionAcknowledgesAcceptedPushAfterMainAdvances(t *testing.T) {
	peer, origin, stages := firstDeploymentWithLiveStages(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	accepted := filepath.Join(bin, "accepted")
	wrapper := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *' push --porcelain origin '*':refs/heads/main '*)
    if [ ! -f %[1]q ]; then
      %[2]q "$@" || exit $?
      : > %[1]q
      echo 'ответ на принятый пуш потерян' >&2
      exit 74
    fi
    ;;
esac
exec %[2]q "$@"
`, accepted, realGit)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	before := gitT(t, origin, "rev-parse", "main")
	params := ShipParams{ResolveFirst: "XR-001", Outcome: "installed", Push: true}
	if _, err := cmdShip(peer, params); err == nil || !strings.Contains(err.Error(), "ответ на принятый пуш потерян") {
		t.Fatalf("сверка должна сохранить журнал при потере ответа: %v", err)
	}
	published := gitT(t, origin, "rev-parse", "main")
	message := gitT(t, origin, "show", "-s", "--format=%B", published)
	if strings.Contains(message, "\n") || !strings.Contains(message, " [Devkit-First-Deploy-Stages=") {
		t.Fatalf("опубликованный отпечаток должен остаться в однострочном сообщении: %q", message)
	}
	rel := "docs/tasks/XR-001.md"
	doc := gitT(t, origin, "show", "main:"+rel)
	if published == before || !strings.Contains(doc, stages[0].Note) {
		t.Fatalf("origin должен принять исход и пакет до потери ответа: %s\n%s", published, doc)
	}
	other := firstDeployPeer(t, origin)
	corrected := strings.Replace(doc, stages[0].Note, "уточнение ранее опубликованного ревью", 1)
	write(t, other, rel, corrected+"\n")
	gitT(t, other, "add", "--", rel)
	gitT(t, other, "commit", "-m", "docs: уточнить опубликованную запись")
	gitT(t, other, "push", "origin", "main")
	advanced := gitT(t, origin, "rev-parse", "main")
	if advanced == published || gitT(t, origin, "merge-base", "main", published) != published {
		t.Fatal("origin должен продвинуться поверх принятого коммита")
	}
	if msg, err := cmdShip(peer, params); err != nil {
		t.Fatalf("повтор подтверждает прежний принятый коммит: %s, %v", msg, err)
	}
	if got := gitT(t, origin, "rev-parse", "main"); got != advanced {
		t.Fatalf("повтор перезаписал чужое продвижение: %s вместо %s", got, advanced)
	}
	record, err := stage.Snapshot(stage.Home(), stage.MainRoot(peer), "XR-001")
	if err != nil || len(record) != 1 || record[0].Kind != stage.WaitHuman {
		t.Fatalf("точный пакет был опубликован и должен быть снят после повтора: %+v, %v", record, err)
	}
}

func TestFirstDeploymentDecisionDoesNotPublishConcurrentBoardWrite(t *testing.T) {
	bin := buildFirstDeploymentTaskctl(t)
	root, _ := setup(t, rowInProg+rowInProg3, "")
	taskWithScenario(t, root, "XR-001")
	taskWithScenario(t, root, "XR-003")
	write(t, root, "colleague.txt", "исходная версия\n")
	gitT(t, root, "add", "--", "colleague.txt")
	gitT(t, root, "commit", "-m", "fixture: файл коллеги")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "exit 27"}); err == nil ||
		!strings.Contains(err.Error(), "выкат упал") {
		t.Fatalf("подготовка неизвестного исхода: %v", err)
	}
	peer := firstDeployPeer(t, origin)
	write(t, peer, "colleague.txt", "правка коллеги в индексе\n")
	gitT(t, peer, "add", "--", "colleague.txt")
	index := gitT(t, peer, "diff", "--cached", "--binary")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "concurrent-board-write")
	wrapper := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *' исход первого выката подтверждён '*)
    if [ ! -f %[1]q ]; then
      %[2]q -C %[3]q move XR-003 blocked --reason colleague-change > %[1]q 2>&1 || exit 98
    fi
    ;;
esac
exec %[4]q "$@"
`, marker, bin, peer, realGit)
	if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "git"), []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if msg, err := cmdShip(peer, ShipParams{ResolveFirst: "XR-001", Outcome: "installed", Push: true}); err != nil &&
		!strings.Contains(err.Error(), "локальный main ждёт синхронизации") {
		t.Fatalf("сверка должна опубликовать только подготовленный снимок: %s, %v", msg, err)
	}
	if got, err := os.ReadFile(marker); err != nil || !strings.Contains(string(got), "blocked") {
		t.Fatalf("параллельный перевод через настоящий taskctl должен сработать: %s, %v", got, err)
	}
	board := gitT(t, origin, "show", "main:docs/TASKS.md")
	_, check, found := strings.Cut(board, "## Check\n")
	check, _, _ = strings.Cut(check, "## Backlog")
	if !found || !strings.Contains(check, "| XR-001 |") || strings.Contains(board, "colleague-change") {
		t.Fatalf("в origin должен быть только подготовленный переход XR-001: %s", board)
	}
	liveBoard, err := os.ReadFile(filepath.Join(peer, "docs/TASKS.md"))
	if err != nil || !strings.Contains(string(liveBoard), "colleague-change") ||
		gitT(t, peer, "diff", "--cached", "--binary") != index {
		t.Fatalf("перевод и индекс коллеги должны остаться в рабочем клоне: %v", err)
	}
}

func TestFirstDeploymentRejectsUnrecognizedDecisionJournal(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	journalDir := filepath.Join(root, ".git/devkit")
	if err := os.MkdirAll(journalDir, 0755); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(journalDir, "first-deploy-result.json")
	preRelease := `{"Task":"XR-001","Outcome":"installed","Commit":{"Parent":"prior","Blobs":["prior"]}}`
	if err := os.WriteFile(journal, []byte(preRelease), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(root, ShipParams{Push: true}); err == nil || !strings.Contains(err.Error(), "неподдерживаемый снимок") {
		t.Fatalf("неизвестный снимок должен оставить журнал для проверки: %v", err)
	}
	if data, err := os.ReadFile(journal); err != nil || string(data) != preRelease {
		t.Fatalf("неизвестный журнал должен сохраниться: %s, %v", data, err)
	}
}

func TestConfirmFirstDeployStateOmitsUnexpectedRecord(t *testing.T) {
	const id = "XR-001"
	const unexpectedNote = "synthetic unrelated card text"
	root, _ := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	published := gitT(t, origin, "rev-parse", "main")
	peer := firstDeployPeer(t, origin)
	expected := installedFirstNote + published
	path := "docs/tasks/XR-001.md"
	write(t, peer, path, "# XR-001\n\n## Выкат\n\n"+expected+" "+unexpectedNote+"\n")
	gitT(t, peer, "add", path)
	gitT(t, peer, "commit", "-m", "unexpected first deployment record")
	gitT(t, peer, "push", "origin", "main")

	err := confirmFirstDeployState(root, "main", id, published, expected)
	if err == nil || !strings.Contains(err.Error(), id+": запись первого выката в origin не совпадает") {
		t.Fatalf("ожидался отказ с ID и причиной: %v", err)
	}
	if strings.Contains(err.Error(), unexpectedNote) {
		t.Fatal("диагностика повторила посторонний текст карточки из origin")
	}
}

func TestFirstDeploymentReconciliationReportsOriginOnFastForwardRefusal(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	peer := firstDeployPeer(t, origin)
	write(t, peer, "code.txt", "правка в origin\n")
	gitT(t, peer, "add", "--", "code.txt")
	gitT(t, peer, "commit", "-m", "fixture: изменение в origin")
	gitT(t, peer, "push", "origin", "main")

	write(t, root, "code.txt", "локальная правка\n")
	localBefore := gitT(t, root, "rev-parse", "main")
	remoteBefore := gitT(t, origin, "rev-parse", "main")
	workBefore := gitT(t, root, "diff", "--binary")
	if localBefore == remoteBefore || workBefore == "" {
		t.Fatal("стенд должен иметь отставший main и локальную правку")
	}

	_, err := cmdShip(root, ShipParams{ResolveFirst: "XR-001", Outcome: "not-installed", Push: true})
	if got := gitT(t, root, "rev-parse", "main"); got != localBefore {
		t.Fatalf("при отказе сдвинулся локальный main: %s -> %s", localBefore, got)
	}
	if got := gitT(t, origin, "rev-parse", "main"); got != remoteBefore {
		t.Fatalf("при отказе изменился origin: %s -> %s", remoteBefore, got)
	}
	if got := gitT(t, root, "diff", "--binary"); got != workBefore {
		t.Fatalf("при отказе изменилась локальная правка:\n%s", got)
	}
	if err == nil || !strings.Contains(err.Error(), "не удалось подтянуть main из origin") ||
		!strings.Contains(err.Error(), "code.txt") {
		t.Fatalf("ручная сверка должна назвать origin и файл, который мешает синхронизации: %v", err)
	}
}
