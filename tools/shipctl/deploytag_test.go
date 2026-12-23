package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/publication"
)

// rowInProg5 это третья задача стенда: её выкатывает «машина А» вторым
// заходом, и именно её код попадает в окно выката отставшего клона.
const rowInProg5 = "| XR-005 | Третья мелочь | task | P3 | 8 (0+3+0+5+0) |  |\n"

// boardWith фиксирует состав доски стенда и пушит его: стаб taskctl из setup
// доску не правит, а следующему заходу нужен состав как после живого taskctl.
func boardWith(t *testing.T, root, inProg, check string) {
	t.Helper()
	board := "# Тест: задачи (префикс XR)\n\n" +
		"## In progress\n\n" + section(inProg) + "\n" +
		"## Check\n\n" + section(check) + "\n" +
		"## Backlog\n\n" + section("| XR-002 | Задел | task | P3 | 10 (0+5+0+0+5) |  |\n") + "\n" +
		"## Blocked\n\nНет.\n"
	write(t, root, "docs/TASKS.md", board)
	gitT(t, root, "add", "docs/TASKS.md")
	gitT(t, root, "commit", "-qm", "docs(tasks): доска стенда")
	gitT(t, root, "push", "-q", "origin", "main")
}

// staleClone собирает инцидент DK-1251 на стенде из двух машин. Машина A
// выкатывает XR-003 поездом и XR-005 одиночным слиянием, тег deployed уходит в
// origin за каждым выкатом. Клон B снимается после первого выката и потом
// подтягивает один main (fetch и fast-forward, как freshMain и git pull):
// существующий локальный тег при этом не двигается, и код второй машины
// попадает в окно deployed..main чужой задачей в Check.
func staleClone(t *testing.T) (a, b string) {
	t.Helper()
	a, _ = setup(t, rowInProg+rowInProg3+rowInProg5, "")
	taskWithScenario(t, a, "XR-003")
	taskWithScenario(t, a, "XR-005")
	bare := addRemote(t, a)
	writeDeployCfg(t, a, "autonomous = true\n")

	// Первый выкат на A: поезд заводит тег, ship катит его и двигает тег на
	// main, XR-003 уходит в Check.
	branchFor(t, a, "XR-003", "xr-003-fix", "c.txt")
	if _, err := cmdMerge(a, MergeParams{ID: "XR-003", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(a, ShipParams{Deploy: "true", Push: true}); err != nil {
		t.Fatal(err)
	}
	boardWith(t, a, rowInProg+rowInProg5, rowInProg3)
	// Smoke по первому выкату освобождает очередь: без отметки второй выкат
	// на A уходил бы в поезд вместо деплоя.
	if _, err := cmdSmoke(a, SmokeParams{ID: "XR-003", Push: true}); err != nil {
		t.Fatal(err)
	}

	// Клон снимается после первого выката: его локальный тег стоит на первой
	// точке и при последующих fetch уже не двигается.
	parent := t.TempDir()
	gitT(t, parent, "clone", "-q", bare, "cloneB")
	b = filepath.Join(parent, "cloneB")
	gitT(t, b, "config", "user.email", "test@test")
	gitT(t, b, "config", "user.name", "test")

	// Сливаем XR-005 локально. Отдельный выпуск двигает тег в origin.
	branchFor(t, a, "XR-005", "xr-005-fix", "d.txt")
	if _, err := cmdMerge(a, MergeParams{ID: "XR-005", Test: "true"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(a, ShipParams{Deploy: "true", Push: true}); err != nil {
		t.Fatal(err)
	}
	boardWith(t, a, rowInProg, rowInProg3+rowInProg5)

	// B подтягивает main, как это делает freshMain: локальный тег остаётся на
	// первой точке, и выкаченный XR-005 попадает в окно deployed..main.
	gitT(t, b, "fetch", "origin", "main")
	gitT(t, b, "merge", "--ff-only", "origin/main")
	return a, b
}

// TestMergeSurvivesForeignDeploy: слияние на второй машине проходит, когда
// чужой выкат уже в origin. До DK-1251 код чужой задачи в Check попадал по
// отставшему тегу в окно выката, объявлялся strays и ронял слияние; теперь
// тег подтягивается до расчёта состава, а чужой Check без smoke переводит
// слияние в поездной режим, но не останавливает его.
func TestMergeSurvivesForeignDeploy(t *testing.T) {
	t.Parallel()
	_, b := staleClone(t)

	branchFor(t, b, "XR-001", "xr-001-fix", "b.txt")
	msg, err := cmdMerge(b, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatalf("слияние на отставшем клоне отказало: %v\n%s", err, msg)
	}
	log := gitT(t, b, "log", "main", "--format=%s")
	if !strings.Contains(log, "fix: XR-001 правка") {
		t.Fatalf("правка XR-001 не доехала до main отставшего клона:\n%s", log)
	}
}

// TestStatusSyncsDeployTag: status на отставшем клоне сверяет тег с origin и
// не рисует аномалию окна на ровном месте (кейс 2 постановки).
func TestStatusSyncsDeployTag(t *testing.T) {
	t.Parallel()
	_, b := staleClone(t)

	msg, err := cmdStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg, "аномалия") {
		t.Fatalf("status увидел аномалию окна выката на отставшем клоне:\n%s", msg)
	}
	remote := strings.Fields(gitT(t, b, "ls-remote", "origin", "refs/tags/"+deployTag))
	if len(remote) == 0 {
		t.Fatal("на origin нет тега, стенд собран неверно")
	}
	if local := gitT(t, b, "rev-parse", deployTag); local != remote[0] {
		t.Fatalf("тег не подтянут с origin: локально %s, на origin %s", local, remote[0])
	}
}

// TestStatusUnreachableOriginKeepsLocalWindow: при недоступном origin окно
// выката остаётся по локальному тегу, а пометка называет причину, иначе
// «всё сверено» на вид неотличимо от правды.
func TestStatusUnreachableOriginKeepsLocalWindow(t *testing.T) {
	t.Parallel()
	_, b := staleClone(t)
	gitT(t, b, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "origin-нет"))

	msg, err := cmdStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "не сверен с origin") {
		t.Fatalf("status промолчал про несверенный тег:\n%s", msg)
	}
	if !strings.Contains(msg, "аномалия") {
		t.Fatalf("окно обязано считаться по локальному тегу и показать аномалию:\n%s", msg)
	}
}

// TestSmokeOnStaleCloneSeesDeploy: smoke отмечается задаче с непроверенным
// выкатом, а выкат виден по тегу. На отставшем клоне тег не находил выкат у
// задачи в Check, отметка не ставилась вовсе (кейс 3 постановки), из-за чего
// очередь не освобождалась и закрытие задачи вставало.
func TestSmokeOnStaleCloneSeesDeploy(t *testing.T) {
	t.Parallel()
	_, b := staleClone(t)

	msg, err := cmdSmoke(b, SmokeParams{ID: "XR-005"})
	if err != nil {
		t.Fatalf("smoke на отставшем клоне отказал: %v\n%s", err, msg)
	}
	if !strings.Contains(msg, "smoke за XR-005 отмечен") {
		t.Fatalf("отметка smoke не поставлена: %q", msg)
	}
}

// TestStatusDeployTagDirection: направление сверки тега в status. Тег
// двигается только вперёд за origin: свой непушенный выкат не откатывается
// назад (кейс 4 постановки), тега нет на origin значит локальное состояние
// остаётся, а при недоступном origin пометка называет причину. Случай «тега
// нет вообще» не поглощается: тег не заводится из ничего (открытая строка
// DK-077).
func TestStatusDeployTagDirection(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	write(t, root, "code.txt", "second\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "feat: XR-001 вторая правка")
	gitT(t, root, "push", "-q", "origin", "main")
	c1 := gitT(t, root, "rev-parse", "HEAD~1")
	c2 := gitT(t, root, "rev-parse", "HEAD")

	// Ни локального тега, ни тега на origin: status молчит и тег не заводит.
	msg, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg, "не сверен") || hasTag(root) {
		t.Fatalf("тег заведён из ничего или сверен с пустым origin: %q", msg)
	}

	// Origin впереди: локальный тег уезжает за ним.
	gitT(t, root, "tag", "--no-sign", deployTag, c1)
	gitT(t, root, "push", "-qf", "origin", deployTag)
	gitT(t, root, "push", "-qf", "origin", c2+":refs/tags/"+deployTag)
	if _, err := cmdStatus(root); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, root, "rev-parse", deployTag); got != c2 {
		t.Fatalf("тег не догнал origin: %s, ждал %s", got, c2)
	}

	// Свой непушенный выкат: origin позади, локальная точка не откатывается.
	gitT(t, root, "push", "-qf", "origin", c1+":refs/tags/"+deployTag)
	if _, err := cmdStatus(root); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, root, "rev-parse", deployTag); got != c2 {
		t.Fatalf("тег откатился назад за origin: %s", got)
	}

	// Локального тега нет, на origin есть: тег заводится с origin.
	gitT(t, root, "tag", "-d", deployTag)
	gitT(t, root, "push", "-qf", "origin", c2+":refs/tags/"+deployTag)
	if _, err := cmdStatus(root); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, root, "rev-parse", deployTag); got != c2 {
		t.Fatalf("тег не заведён с origin: %s", got)
	}

	// Тега на origin нет, локальный есть: состояние остаётся, ошибки нет.
	gitT(t, root, "push", "-q", "origin", ":refs/tags/"+deployTag)
	msg, err = cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, root, "rev-parse", deployTag); got != c2 {
		t.Fatalf("локальный тег потерян при пустом origin: %s", got)
	}
	if strings.Contains(msg, "не сверен") {
		t.Fatalf("пустой origin выдан за недоступный: %q", msg)
	}

	// Недоступный origin: окно остаётся по локальному тегу, пометка видна.
	gitT(t, root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "origin-нет"))
	msg, err = cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "не сверен с origin") {
		t.Fatalf("status промолчал про несверенный тег:\n%s", msg)
	}

	// Без настроенного origin сверять не с чем, тихо.
	gitT(t, root, "remote", "remove", "origin")
	msg, err = cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg, "не сверен") {
		t.Fatalf("без origin сверки не было, а пометка есть: %q", msg)
	}
}

