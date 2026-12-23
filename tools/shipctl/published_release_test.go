package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
)

func localPublication(t *testing.T, autonomous bool) (root, bare, calls, base string) {
	t.Helper()
	root, calls = setup(t, rowInProg, "")
	bare = addRemote(t, root)
	base = gitT(t, bare, "rev-parse", "main")
	gitT(t, root, "tag", "deployed", base)
	write(t, root, ".devkit/deploy.local", fmt.Sprintf("autonomous = %t\n", autonomous))
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatal(err)
	}
	return root, bare, calls, base
}

func TestPublishedReleaseByPush(t *testing.T) {
	for _, autonomous := range []bool{false, true} {
		t.Run(fmt.Sprint(autonomous), func(t *testing.T) {
			root, bare, calls, base := localPublication(t, autonomous)
			write(t, bare, "hooks/post-receive", "#!/bin/sh\nwhile read old new ref; do\n"+
				" if [ \"$ref\" = refs/heads/main ] && ! git diff --quiet \"$old\" \"$new\" -- code.txt; then echo \"$new\" >> launches; fi\ndone\n")
			if err := os.Chmod(filepath.Join(bare, "hooks", "post-receive"), 0755); err != nil {
				t.Fatal(err)
			}
			write(t, root, ".devkit/deploy.local", fmt.Sprintf("autonomous = %t\ndeploy_on_push = true\n", autonomous)+
				"deploy = touch \"$DEVKIT_PROJECT_ROOT/launched-twice\"\n"+
				"deploy_check = test \"$DEVKIT_PUBLISHED_SHA\" = \"$(git rev-parse HEAD)\" && test \"$DEVKIT_DEPLOY_APP\" = default && test \"$(cat \"$DEVKIT_PROJECT_ROOT/provider\")\" = \"$DEVKIT_PUBLISHED_SHA\"\n")
			if _, err := cmdPush(root, PushParams{}); err != nil {
				t.Fatal(err)
			}
			if !autonomous {
				req, err := publication.CurrentRequest(root)
				if err != nil || req == nil || gitT(t, bare, "rev-parse", "main") != base {
					t.Fatalf("до согласия требуется исходное состояние: %+v %v", req, err)
				}
				if _, err := cmdDeploy(root, "XR-001"); err == nil {
					t.Fatal("выпуск без публикации")
				}
				if err := publication.Reply(root, req.ID, "fixture", "да"); err != nil {
					t.Fatal(err)
				}
				if _, err := cmdPush(root, PushParams{}); err != nil {
					t.Fatal(err)
				}
			}
			published := gitT(t, bare, "rev-parse", "main")
			if autonomous {
				cfg, err := os.ReadFile(filepath.Join(root, deployConfigPath))
				if err != nil {
					t.Fatal(err)
				}
				write(t, root, deployConfigPath, strings.Replace(string(cfg), "deploy_on_push = true", "deploy_on_push = false", 1))
			}

			gitT(t, root, "commit", "--allow-empty", "-m", "Local main advanced")
			write(t, root, "provider", base+"\n")
			if _, err := cmdDeploy(root, "XR-001"); err == nil {
				t.Fatal("чужая версия прошла сверку")
			}
			if got := gitT(t, root, "rev-parse", "deployed"); got != base {
				t.Fatalf("точка выката сдвинулась до подтверждения: %s", got)
			}
			if log, _ := os.ReadFile(calls); strings.Contains(string(log), "move XR-001 check\n") {
				t.Fatalf("Check выставлен до подтверждения: %q", log)
			}
			st, err := cmdStatus(root)
			if err != nil || !strings.Contains(st, published) {
				t.Fatalf("статус не называет опубликованную версию: %q %v", st, err)
			}
			write(t, root, "provider", published+"\n")
			if _, err := cmdShip(root, ShipParams{Drain: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := cmdDeploy(root, "XR-001"); err != nil {
				t.Fatal(err)
			}
			if got := gitT(t, root, "rev-parse", "deployed"); got != published {
				t.Fatalf("точка выката %s, ожидалась %s", got, published)
			}
			if _, err := os.Stat(filepath.Join(root, "launched-twice")); !os.IsNotExist(err) {
				t.Fatal("выпуск по пушу запустили отдельной командой")
			}
			launches, err := os.ReadFile(filepath.Join(bare, "launches"))
			if err != nil || string(launches) != published+"\n" {
				t.Fatalf("неожиданные публикации: %q %v", launches, err)
			}
		})
	}
}

func TestPublishedReleaseCommandReconcilesUnknownOutcome(t *testing.T) {
	root, bare, calls, base := localPublication(t, true)
	write(t, root, ".devkit/deploy.local", "autonomous = true\n"+
		"deploy = test \"$DEVKIT_PUBLISHED_SHA\" = \"$(git rev-parse HEAD)\" && echo launch >> \"$DEVKIT_PROJECT_ROOT/launches\" && exit 1\n"+
		"deploy_check = test -f \"$DEVKIT_PROJECT_ROOT/confirmed\"\n")
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatal(err)
	}
	published := gitT(t, bare, "rev-parse", "main")
	gitT(t, root, "commit", "--allow-empty", "-m", "Local main advanced")
	if _, err := cmdDeploy(root, "XR-001"); err == nil {
		t.Fatal("неопределённый результат вернулся как успех")
	}
	recs, err := publication.ForBranch(root, "refs/heads/main")
	if err != nil || len(recs) != 1 {
		t.Fatalf("публикация: %+v %v", recs, err)
	}
	a, err := release.Read(root, recs[0])
	if err != nil || a == nil || a.Complete || a.Apps[0].State != release.Starting {
		t.Fatalf("не записана попытка выпуска: %+v %v", a, err)
	}
	if gitT(t, root, "rev-parse", "deployed") != base {
		t.Fatal("deployed сдвинут до подтверждения")
	}
	if _, err := cmdShip(root, ShipParams{}); err == nil {
		t.Fatal("сверка прошла до появления результата")
	}
	write(t, root, "confirmed", "ready\n")
	if _, err := cmdShip(root, ShipParams{}); err != nil {
		t.Fatal(err)
	}
	a, err = release.Read(root, recs[0])
	if err != nil || a == nil || !a.Complete || a.Apps[0].State != release.Confirmed {
		t.Fatalf("результат не сохранён: %+v %v", a, err)
	}
	if gitT(t, root, "rev-parse", "deployed") != published {
		t.Fatal("выкат записан на другую версию")
	}
	launches, err := os.ReadFile(filepath.Join(root, "launches"))
	if err != nil || string(launches) != "launch\n" {
		t.Fatalf("внешняя команда повторилась: %q %v", launches, err)
	}
	if log, _ := os.ReadFile(calls); strings.Count(string(log), "move XR-001 check\n") != 1 {
		t.Fatalf("результат не дошёл до Check один раз: %q", log)
	}
}

func TestPublishedReleaseLegacyActionsWaitRetries(t *testing.T) {
	root, bare, _, base := localPublication(t, true)
	write(t, root, ".devkit/deploy.local", "autonomous = true\ndeploy = bash deploy/wait-for-actions.sh\n")
	write(t, root, "deploy/wait-for-actions.sh", "test \"$(git rev-parse HEAD)\" = \"$DEVKIT_PUBLISHED_SHA\" && test -f \"$DEVKIT_PROJECT_ROOT/confirmed\"\n")
	gitT(t, root, "add", "deploy/wait-for-actions.sh")
	gitT(t, root, "commit", "-m", "fix: XR-001 script")
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatal(err)
	}
	published := gitT(t, bare, "rev-parse", "main")
	if _, err := cmdDeploy(root, "XR-001"); err == nil {
		t.Fatal("wait script unexpectedly succeeded")
	}
	if gitT(t, root, "rev-parse", "deployed") != base {
		t.Fatal("tag advanced before confirmation")
	}
	gitT(t, root, "commit", "--allow-empty", "-m", "Move local main")
	write(t, root, "confirmed", "ready\n")
	if _, err := cmdShip(root, ShipParams{Drain: true}); err != nil {
		t.Fatal(err)
	}
	if gitT(t, root, "rev-parse", "deployed") != published {
		t.Fatal("legacy watcher checked a different revision")
	}
}