func TestPushChecksDeployedAtItsDestination(t *testing.T) {
	for _, test := range []struct {
		name      string
		split     bool
		pushAhead bool
	}{
		{name: "stale local tag", pushAhead: true},
		{name: "different push URL", split: true, pushAhead: true},
		{name: "newer fetch tag belongs to another destination", split: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, _ := setup(t, rowInProg, rowCheck)
			fetch := addRemote(t, root)
			push := fetch
			if test.split {
				push = t.TempDir()
				gitT(t, push, "init", "-q", "--bare", "-b", "main")
				gitT(t, root, "remote", "set-url", "--push", "origin", "file://"+push)
			}
			base := gitT(t, root, "rev-parse", "main")
			deployedCheckTask(t, root, "XR-009", "")
			published := gitT(t, root, "rev-parse", "main")
			gitT(t, root, "push", "-q", "origin", "main")
			gitT(t, root, "tag", deployTag, base)
			remoteTag := base
			if test.pushAhead {
				remoteTag = published
			} else {
				gitT(t, root, "tag", "-f", deployTag, published)
			}
			gitT(t, push, "tag", deployTag, remoteTag)
			if test.split {
				gitT(t, root, "push", "-q", fetch, "main")
				localTag := gitT(t, root, "rev-parse", deployTag)
				gitT(t, fetch, "tag", deployTag, localTag)
			}
			writeDeployCfg(t, root, "autonomous = true\n")
			codeCommit(t, root, "XR-001", "one.txt")
			tip := gitT(t, root, "rev-parse", "main")

			_, err := cmdPush(root, PushParams{})
			got := gitT(t, push, "rev-parse", "main")
			if test.pushAhead {
				if err == nil || !strings.Contains(err.Error(), "ждёт проверки выката: XR-009") || got != published {
					t.Fatalf("очередь фактического origin не остановила отправку: %s, %v", got, err)
				}
			} else if err != nil || got != tip {
				t.Fatalf("тег другого origin остановил отправку: %s, %v", got, err)
			}
		})
	}
}

func TestRevertCompensatesDeployedCheckTask(t *testing.T) {
	const otherCheck = "| XR-010 | Другая задача | task | P2 | 30 (25+5+0+0+0) |  |\n"
	for _, tc := range []struct {
		name, test, blockedBy                             string
		secondCheck, pendingLocal, pendingRemote, request bool
	}{
		{name: "tested rollback", test: "true"},
		{name: "untested rollback", blockedBy: "XR-009"},
		{name: "failed test", test: "false", blockedBy: "тесты после отката красные"},
		{name: "changed tip after test", test: "git commit --allow-empty -m 'docs(tasks): XR-009 лишний коммит'", blockedBy: "локальная ветка изменилась"},
		{name: "other deployed task", test: "true", secondCheck: true, blockedBy: "XR-010"},
		{name: "unpublished code", test: "true", pendingLocal: true, blockedBy: "XR-009"},
		{name: "published but undeployed code", test: "true", pendingRemote: true, blockedBy: "XR-009"},
		{name: "existing question", test: "true", request: true, blockedBy: "XR-009"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := rowCheck
			if tc.secondCheck {
				check += otherCheck
			}
			root, _ := setup(t, rowInProg, check)
			bare := addRemote(t, root)
			base := gitT(t, root, "rev-parse", "main")
			deployedCheckTask(t, root, "XR-009", "")
			if tc.secondCheck {
				deployedCheckTask(t, root, "XR-010", "")
			}
			deployed := gitT(t, root, "rev-parse", "main")
			if tc.request {
				result, err := publication.Publish(root, "refs/heads/main", publication.Options{})
				if err != nil || result.Request == nil {
					t.Fatalf("не подготовлен запрос публикации: %+v, %v", result, err)
				}
			}
			// The rollback starts with a stale local tag and the server tag
			// names the unverified code. A later board commit is already public.
			gitT(t, root, "tag", deployTag, base)
			gitT(t, root, "push", "-q", "origin", deployed+":refs/tags/"+deployTag)
			boardCommit(t, root, "XR-009", "слито в Check")
			if tc.pendingRemote {
				codeCommit(t, root, "XR-001", "another.txt")
			}
			gitT(t, root, "push", "-q", "origin", "main")
			before := gitT(t, bare, "rev-parse", "main")
			if tc.pendingLocal {
				codeCommit(t, root, "XR-001", "another.txt")
			}
			writeDeployCfg(t, root, "autonomous = true\ndeploy = touch redeployed.marker\n")

			msg, err := cmdRevert(root, RevertParams{ID: "XR-009", Test: tc.test})
			_, markerErr := os.Stat(filepath.Join(root, "redeployed.marker"))
			got := gitT(t, bare, "rev-parse", "main")
			tag := gitT(t, bare, "rev-parse", deployTag)
			if tc.blockedBy != "" {
				if err == nil || !strings.Contains(err.Error(), tc.blockedBy) ||
					got != before || tag != deployed || !os.IsNotExist(markerErr) {
					t.Fatalf("ожидался отказ %q без отправки и выката: %s, %s, %v, %v", tc.blockedBy, got, tag, err, markerErr)
				}
				return
			}
			if err != nil || markerErr != nil || !strings.Contains(msg, "повторный выкат прошёл") {
				t.Fatalf("компенсация не доехала: %v, %v\n%s", err, markerErr, msg)
			}
			if head := gitT(t, root, "rev-parse", "main"); got != head || got == before {
				t.Fatalf("откат и доска не опубликованы: origin %s, main %s, до отката %s", got, head, before)
			}
			if parent := gitT(t, bare, "rev-parse", tag+"^"); parent != before {
				t.Fatalf("тег должен указывать на единственный компенсирующий коммит: %s", tag)
			}
			if files := gitT(t, bare, "ls-tree", "-r", "--name-only", tag, "--", "XR-009.txt"); files != "" {
				t.Fatalf("развёрнутый файл остался в теге: %q", files)
			}
		})
	}
}