func TestPublishedReleaseRestartsOnlyOnProvenAbsence(t *testing.T) {
	root, bare, _, base := localPublication(t, true)
	write(t, root, ".devkit/deploy.local", "autonomous = true\n"+
		"deploy = echo launch >> \"$DEVKIT_PROJECT_ROOT/launches\"; test -f \"$DEVKIT_PROJECT_ROOT/ready\" && touch \"$DEVKIT_PROJECT_ROOT/installed\"\n"+
		"deploy_check = if test -f \"$DEVKIT_PROJECT_ROOT/installed\"; then exit 0; fi; if test -f \"$DEVKIT_PROJECT_ROOT/absent\"; then exit 3; fi; exit 1\n")
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdDeploy(root, "XR-001"); err == nil {
		t.Fatal("failed command reported success")
	}
	if _, err := cmdDeploy(root, "XR-001"); err == nil {
		t.Fatal("ambiguous check reported success")
	}
	launches, err := os.ReadFile(filepath.Join(root, "launches"))
	if err != nil || string(launches) != "launch\n" || gitT(t, root, "rev-parse", "deployed") != base {
		t.Fatalf("ambiguous check advanced the release: %q %v", launches, err)
	}
	write(t, root, "absent", "confirmed\n")
	write(t, root, "ready", "yes\n")
	if _, err := cmdDeploy(root, "XR-001"); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdDeploy(root, "XR-001"); err != nil {
		t.Fatal(err)
	}
	launches, err = os.ReadFile(filepath.Join(root, "launches"))
	if err != nil || string(launches) != "launch\nlaunch\n" ||
		gitT(t, root, "rev-parse", "deployed") != gitT(t, bare, "rev-parse", "deployed") {
		t.Fatalf("release was not recovered exactly once: %q %v", launches, err)
	}
}

func TestPublishedReleaseLegacyReceiptProbesBeforeDispatch(t *testing.T) {
	for _, installed := range []bool{false, true} {
		t.Run(fmt.Sprint(installed), func(t *testing.T) {
			root, bare, _, _ := localPublication(t, true)
			pushed, err := publication.Publish(root, "refs/heads/main", publication.Options{
				Autonomous: true,
				Validate: func(s *publication.Snapshot, _ publication.Destination) error {
					b, err := loadBoardRef(root, s.PublishedSHA)
					if err != nil {
						return err
					}
					return publicationTasks(root, s, b, false)
				},
			})
			if err != nil || pushed.Record == nil || pushed.Record.ReleaseMode != "" {
				t.Fatalf("ожидалась старая запись публикации: %+v, %v", pushed, err)
			}
			p := *pushed.Record
			if installed {
				write(t, root, "installed", "ready\n")
			}
			write(t, root, ".devkit/deploy.local", "autonomous = true\n"+
				"deploy = echo launch >> \"$DEVKIT_PROJECT_ROOT/launches\"; touch \"$DEVKIT_PROJECT_ROOT/installed\"\n"+
				"deploy_check = if test -f \"$DEVKIT_PROJECT_ROOT/installed\"; then exit 0; fi; exit 3\n")
			if _, err := cmdShip(root, ShipParams{}); err != nil {
				t.Fatal(err)
			}
			if gitT(t, bare, "rev-parse", "deployed") != p.PublishedSHA {
				t.Fatal("выпуск не привязан к старой публикации")
			}
			launches, err := os.ReadFile(filepath.Join(root, "launches"))
			if installed {
				if !os.IsNotExist(err) {
					t.Fatalf("старый выпуск повторился: %q %v", launches, err)
				}
			} else if err != nil || string(launches) != "launch\n" {
				t.Fatalf("отсутствующий выпуск не начался: %q %v", launches, err)
			}
		})
	}
}