func TestInvalidDeployedOnOriginOnlyBlocksCode(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	blob := gitT(t, root, "rev-parse", "HEAD:code.txt")
	gitT(t, bare, "update-ref", "refs/tags/"+deployTag, blob)
	boardCommit(t, root, "XR-001", "ход")
	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatalf("доска зависит от тега другого этапа: %v", err)
	}
	before := gitT(t, bare, "rev-parse", "main")
	if local := gitT(t, root, "rev-parse", "main"); local != before {
		t.Fatalf("чистая доска осталась локально: %s", local)
	}

	writeDeployCfg(t, root, "autonomous = true\n")
	codeCommit(t, root, "XR-001", "one.txt")
	if _, err := cmdPush(root, PushParams{}); err == nil || !strings.Contains(err.Error(), "refs/tags/deployed") {
		t.Fatalf("публикация прошла с некорректным тегом: %v", err)
	}
	if got := gitT(t, bare, "rev-parse", "main"); got != before {
		t.Fatalf("код опубликован без сверки очереди: %s", got)
	}
}

func TestRevertCompensationWithConsent(t *testing.T) {
	for _, drift := range []bool{false, true} {
		name := "exact confirmed rollback"
		if drift {
			name = "local composition changed"
		}
		t.Run(name, func(t *testing.T) {
			root, _ := setup(t, rowInProg, rowCheck)
			bare := addRemote(t, root)
			deployedCheckTask(t, root, "XR-009", "")
			deployed := gitT(t, root, "rev-parse", "main")
			gitT(t, root, "tag", deployTag, deployed)
			gitT(t, root, "push", "-q", "origin", "main", deployTag)
			writeDeployCfg(t, root, "autonomous = false\ndeploy = git rev-parse HEAD > installed-sha\n")

			msg, err := cmdRevert(root, RevertParams{ID: "XR-009", Test: "true", Push: true})
			r, requestErr := publication.CurrentRequest(root)
			rollback := gitT(t, root, "rev-parse", "main")
			if err != nil || requestErr != nil || r == nil || r.BaseSHA != deployed || r.PublishedSHA != rollback ||
				!strings.Contains(msg, "shipctl revert XR-009 --resume") {
				t.Fatalf("вопрос о точном откате не сохранён: %s, %+v, %v, %v", msg, r, err, requestErr)
			}
			question, err := cmdPush(root, PushParams{Question: true})
			if err != nil || !strings.Contains(question, r.ID) || !strings.Contains(question, rollback) ||
				!strings.Contains(question, "shipctl revert XR-009 --resume") {
				t.Fatalf("вопрос и команда продолжения не читаются отдельно: %s, %v", question, err)
			}
			if _, err = cmdRevert(root, RevertParams{ID: "XR-009", Resume: true}); err != nil {
				t.Fatalf("повтор не вернул сохранённый вопрос: %v", err)
			}
			if _, err = cmdPush(root, PushParams{AnswerID: r.ID, Answer: "no"}); err != nil {
				t.Fatal(err)
			}
			if _, err = cmdRevert(root, RevertParams{ID: "XR-009", Resume: true, Renew: true}); err != nil {
				t.Fatalf("не удалось создать новый вопрос после отказа: %v", err)
			}
			renewed, err := publication.CurrentRequest(root)
			if err != nil || renewed == nil || renewed.ID == r.ID || renewed.PublishedSHA != rollback {
				t.Fatalf("новый вопрос привязан к другому составу: %+v, %v", renewed, err)
			}
			if response, err := cmdPush(root, PushParams{AnswerID: renewed.ID, Answer: "yes"}); err != nil ||
				!strings.Contains(response, "shipctl revert XR-009 --resume") {
				t.Fatalf("ответ не назвал команду продолжения: %s, %v", response, err)
			}
			if push, err := cmdPush(root, PushParams{}); err != nil || !strings.Contains(push, "shipctl revert XR-009 --resume") {
				t.Fatalf("обычный push не назвал команду продолжения: %s, %v", push, err)
			}
			if got := gitT(t, bare, "rev-parse", "main"); got != deployed {
				t.Fatalf("откат отправлен до явного возобновления: %s", got)
			}
			if _, err = os.Stat(filepath.Join(root, "installed-sha")); !os.IsNotExist(err) {
				t.Fatalf("установка началась до возобновления: %v", err)
			}

			if drift {
				codeCommit(t, root, "XR-001", "another.txt")
			}
			msg, err = cmdRevert(root, RevertParams{ID: "XR-009", Resume: true})
			installed, readErr := os.ReadFile(filepath.Join(root, "installed-sha"))
			tag := gitT(t, bare, "rev-parse", deployTag)
			if drift {
				if err == nil || !strings.Contains(err.Error(), "основное дерево изменилось") ||
					tag != deployed || !os.IsNotExist(readErr) || gitT(t, bare, "rev-parse", "main") != deployed {
					t.Fatalf("согласие на старый откат пронесло новый код: %s, %s, %v, %v", msg, tag, err, readErr)
				}
			} else if err != nil || !os.IsNotExist(readErr) || tag != rollback ||
				!strings.Contains(msg, "повторный выкат за пользователем") ||
				gitT(t, bare, "rev-parse", "main") != gitT(t, root, "rev-parse", "main") {
				t.Fatalf("ручной откат не опубликован на согласованном SHA: тег %s, установка %q, %v, %v, %s", tag, installed, err, readErr, msg)
			}
		})
	}
}