func TestPublishedTaskScopeExcludesBoardMentions(t *testing.T) {
	root, _ := setup(t, rowInProg+rowInProg3, "")
	merged := gitT(t, root, "rev-parse", "HEAD")
	write(t, root, "docs/tasks/XR-001.md", "# XR-001\n\n## Выкат\n\n- Слито: "+merged+"\n")
	write(t, root, "docs/tasks/XR-003.md", "# XR-003\n\nВзята по зависимости.\n")
	gitT(t, root, "add", "docs/tasks")
	gitT(t, root, "commit", "-m", "docs(tasks): XR-003 стартует по взводу")
	board := gitT(t, root, "rev-parse", "HEAD")
	p := publication.Record{Snapshot: publication.Snapshot{PublishedSHA: board, Tasks: []publication.Task{
		{ID: "XR-001", MergeSHA: merged},
		{ID: "XR-003", MergeSHA: board},
	}}}
	tasks, err := publishedTaskScope(root, p)
	if err != nil || len(tasks) != 1 || tasks[0].ID != "XR-001" {
		t.Fatalf("выпуск захватил только упомянутую карточку: %+v %v", tasks, err)
	}
}

func TestPublishedDevkitBuildUsesPinnedScript(t *testing.T) {
	root, bare, _, _ := localPublication(t, true)
	shim := t.TempDir()
	write(t, shim, "devkitctl", "#!/bin/sh\ntouch \"$DEVKIT_PROJECT_ROOT/wrong-builder\"\nexit 87\n")
	if err := os.Chmod(filepath.Join(shim, "devkitctl"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	const entry = "tools/devkitctl/devkitctl.py"
	write(t, root, "tools/shipctl/go.mod", "module github.com/dronrider/devkit/tools/shipctl\n")
	write(t, root, entry, "import os, pathlib, subprocess, sys\n"+
		"assert sys.argv[1:] == ['build']\n"+
		"assert subprocess.check_output(['git', 'rev-parse', 'HEAD'], text=True).strip() == os.environ['DEVKIT_PUBLISHED_SHA']\n"+
		"(pathlib.Path(os.environ['DEVKIT_PROJECT_ROOT']) / 'builder').write_text('published')\n")
	gitT(t, root, "add", "tools")
	gitT(t, root, "commit", "-m", "fix: XR-001 синтетическая сборка")
	writeDeployCfg(t, root, "autonomous = true\ndeploy = devkitctl build\n")
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatal(err)
	}
	published := gitT(t, bare, "rev-parse", "main")
	write(t, root, entry, "raise SystemExit('mutable main')\n")
	gitT(t, root, "add", entry)
	gitT(t, root, "commit", "-m", "chore: более поздняя сборка")
	if _, err := cmdDeploy(root, "XR-001"); err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(filepath.Join(root, "builder"))
	if err != nil || string(marker) != "published" || gitT(t, root, "rev-parse", "deployed") != published {
		t.Fatalf("сборка ушла мимо опубликованного дерева: %q %v", marker, err)
	}
	if _, err := os.Stat(filepath.Join(root, "wrong-builder")); !os.IsNotExist(err) {
		t.Fatal("вызвана установленная обёртка вместо скрипта из опубликованного дерева")
	}
}

func TestPinnedDevkitBuildLeavesOtherCommandsIntact(t *testing.T) {
	checkout := t.TempDir()
	for _, command := range []string{"devkitctl build", "devkitctl build --release", "my-build", "devkitctl build && touch fixture", "devkitctl\nbuild"} {
		got, err := pinnedDeployCommand(checkout, command)
		if err != nil || command != got {
			t.Fatalf("чужая команда изменена: %q %v", got, err)
		}
	}
}

func TestPinnedDevkitBuildRejectsExternalScript(t *testing.T) {
	checkout := t.TempDir()
	another := t.TempDir()
	write(t, checkout, "tools/shipctl/go.mod", "module github.com/dronrider/devkit/tools/shipctl\n")
	write(t, another, "devkitctl.py", "raise SystemExit('another checkout')\n")
	if err := os.Symlink(another, filepath.Join(checkout, "tools", "devkitctl")); err != nil {
		t.Fatal(err)
	}
	if _, err := pinnedDeployCommand(checkout, "devkitctl build"); err == nil {
		t.Fatal("скрипт сборки оказался за пределами закреплённого дерева")
	}
}

func TestPublishedReleaseUsesLatestMergeEntry(t *testing.T) {
	root, bare, _, _ := localPublication(t, true)
	writeDeployCfg(t, root, "autonomous = true\ndeploy = echo \"$DEVKIT_PUBLISHED_SHA\" >> \"$DEVKIT_PROJECT_ROOT/releases\"\n")
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatal(err)
	}
	first := gitT(t, bare, "rev-parse", "main")
	if _, err := cmdDeploy(root, "XR-001"); err != nil {
		t.Fatal(err)
	}
	write(t, root, "code.txt", "second round\n")
	gitT(t, root, "add", "code.txt")
	gitT(t, root, "commit", "-m", "fix: XR-001 второй круг")
	base := gitT(t, root, "rev-parse", "HEAD")
	write(t, root, "code.txt", "second round final\n")
	gitT(t, root, "add", "code.txt")
	gitT(t, root, "commit", "-m", "fix: XR-001 завершить второй круг")
	current := gitT(t, root, "rev-parse", "HEAD")
	if _, err := recordMerge(root, "XR-001", []string{current, base}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatal(err)
	}
	second := gitT(t, bare, "rev-parse", "main")
	for i := 0; i < 2; i++ {
		if _, err := cmdDeploy(root, "XR-001"); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(filepath.Join(root, "releases"))
	if err != nil || string(got) != first+"\n"+second+"\n" ||
		gitT(t, root, "rev-parse", "deployed") != second {
		t.Fatalf("выпуск второго круга не подтверждён: %q %v", got, err)
	}
}

func TestPublishedReleaseWithoutConfigHoldsNextPublication(t *testing.T) {
	root, bare, _, base := localPublication(t, true)
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatal(err)
	}
	published := gitT(t, bare, "rev-parse", "main")
	if err := os.Remove(filepath.Join(root, deployConfigPath)); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdDeploy(root, "XR-001"); err == nil || !strings.Contains(err.Error(), "команда deploy не задана") {
		t.Fatalf("отсутствие конфигурации не удержало выпуск: %v", err)
	}
	write(t, root, "code.txt", "next version\n")
	gitT(t, root, "add", "code.txt")
	gitT(t, root, "commit", "-m", "fix: XR-001 следующий состав")
	if _, err := cmdPush(root, PushParams{}); err == nil || !strings.Contains(err.Error(), "публикация ждёт завершения выпуска") {
		t.Fatalf("следующая публикация прошла без результата выпуска: %v", err)
	}
	if gitT(t, bare, "rev-parse", "main") != published || gitT(t, root, "rev-parse", "deployed") != base {
		t.Fatal("ожидание изменило опубликованную версию или deployed")
	}
	writeDeployCfg(t, root, "autonomous = true\ndeploy = true\n")
	if _, err := cmdDeploy(root, "XR-001"); err != nil {
		t.Fatal(err)
	}
	if gitT(t, root, "rev-parse", "deployed") != published {
		t.Fatal("после настройки не подтверждена исходная публикация")
	}
}