func TestRevertRejectsLocalDrift(t *testing.T) {
	const drift = "echo changed > drift.txt\ngit add drift.txt\ngit -c commit.gpgsign=false commit -qm 'feat: XR-001 другая работа'\n"
	for _, tc := range []struct {
		name string
		hook bool
		want string
	}{
		{name: "during push", hook: true, want: "повторный выкат не запускался"},
		{name: "during deploy", want: "результат повторного выката не записан"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := setup(t, rowInProg, rowCheck)
			bare := addRemote(t, root)
			deployedCheckTask(t, root, "XR-009", "")
			deployed := gitT(t, root, "rev-parse", "main")
			gitT(t, root, "tag", deployTag, deployed)
			gitT(t, root, "push", "-q", "origin", "main", deployTag)
			if tc.hook {
				write(t, root, ".git/hooks/pre-push", "#!/bin/sh\n"+drift)
				if err := os.Chmod(filepath.Join(root, ".git", "hooks", "pre-push"), 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				write(t, root, ".devkit/deploy-test.sh", "#!/bin/sh\ngit rev-parse HEAD > installed-sha\n"+drift)
			}
			deploy := "git rev-parse HEAD > installed-sha"
			if !tc.hook {
				deploy = "sh .devkit/deploy-test.sh"
			}
			writeDeployCfg(t, root, "autonomous = true\ndeploy = "+deploy+"\n")

			_, err := cmdRevert(root, RevertParams{ID: "XR-009", Test: "true"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("изменение дерева не обнаружено: %v", err)
			}
			tag := gitT(t, bare, "rev-parse", deployTag)
			remote := gitT(t, bare, "rev-parse", "main")
			if parent := gitT(t, root, "rev-parse", "main^"); tag != deployed || remote == deployed || remote != parent {
				t.Fatalf("изменился тег или отправлен другой коммит: %s, %s, %s", tag, remote, parent)
			}
			installed, err := os.ReadFile(filepath.Join(root, "installed-sha"))
			if tc.hook && !os.IsNotExist(err) || !tc.hook && (err != nil || strings.TrimSpace(string(installed)) != remote) {
				t.Fatalf("неожиданная установка при сдвиге дерева: %q, %v", installed, err)
			}
		})
	}
}

func TestRevertRecoversAcceptedCompensation(t *testing.T) {
	root, _ := setup(t, rowInProg, rowCheck)
	bare := addRemote(t, root)
	deployedCheckTask(t, root, "XR-009", "")
	deployed := gitT(t, root, "rev-parse", "main")
	gitT(t, root, "tag", deployTag, deployed)
	gitT(t, root, "push", "-q", "origin", "main", deployTag)
	writeDeployCfg(t, root, "autonomous = false\n")
	if _, err := cmdRevert(root, RevertParams{ID: "XR-009", Test: "true", Push: true}); err != nil {
		t.Fatal(err)
	}
	rollback := gitT(t, root, "rev-parse", "main")
	q, err := publication.CurrentRequest(root)
	if err != nil || q == nil {
		t.Fatalf("запрос не сохранён: %v", err)
	}
	if _, err := cmdPush(root, PushParams{AnswerID: q.ID, Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(bare, "hooks", "post-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ncat >> accepted\n"), 0700); err != nil {
		t.Fatal(err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	path := os.Getenv("PATH")
	t.Setenv("PATH", shim+string(os.PathListSeparator)+path)
	marker := filepath.Join(shim, "observe")
	sh := fmt.Sprintf(`#!/bin/sh
sub="$1"
if [ "$sub" = "-C" ]; then sub="$3"; fi
case "$sub" in
push)
    %q "$@" || exit "$?"
    touch %q
    exit 0
    ;;
ls-remote)
    if [ -f %q ]; then
        rm -f %q
        exit 1
    fi
    ;;
esac
exec %q "$@"
`, realGit, marker, marker, marker, realGit)
	if err := os.WriteFile(filepath.Join(shim, "git"), []byte(sh), 0700); err != nil {
		t.Fatal(err)
	}
	resume := RevertParams{ID: "XR-009", Resume: true}
	if _, err = cmdRevert(root, resume); err == nil || !strings.Contains(err.Error(), "исход публикации") {
		t.Fatalf("не имитирована потеря подтверждения: %v", err)
	}
	t.Setenv("PATH", path)
	if got := gitT(t, bare, "rev-parse", "main"); got != rollback {
		t.Fatalf("первый запрос не принят: %s", got)
	}
	if _, err := cmdShip(root, ShipParams{}); err == nil || !strings.Contains(err.Error(), "shipctl revert XR-009 --resume") {
		t.Fatalf("обычный выпуск обошёл защищённый путь компенсации: %v", err)
	}

	if msg, err := cmdRevert(root, resume); err != nil || !strings.Contains(msg, "плейбуку проекта") {
		t.Fatalf("подтверждённый по origin откат не завершился: %s, %v", msg, err)
	}
	updates, err := os.ReadFile(filepath.Join(bare, "accepted"))
	if err != nil || strings.Count(string(updates), " "+rollback+" refs/heads/main\n") != 1 ||
		gitT(t, bare, "rev-parse", deployTag) != rollback {
		t.Fatalf("возобновление повторило публикацию или поставило другой тег: %s, %v", updates, err)
	}
}

func TestRevertWaitsForPublishedActionsVersion(t *testing.T) {
	for _, autonomous := range []bool{false, true} {
		t.Run(fmt.Sprint(autonomous), func(t *testing.T) {
			revertWaitsForPublishedActionsVersion(t, autonomous)
		})
	}
}

func revertWaitsForPublishedActionsVersion(t *testing.T, autonomous bool) {
	t.Helper()
	root, _ := setup(t, rowInProg, rowCheck)
	bare := addRemote(t, root)
	deployedCheckTask(t, root, "XR-009", "")
	base := gitT(t, root, "rev-parse", "main")
	gitT(t, root, "tag", deployTag, base)
	gitT(t, root, "push", "-q", "origin", "main", deployTag)
	hook := filepath.Join(bare, "hooks", "post-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ncat >> accepted\n"), 0755); err != nil {
		t.Fatal(err)
	}
	const check = "deploy_check = test \"$(git rev-parse HEAD)\" = \"$DEVKIT_PUBLISHED_SHA\" && test \"$(cat \"$DEVKIT_PROJECT_ROOT/provider\")\" = \"$DEVKIT_PUBLISHED_SHA\"\n"
	writeDeployCfg(t, root, fmt.Sprintf("autonomous = %t\ndeploy_on_push = true\n", autonomous)+check)
	write(t, root, "provider", base+"\n")
	resume := RevertParams{ID: "XR-009", Resume: true}
	_, releaseErr := cmdRevert(root, RevertParams{ID: "XR-009", Test: "true", Push: true})
	if !autonomous {
		if releaseErr != nil {
			t.Fatal(releaseErr)
		}
		q, err := publication.CurrentRequest(root)
		if err != nil || q == nil {
			t.Fatalf("запрос компенсации: %+v %v", q, err)
		}
		if _, err := cmdPush(root, PushParams{AnswerID: q.ID, Answer: "yes"}); err != nil {
			t.Fatal(err)
		}
		_, releaseErr = cmdRevert(root, resume)
	}
	if releaseErr == nil || !strings.Contains(releaseErr.Error(), "сверка выпуска опубликованного отката") {
		t.Fatalf("откат принят до подтверждения на стенде: %v", releaseErr)
	}

	published := gitT(t, bare, "rev-parse", "main")
	if published == base || gitT(t, root, "rev-parse", deployTag) != base ||
		gitT(t, bare, "rev-parse", deployTag) != base {
		t.Fatal("теги изменились до подтверждения выпуска")
	}
	b, err := loadBoard(root)
	if err != nil || b.sectOf("XR-009") != "check" {
		t.Fatalf("задача вышла из Check до подтверждения отката: %v", err)
	}
	write(t, root, "provider", published+"\n")
	writeDeployCfg(t, root, "autonomous = false\ndeploy_on_push = false\n"+
		"deploy = touch \"$DEVKIT_PROJECT_ROOT/launched-twice\"\n"+check)
	if _, err := cmdRevert(root, resume); err != nil {
		t.Fatal(err)
	}
	if gitT(t, root, "rev-parse", deployTag) != published ||
		gitT(t, bare, "rev-parse", deployTag) != published {
		t.Fatal("тег не привязан к подтверждённому откату")
	}
	if _, err := os.Stat(filepath.Join(root, "launched-twice")); !os.IsNotExist(err) {
		t.Fatal("возобновление запустило отдельный выпуск")
	}
	updates, err := os.ReadFile(filepath.Join(bare, "accepted"))
	if err != nil || strings.Count(string(updates), " "+published+" refs/heads/main\n") != 1 {
		t.Fatalf("публикация отката повторилась: %q %v", updates, err)
	}
}
