package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/trace"
)

// gitT форсирует commit.gpgsign и tag.gpgsign в false флагом -c: подпись
// фикстур зависит от глобального конфига машины (DK-1060), а -c читается
// поверх него и не трогает то, что тест сам пишет в локальный .git/config
// (так регрессионный тест на DK-1060 включает tag.gpgsign себе явно).
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{"-C", dir, "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}
	out, err := exec.Command("git", append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

const boardTable = "| ID | Задача | Тип | P | R | Ссылка |\n|--------|--------|-----|---|---|--------|\n"

func section(rows string) string {
	if rows == "" {
		return "Нет.\n"
	}
	return boardTable + rows
}

const rowInProg = "| XR-001 | Починка бага | bug | P1 | 55 (50+0+0+5+0) | [tasks/XR-001.md](tasks/XR-001.md) |\n"

// setup собирает репозиторий с доской: XR-001 в заданных секциях, стаб
// taskctl в PATH пишет вызовы в лог и имитирует правку доски. Тесту,
// вставшему в t.Parallel, стенд ставится на общем этаже standFloor.
func setup(t *testing.T, inProg, check string) (root, callLog string) {
	t.Helper()
	// Параллельность узнаётся по запрету t.Setenv после t.Parallel: setup зовут
	// и помощники (queueSetup и соседи), и передавать режим через все цепочки
	// вызовов потребовало бы больше правок. Проба живёт в замыкании и на
	// параллельном тесте гасится recover, а последовательный тест просто
	// удаляет пробную переменную до того, как её увидит кто-то чужой.
	par := false
	func() {
		defer func() {
			if recover() != nil {
				par = true
			}
		}()
		t.Setenv("DEVKIT_STAND_PROBE", "1")
		os.Unsetenv("DEVKIT_STAND_PROBE")
	}()
	return setupAt(t, inProg, check, par)
}

// standFloor это общий этаж параллельной группы: один дом процесса, одно
// дерево devkit и один каталог стабов на все параллельные тесты пакета.
// Дом один на группу, а не на тест: записи этапов в ~/.devkit/runs
// расходятся по своим файлам сами, имя записи включает слаг корня
// (internal/stage), а корни у тестов разные. Отката этажу не нужно:
// параллельные тесты возобновляются после всех последовательных, и увидеть
// подмену вслед за ними в процессе некому.
type standFloor struct {
	bin string // общий каталог стабов PATH, taskctl пишет вызовы в корень вызова
}

var (
	floorOnce sync.Once
	floorEnv  *standFloor
	floorRoot string
)

func standFloorInit(t *testing.T) {
	t.Helper()
	floorOnce.Do(func() {
		floorEnv = buildStandFloor(t)
	})
	if floorEnv == nil {
		t.Fatal("общий этаж стенда не поднялся")
	}
}

func buildStandFloor(t *testing.T) *standFloor {
	dir, err := os.MkdirTemp("", "shipctl-floor")
	if err != nil {
		t.Fatal(err)
	}
	floorRoot = dir
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Ярус и лестница подписки приезжают фикстурой agentctl: живой отвечал бы
	// по машине разработчика, и модель проверяющего ездила бы от неё.
	writeAgentctlFake(t, bin, "base")
	// Дерево devkit стенда: оболочка конвейера, без которой голове негде жить,
	// и перечень прав, отвечающий «права на месте». Живой perms.py читал бы
	// настройки машины. Дерево пишется в каталог этажа, а не через t.TempDir:
	// время жизни t первого подошедшего теста короче всей группы.
	devkit := filepath.Join(dir, "devkit")
	if err := writeFakeDevkit(devkit, false); err != nil {
		t.Fatal(err)
	}
	os.Setenv("HOME", dir)
	os.Setenv("DEVKIT_HOME", devkit)
	os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeFloorStub(t, bin)
	return &standFloor{bin: bin}
}

// writeFloorStub кладёт стаб taskctl на общий этаж: каталог стабов один на
// параллельную группу, поэтому вызовы пишутся в .devkit/calls.log корня
// вызова, который стаб вычитывает из аргументов (`-C <root>`, у run корень
// идёт позже), а не в файл общего каталога.
func writeFloorStub(t *testing.T, bin string) {
	t.Helper()
	// Ветки те же, что у личного стаба последовательного теста: обход ждущих
	// (DK-932) тих, подъём проверяющего (DK-947) отвечает ступенью лестницы,
	// а код выхода берёт из TASKCTL_RUN_CODE, чтобы стенд сыграл занятый замок.
	stub := "#!/bin/sh\nroot=''; prev=''\n" +
		"for a in \"$@\"; do [ \"$prev\" = -C ] && root=\"$a\"; prev=\"$a\"; done\n" +
		"if [ -n \"$root\" ]; then mkdir -p \"$root/.devkit\"; echo \"$@\" >> \"$root/.devkit/calls.log\"; fi\n" +
		"if [ \"$1\" = run ]; then echo \"голова $2 поднята в новом окне tmux task-$2\"; " +
		"echo 'ступень: новое окно, код '\"${TASKCTL_RUN_CODE:-0}\"; exit \"${TASKCTL_RUN_CODE:-0}\"; fi\n" +
		"[ \"$3\" = wake ] && exit 0\n[ \"$6\" = --dry-run ] && exit 0\nprintf '<!-- move -->\\n' >> \"$root/docs/TASKS.md\"\n" + standCommitBoard
	write(t, bin, "taskctl", stub)
	if err := os.Chmod(filepath.Join(bin, "taskctl"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// writeStandStub кладёт стаб taskctl в личный bin последовательного теста:
// лог пишется в тот же bin, и тесты, играющие поведением стаба, подменяют
// его в этом же каталоге.
func writeStandStub(t *testing.T, bin, callLog string) {
	t.Helper()
	// Обход ждущих (DK-932) доску стенда не правит: будить на ней некого, а
	// лишняя строка после последнего коммита оставила бы дерево грязным.
	// Подъём проверяющего после выката (DK-947) зовёт `taskctl run`: стаб
	// отвечает ступенью лестницы, а код выхода берёт из TASKCTL_RUN_CODE, чтобы
	// стенд мог сыграть занятый замок и зов человеку.
	stub := "#!/bin/sh\necho \"$@\" >> \"" + callLog + "\"\n" +
		"if [ \"$1\" = run ]; then echo \"голова $2 поднята в новом окне tmux task-$2\"; " +
		"echo 'ступень: новое окно, код '\"${TASKCTL_RUN_CODE:-0}\"; exit \"${TASKCTL_RUN_CODE:-0}\"; fi\n" +
		"[ \"$3\" = wake ] && exit 0\n[ \"$6\" = --dry-run ] && exit 0\nprintf '<!-- move -->\\n' >> \"$2/docs/TASKS.md\"\n" + standCommitBoard
	write(t, bin, "taskctl", stub)
	if err := os.Chmod(filepath.Join(bin, "taskctl"), 0o755); err != nil {
		t.Fatal(err)
	}
}

const standCommitBoard = `if [ "$6" = -m ]; then
    git -C "$2" -c commit.gpgsign=false commit -qm "$7" -- docs/TASKS.md
fi
`

func setupAt(t *testing.T, inProg, check string, par bool) (root, callLog string) {
	t.Helper()
	var seqCallLog string
	if !par {
		// Записи этапов shipctl пишет в ~/.devkit/runs, и без подмены дома стенд
		// нёс бы их в боевой каталог машины (тот же случай, что DK-818 у taskctl).
		t.Setenv("HOME", t.TempDir())
		bin := t.TempDir()
		t.Setenv("DEVKIT_HOME", fakeDevkit(t, false))
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		seqCallLog = filepath.Join(bin, "calls.log")
		writeStandStub(t, bin, seqCallLog)
		writeAgentctlFake(t, bin, "base")
	} else {
		// Стабы и переменные уже стоят этажом: перезапись общего стаба из
		// каждого теста гонилась бы с исполнением соседей.
		standFloorInit(t)
	}
	root = t.TempDir()
	gitT(t, root, "init", "-q", "-b", "main")
	gitT(t, root, "config", "user.email", "test@test")
	gitT(t, root, "config", "user.name", "test")
	board := "# Тест: задачи (префикс XR)\n\n" +
		"## In progress\n\n" + section(inProg) + "\n" +
		"## Check\n\n" + section(check) + "\n" +
		"## Backlog\n\n" + section("| XR-002 | Задел | task | P3 | 10 (0+5+0+0+5) |  |\n") + "\n" +
		"## Blocked\n\nНет.\n"
	write(t, root, "docs/TASKS.md", board)
	write(t, root, "docs/tasks/XR-001.md",
		"# XR-001: починка бага\n\n## Сценарий проверки\n\nАгентский: `git log -1`, ждём коммит правки.\n"+
			fixtureRehearsal+fixtureReviewLevel+"\n- гонка в close: исправлено\n- нейминг: отклонено, стиль проекта\n")
	write(t, root, "code.txt", "old\n")
	// .devkit/cmdout это место, куда DK-266 складывает полные выводы провалившихся
	// команд из сводки frame.Summarize: в репозитории проекта каталог гитигнорнут
	// правилами devkit, а тестовый репозиторий заводится без gitignore, и без этой
	// записи untracked файлы вывода смазывали бы статусные проверки в worktree.
	// .devkit/test-runs.log это журнал итогов прогона test по компонентам
	// (DK-1125): в боевом проекте его прячет devkitctl тем же списком записей,
	// что cmdout, а фикстуры заводят .gitignore руками и без строки словили бы
	// его в "git add .", ломая последующий checkout внутри merge.
	// .devkit/calls.log пишет стаб taskctl: каталог стабов бывает общим на
	// параллельную группу, и файл обязан жить в корне вызова, а не в bin.
	write(t, root, ".gitignore", ".devkit/cmdout/\n.devkit/test-runs.log\n.devkit/ship.lock*\n.devkit/log\n.devkit/deploy.local\n.devkit/calls.log\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "seed")
	if !par {
		return root, seqCallLog
	}
	return root, filepath.Join(root, ".devkit", "calls.log")
}

// ladderFixture это ответ agentctl harness --json: одна подписка, три ступени.
const ladderFixture = `{"harnesses": [{"name": "стенд", "enabled": true, "default": true, "bin": "клиент",
 "models": [{"tier": "base", "model": "модель-base"}, {"tier": "pro", "model": "модель-pro"}, {"tier": "max", "model": "модель-max"}]}]}`

// writeAgentctlFake кладёт agentctl, отвечающий вердиктом с названным ярусом
// на pick и лестницей ladderFixture на harness --json.
func writeAgentctlFake(t *testing.T, bin, tier string) {
	t.Helper()
	body := "#!/bin/sh\ncase \"$1\" in\npick) printf 'model: модель-" + tier + "\\neffort: high\\ntier: " + tier + "\\n' ;;\n" +
		"harness) cat <<'JSON'\n" + ladderFixture + "\nJSON\n;;\n*) exit 1 ;;\nesac\n"
	write(t, bin, "agentctl", body)
	if err := os.Chmod(filepath.Join(bin, "agentctl"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// fakeDevkit собирает дерево devkit с оболочкой конвейера и перечнем прав;
// deny просит перечень ответить нехваткой прав. Отдельная запись без t живёт
// в writeFakeDevkit: общему этажу параллельной группы дерево нужно без
// привязки к времени жизни чьего-то t.TempDir.
func fakeDevkit(t *testing.T, deny bool) string {
	t.Helper()
	dir := t.TempDir()
	if err := writeFakeDevkit(dir, deny); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFakeDevkit(dir string, deny bool) error {
	if err := writeAt(dir, "RULES.architecture.md", "# Architecture\n\n- **ARCH-001.** Keep the data boundary explicit.\n"); err != nil {
		return err
	}
	if err := writeAt(dir, "RULES.style.md", "# Style\n\n- **STYLE-001.** Name values by purpose.\n"); err != nil {
		return err
	}
	if err := writeAt(dir, "RULES.md", "# Rules\n\n## Тесты обязательны\n\n- **TEST-001.** Exercise changed behavior.\n"); err != nil {
		return err
	}
	if err := writeAt(dir, "kit/skills/board-task/task-run.py", "import sys\n"); err != nil {
		return err
	}
	perms := "import sys\n"
	if deny {
		perms += "print('в ~/.claude/settings.json не хватает прав машинного контура, 2 из 37')\nsys.exit(1)\n"
	}
	return writeAt(dir, "tools/devkitctl/perms.py", perms)
}

// fixtureReviewLevel это раздел «Ревью» со строкой уровня: без неё ворот следа
// ревью отбивает merge, а предмет почти всех тестов тут не ревью. Замечания в
// фикстурах дописываются следом за строкой уровня, как их пишет taskctl.
const fixtureReviewLevel = "\n## Ревью\n\nУровень 1 до 1a2b3c4: рутина, тронут один файл.\n"

// fixtureRehearsal гасит ворот обкатки в стендовых файлах задач: сценарий
// стенда гонять нечем, а ворот спрашивает отметку у каждой агентской задачи
// перед слиянием (DK-685). Тесты про сам ворот кладут настоящую отметку или
// снимают эту пометку.
const fixtureRehearsal = "\n## Ход работы\n\n- Исключение: обкатка (стенд сценария не гоняет)\n"

func write(t *testing.T, root, name, content string) {
	t.Helper()
	if err := writeAt(root, name, content); err != nil {
		t.Fatal(err)
	}
}

func writeAt(root, name, content string) error {
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// addRemote заводит bare-репозиторий как origin с отслеживанием main, чтобы
// в тесте отработал `git push` без аргументов. Возвращает путь bare: по нему
// проверяется история origin и имитируется работа с другой машины.
func addRemote(t *testing.T, root string) string {
	t.Helper()
	bare := t.TempDir()
	gitT(t, bare, "init", "-q", "--bare", "-b", "main")
	gitT(t, root, "remote", "add", "origin", bare)
	gitT(t, root, "push", "-qu", "origin", "main")
	return bare
}

func branchWithFix(t *testing.T, root string) {
	t.Helper()
	gitT(t, root, "checkout", "-qb", "xr-001-fix")
	write(t, root, "code.txt", "new\n")
	write(t, root, "fix_test.go", "package main\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "fix: XR-001 правка")
	completeReviewAudit(t, root, "XR-001", true)
}

// completeReviewAudit явно готовит отчёт для сценария, который проверяет
// последующие этапы конвейера. Тесты отказов создают/портят отчёт сами;
// gitT не меняет состояние ревью за спиной теста.
func completeReviewAudit(t *testing.T, root, id string, board bool) string {
	t.Helper()
	return writeReviewAudit(t, root, id, board, board)
}

func writeReviewAudit(t *testing.T, root, id string, board, commit bool) string {
	t.Helper()
	path, err := reviewaudit.Path(root, id, board)
	if err != nil {
		t.Fatal(err)
	}
	_, exists := os.Stat(path)
	if _, err := reviewaudit.Create(root, path, id, "main", exists == nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var report reviewaudit.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	report.Architecture = reviewaudit.Architecture{
		Goal: "Verify the fixture change", Decision: "Change the fixture file",
		Boundaries: "Local fixture, no external data", Alternative: "Keep old fixture",
		Justification: "The test needs the changed behavior", Result: "checked",
		Evidence: []string{"Fixture content is local and has no runtime dependencies"},
	}
	for i := range report.Rules {
		report.Rules[i].Applicability = "applicable"
		report.Rules[i].Result = "checked"
		report.Rules[i].Reason = "Explicit synthetic review of the pipeline fixture"
		evidence := reviewaudit.Evidence{Object: "fixture change", Location: "code.txt", Observation: "Fixture behavior inspected for this gate test"}
		if report.Rules[i].ID == "common-style:STYLE-001" {
			report.Rules[i].Applicability = "not_applicable"
			report.Rules[i].Reason = "Pipeline fixture does not change symbol names or responsibilities"
			for j := range report.Rules[i].Files {
				report.Rules[i].Files[j].Reason = "Fixture file has no changed symbol responsibilities"
			}
			continue
		}
		report.Rules[i].Evidence = []reviewaudit.Evidence{evidence}
	}
	data, err = json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if commit {
		gitT(t, root, "add", path)
		backups, err := filepath.Glob(path + ".previous-*")
		if err != nil {
			t.Fatal(err)
		}
		for _, backup := range backups {
			gitT(t, root, "add", backup)
		}
		gitT(t, root, "commit", "--amend", "--no-edit", "-q")
	}
	return path
}

func TestMergeHappyPath(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	base := gitT(t, bare, "rev-parse", "main")
	branchWithFix(t, root)
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Push: true, Deploy: "touch unexpected.marker"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "shipctl push") || gitT(t, root, "rev-parse", "--abbrev-ref", "HEAD") != "main" {
		t.Fatalf("локальное слияние не завершилось на main: %q", msg)
	}
	if gitT(t, bare, "rev-parse", "main") != base {
		t.Fatal("merge отправил код в origin")
	}
	if _, err := os.Stat(filepath.Join(root, "unexpected.marker")); !os.IsNotExist(err) {
		t.Fatal("merge запустил выкат")
	}
	if !strings.Contains(gitT(t, root, "log", "--format=%s"), "fix: XR-001 правка") {
		t.Fatal("нет коммита задачи в локальной main")
	}
	if gitT(t, root, "branch", "--list", "xr-001-fix") != "" {
		t.Error("фичеветка не удалена")
	}
	calls, _ := os.ReadFile(callLog)
	if strings.Contains(string(calls), "move XR-001 check") {
		t.Fatalf("Check записан до публикации и выката: %q", calls)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "code.txt")); string(got) != "new\n" {
		t.Fatalf("правка не доехала до main: %q", got)
	}
}

func TestShipDeployFromConfigAfterPublication(t *testing.T) {
	t.Parallel()
	deployed := func(root string) bool {
		_, err := os.Stat(filepath.Join(root, "deployed.marker"))
		return err == nil
	}
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	branchWithFix(t, root)
	write(t, root, ".devkit/deploy.local",
		"deploy = test \"$(git rev-parse HEAD)\" = \"$(printf %s \"$DEVKIT_PUBLISHED_SHA\")\" && touch \"$DEVKIT_PROJECT_ROOT/deployed.marker\"\nautonomous = true\n")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil || deployed(root) {
		t.Fatalf("локальное слияние запустило выкат: %v", err)
	}
	msg, err := cmdShip(root, ShipParams{})
	if err != nil || !deployed(root) || !strings.Contains(msg, "выкачен") {
		t.Fatalf("выкат не увидел опубликованный код: %q, %v", msg, err)
	}
	if rl := gitT(t, bare, "log", "main", "--format=%s"); !strings.Contains(rl, "fix: XR-001 правка") || !strings.Contains(rl, "XR-001 в Check") {
		t.Fatalf("код и отметка после выката не попали в origin:\n%s", rl)
	}

	root, _ = setup(t, rowInProg, "")
	bare = addRemote(t, root)
	base := gitT(t, bare, "rev-parse", "main")
	branchWithFix(t, root)
	write(t, root, ".devkit/deploy.local", "deploy = touch config.marker\nautonomous = false\n")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatal(err)
	}
	msg, err = cmdShip(root, ShipParams{Deploy: "touch \"$DEVKIT_PROJECT_ROOT/deployed.marker\""})
	if err != nil || deployed(root) || gitT(t, bare, "rev-parse", "main") != base || !strings.Contains(msg, "Опубликовать") {
		t.Fatalf("явный --deploy обошёл согласие: %q, %v", msg, err)
	}
	request, err := publication.CurrentRequest(root)
	if err != nil || request == nil {
		t.Fatalf("нет вопроса публикации: %+v, %v", request, err)
	}
	if err := publication.Reply(root, request.ID, "fixture", "да"); err != nil {
		t.Fatal(err)
	}
	if msg, err := cmdShip(root, ShipParams{Deploy: "touch \"$DEVKIT_PROJECT_ROOT/deployed.marker\""}); err != nil || !deployed(root) {
		t.Fatalf("явная команда не выполнилась после согласия: %q, %v", msg, err)
	}
	if _, err := os.Stat(filepath.Join(root, "config.marker")); !os.IsNotExist(err) {
		t.Fatal("при явном --deploy команда из конфига не должна запускаться")
	}
}

// TestMergeStaleMain: отставший от origin клон отсекается до слияния. Доска
// на origin уехала вперёд (другая машина поставила задачу в Check), и merge
// на такой копии обязан упасть, не тронув ни main, ни фичеветку.
func TestMergeStaleMain(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	branchWithFix(t, root)
	tmp := t.TempDir()
	gitT(t, tmp, "clone", "-q", bare, "other")
	other := filepath.Join(tmp, "other")
	gitT(t, other, "config", "user.email", "test@test")
	gitT(t, other, "config", "user.name", "test")
	write(t, other, "docs/TASKS.md", "<!-- другая машина двинула доску -->\n")
	gitT(t, other, "add", ".")
	gitT(t, other, "commit", "-qm", "docs(tasks): XR-009 в Check")
	gitT(t, other, "push", "-q")

	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err == nil || !strings.Contains(err.Error(), "отстал") {
		t.Fatalf("ждал отказ на отставшем main: %v", err)
	}
	if gitT(t, root, "branch", "--list", "xr-001-fix") == "" {
		t.Fatal("фичеветка тронута, отказ должен идти до слияния")
	}
	if br := gitT(t, root, "rev-parse", "--abbrev-ref", "HEAD"); br != "xr-001-fix" {
		t.Fatalf("после отказа стоим на %q", br)
	}
}

// codeCommit кладёт на текущую ветку коммит кода с ID задачи в subject:
// такая задача в Check считается выкаченной и держит очередь.
func codeCommit(t *testing.T, root, id, file string) {
	t.Helper()
	write(t, root, file, id+"\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "feat: "+id+" фича")
}

// TestMergeQueueBusy проверяет локальное слияние и запрет выката при
// занятой очереди.
func TestMergeQueueBusy(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg, rowCheck)
	codeCommit(t, root, "XR-009", "nine.txt")
	branchWithFix(t, root)
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatalf("занятая очередь держит выкат, а не слияние: %v", err)
	}
	if !strings.Contains(msg, "очередь занята: XR-009") ||
		!strings.Contains(msg, "удерживает публикацию и выкат") {
		t.Fatalf("отчёт обязан объяснить отказ от выката: %q", msg)
	}
	if !strings.Contains(msg, "в поезде: XR-001") {
		t.Fatalf("задача должна попасть в поезд: %q", msg)
	}
	if calls, _ := os.ReadFile(callLog); strings.Contains(string(calls), "move") {
		t.Fatalf("занятая очередь не двигает доску: %q", calls)
	}
	// Выкат остаётся запертым, пока XR-009 не прошла Check.
	if _, err := cmdShip(root, ShipParams{Deploy: "true"}); err == nil ||
		!strings.Contains(err.Error(), "очередь занята: XR-009") {
		t.Fatalf("ship при занятой очереди должен отбиваться: %v", err)
	}

	// Боевой путь с поездами: код задачи под тегом deployed (уехал через
	// ship), очередь ищет по всему логу тега, а не по окну поезда.
	root, _ = setup(t, rowInProg, rowCheck)
	codeCommit(t, root, "XR-009", "nine.txt")
	gitT(t, root, "tag", "deployed")
	branchWithFix(t, root)
	msg, err = cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatalf("с тегом очередь тоже держит выкат, а не слияние: %v", err)
	}
	if !strings.Contains(msg, "очередь занята: XR-009") ||
		!strings.Contains(msg, "удерживает публикацию и выкат") {
		t.Fatalf("с тегом отчёт тоже обязан объяснить отказ от выката: %q", msg)
	}
	if !strings.Contains(msg, "в поезде: XR-001") {
		t.Fatalf("с тегом задача должна попасть в поезд: %q", msg)
	}
}

func TestMergeQueueBusyFailed(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowSelfFailed, rowCheck)
	codeCommit(t, root, "XR-009", "nine.txt")
	gitT(t, root, "tag", "deployed")
	branchWithFix(t, root)
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil || !strings.Contains(msg, "очередь занята: XR-009") || !strings.Contains(msg, "в поезде: XR-001") {
		t.Fatalf("починка ждёт предыдущего выката в поезде: %q, %v", msg, err)
	}
	b, err := loadBoard(root)
	if err != nil || failedOf(b, "XR-001") == "" {
		t.Fatalf("слияние в поезд не снимает пометку провала: %v", err)
	}
}

const rowCheck = "| XR-009 | Ждёт проверки | task | P2 | 30 (25+5+0+0+0) |  |\n"
const rowLLD = "| XR-005 | LLD поезда | LLD | P2 | 30 (25+5+0+0+0) | [lld/train.md](lld/train.md) |\n"

// lldCommit имитирует сделанную LLD-задачу: правка только под docs/, на прод
// не едет.
func lldCommit(t *testing.T, root, id string) {
	t.Helper()
	write(t, root, "docs/lld/train.md", "# LLD\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs: "+id+" LLD поезда")
}

// TestQueueDocsOnly: задача в Check без выкаченного кода (LLD, дока ждут
// подтверждения пользователя) очередь выката не держит: merge и ship
// проходят, инвариант про непроверенный выкат, а не про секцию доски.
func TestQueueDocsOnly(t *testing.T) {
	t.Parallel()
	// Одиночный merge при LLD в Check.
	root, _ := setup(t, rowInProg, rowLLD)
	lldCommit(t, root, "XR-005")
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatalf("LLD в Check не должна держать merge: %v", err)
	}

	// Ship поезда при LLD в Check.
	root, callLog := setup(t, rowInProg, rowLLD)
	lldCommit(t, root, "XR-005")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	msg, err := cmdShip(root, ShipParams{Deploy: "true"})
	if err != nil {
		t.Fatalf("LLD в Check не должна держать ship: %v", err)
	}
	if !strings.Contains(msg, "поезд выкачен (XR-001)") {
		t.Fatalf("состав поезда: %q", msg)
	}
	// Ship переводит в Check только поезд, LLD остаётся ждать как ждала.
	if calls, _ := os.ReadFile(callLog); strings.Contains(string(calls), "XR-005") {
		t.Fatalf("ship не должен трогать LLD-задачу: %q", calls)
	}
}

func TestMergeOpenReview(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	f := filepath.Join(root, "docs", "tasks", "XR-001.md")
	data, _ := os.ReadFile(f)
	write(t, root, "docs/tasks/XR-001.md", string(data)+"- хвост без исхода, думаем\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs: замечание")
	branchWithFix(t, root)
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err == nil || !strings.Contains(err.Error(), "без исхода") {
		t.Fatalf("ожидал отказ по ревью, получил: %v", err)
	}
}

// Чистый вердикт с маркером списка замечанием не считается, а замечание,
// перенесённое на несколько строк с исходом на переносе, судится целиком:
// открытым остаётся только то, у чего правда нет исхода. Пустая строка между
// маркером и абзацем со словом исхода закрывает элемент, поэтому абзац чужого
// исхода замечание не закрывает. Иначе merge отбивался бы на разметке, а не на
// содержании, и расходился бы с taskctl review show (DK-277).
func TestReviewNotesMarkup(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	write(t, root, "docs/tasks/XR-001.md",
		"# XR-001: починка бага\n\n"+
			"## Ревью\n\n"+
			"- Вердикт: без замечаний. Путь от симптома пройден по ops.go.\n"+
			"- длинное замечание,\n  перенесённое на две строки: исправлено\n"+
			"- гибрид: исправлено, теперь без замечаний\n"+
			"- ещё одно, без исхода\n"+
			"- открытое с пояснением\n\n"+
			"исправлено в коммите abc\n")
	open, err := trace.OpenReviewNotes(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 {
		t.Fatalf("открытыми должны быть два замечания без исхода, получили: %v", open)
	}
	for _, want := range []string{"ещё одно", "открытое с пояснением"} {
		found := false
		for _, o := range open {
			if strings.Contains(o, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("среди открытых нет %q: %v", want, open)
		}
	}
}

// Замечание, цитирующее слово исхода не в хвосте resolve-формата, остаётся
// открытым для ворот слияния (DK-503, DK-514): reviewOutcome ищет исход по
// позиции, где его пишет taskctl review resolve, а не по факту появления
// слова где-то в тексте.
func TestReviewNotesQuotedWord(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	write(t, root, "docs/tasks/XR-001.md",
		"# XR-001: починка бага\n\n"+
			"## Ревью\n\n"+
			"- замечание 18 цитировало текст сценария со словами «остаются закрытыми исходом «исправлено»»\n")
	open, err := trace.OpenReviewNotes(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 {
		t.Fatalf("замечание с цитатой должно остаться открытым, получили: %v", open)
	}
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err == nil ||
		!strings.Contains(err.Error(), "без исхода") {
		t.Fatalf("merge должен отбиваться замечанием с цитатой, получили: %v", err)
	}
}

// Оборот «без замечаний» внутри сути замечания открытым его оставляет, и
// ворота слияния его видят (DK-469): reviewOutcome ищет чистый вердикт в
// голове элемента, куда его пишет ревьювер, а суть живого замечания 11 из
// DK-460 кончается словами «про вердикт без замечаний нет ничего» и раньше
// слияние пропускала. Вердикт, записанный рукой по той же форме, замечанием
// не считается и merge не держит.
func TestReviewNotesVerdictPhrase(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	write(t, root, "docs/tasks/XR-001.md",
		"# XR-001: починка бага\n\n"+
			"## Ревью\n\n"+
			"- Строка 1 плана меняет поведение merge раньше, чем процедура учится писать запись, а порядок относительно строки 5 объявлен свободным («5 в любой момент», при том что сама строка 5 обещает увести третий разряд в редкий случай). В составе строки 1 названы RULES.board.md п. 2 и tools/shipctl/README.md, но не скилл board-ship, а именно его читает диспетчер в момент ревью: в разделе «Ревью» пп. 5-6 (SKILL.md:91-95) сказано только «строка на замечание, суть и исход», про вердикт без замечаний нет ничего. В промежутке между строками 1 и 5 отказ merge будет приходить на честной работе, а где брать запись, не написано нигде.\n"+
			"- Вердикт: без замечаний. Путь от симптома пройден по ops.go.\n")
	open, err := trace.OpenReviewNotes(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 {
		t.Fatalf("открытым должно быть только замечание с оборотом в сути, получили: %v", open)
	}
	if !strings.Contains(open[0], "Строка 1 плана") {
		t.Errorf("среди открытых нет замечания с оборотом в сути: %v", open)
	}
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err == nil ||
		!strings.Contains(err.Error(), "без исхода") {
		t.Fatalf("merge должен отбиваться замечанием с оборотом в сути, получили: %v", err)
	}
}

// TestReviewNotesSecondRoundVerdict: второй круг ревью пишет новую строку
// вердикта своим sha (taskctl cmdReviewClean, DK-812), и раздел с двумя
// такими строками ворота слияния читают закрытым ревью наравне с одной.
func TestReviewNotesSecondRoundVerdict(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	write(t, root, "docs/tasks/XR-001.md",
		"# XR-001: починка бага\n\n## Сценарий проверки\n\nАгентский: `git log -1`, ждём коммит правки.\n"+
			fixtureRehearsal+fixtureReviewLevel+"\n- гонка в close: исправлено\n- нейминг: отклонено, стиль проекта\n"+
			"- Вердикт: без замечаний. Путь от симптома пройден по ops.go.\n"+
			"- Вердикт: без замечаний до a1b2c3d. Второй круг после красного слияния.\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 второй круг ревью")
	open, err := trace.OpenReviewNotes(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 0 {
		t.Fatalf("открытых замечаний быть не должно, получили: %v", open)
	}
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatalf("merge с двумя чистыми вердиктами должен пройти: %v", err)
	}
}

func TestMergeRedTests(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "false"})
	if err == nil || !strings.Contains(err.Error(), "красные") {
		t.Fatalf("ожидал отказ по тестам, получил: %v", err)
	}
	if br := gitT(t, root, "rev-parse", "--abbrev-ref", "HEAD"); br != "xr-001-fix" {
		t.Fatalf("после красных тестов стоим на %q", br)
	}
	if log := gitT(t, root, "log", "--format=%s", "main"); log != "seed" {
		t.Fatalf("main изменился: %s", log)
	}
}

func TestMergePreconditions(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err == nil ||
		!strings.Contains(err.Error(), "сливать нечего") {
		t.Fatalf("merge с main без worktree задачи должен отбиваться: %v", err)
	}
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001"}); err == nil ||
		!strings.Contains(err.Error(), "--test") {
		t.Fatalf("merge без --test должен отбиваться: %v", err)
	}
	if _, err := cmdMerge(root, MergeParams{ID: "XR-404", Test: "true"}); err == nil ||
		!strings.Contains(err.Error(), "нет на доске") {
		t.Fatalf("merge неизвестной задачи должен отбиваться: %v", err)
	}
	write(t, root, "code.txt", "dirty\n")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err == nil ||
		!strings.Contains(err.Error(), "незакоммиченное") {
		t.Fatalf("merge с грязным деревом должен отбиваться: %v", err)
	}
}

// foreignTaskFile заводит трекнутый файл соседней задачи и коммитит его:
// нужен для чужой правки, не пересекающейся с файлами текущего слияния.
// Untracked git status с --untracked-files=no не видит, поэтому файл должен
// быть закоммичен до того, как его правят мимо коммита.
func foreignTaskFile(t *testing.T, root string) {
	t.Helper()
	write(t, root, "docs/tasks/XR-777.md", "# XR-777: чужая задача\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-777 заведена")
}

// TestMergeIgnoresForeignDirty: несколько сессий по одной доске держат в
// общем чекауте чужое незакоммиченное, и оно не должно отбивать merge, если
// не пересекается с диапазоном слияния (DK-720).
func TestMergeIgnoresForeignDirty(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	foreignTaskFile(t, root)
	branchWithFix(t, root)
	write(t, root, "docs/tasks/XR-777.md", "# XR-777: чужая задача\n\nправка соседней сессии\n")
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatalf("чужая правка мимо файлов слияния не должна отбивать merge: %v", err)
	}
	if !strings.Contains(msg, "слита в main fast-forward") {
		t.Fatalf("слияние не прошло: %q", msg)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "docs", "tasks", "XR-777.md")); !strings.Contains(string(got), "правка соседней сессии") {
		t.Fatalf("чужая незакоммиченная правка потерялась: %q", got)
	}
}

// TestMergeRefusedOnOwnFileDirty: незакоммиченное по файлу самой задачи
// по-прежнему отбивает merge, и отказ называет именно этот путь, а не весь
// git status (в дереве рядом лежит чужая правка мимо задачи).
func TestMergeRefusedOnOwnFileDirty(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	foreignTaskFile(t, root)
	branchWithFix(t, root)
	write(t, root, "code.txt", "недокоммиченное\n")
	write(t, root, "docs/tasks/XR-777.md", "# XR-777: чужая задача\n\nправка соседней сессии\n")
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err == nil || !strings.Contains(err.Error(), "code.txt") {
		t.Fatalf("merge должен отбиться по своему файлу и назвать его: %v", err)
	}
	if strings.Contains(err.Error(), "XR-777") {
		t.Fatalf("отказ не должен упоминать чужую правку мимо задачи: %v", err)
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	msg, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "XR-001 Починка бага") || !strings.Contains(msg, "очередь свободна") {
		t.Fatalf("status:\n%s", msg)
	}
	root2, _ := setup(t, "", rowInProg)
	codeCommit(t, root2, "XR-001", "one.txt")
	msg, err = cmdStatus(root2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "очередь занята: XR-001") {
		t.Fatalf("status с занятой очередью:\n%s", msg)
	}
	// LLD в Check ждёт пользователя, но очередь не держит, и status говорит
	// об этом явно, а не просто «свободна».
	root3, _ := setup(t, rowInProg, rowLLD)
	lldCommit(t, root3, "XR-005")
	msg, err = cmdStatus(root3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "очередь свободна") || !strings.Contains(msg, "без выкаченного кода") {
		t.Fatalf("status с LLD в Check:\n%s", msg)
	}
	// Status отличает автоматическую публикацию от настройки установки.
	write(t, root, ".devkit/deploy.local", "autonomous = true\n")
	msg, err = cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "по плейбуку проекта") || strings.Contains(msg, "Выпуск кода ждёт настройки") {
		t.Fatalf("status проекта без origin не отражает ручной выкат:\n%s", msg)
	}
	addRemote(t, root)
	msg, err = cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "публикация автономная") || !strings.Contains(msg, "Выпуск кода ждёт настройки") {
		t.Fatalf("status не разделяет автономную публикацию и отсутствие команды выпуска:\n%s", msg)
	}
}

func TestRevert(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, "", rowInProg) // задача уже в Check
	write(t, root, "code.txt", "broken\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "feat: XR-001 фича")
	// Коммит только по доске откатываться не должен.
	f, _ := os.ReadFile(filepath.Join(root, "docs", "TASKS.md"))
	write(t, root, "docs/TASKS.md", string(f)+"<!-- маркер -->\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 в Check")

	msg, err := cmdRevert(root, RevertParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "code.txt")); string(got) != "old\n" {
		t.Fatalf("код не откатился: %q", got)
	}
	board, _ := os.ReadFile(filepath.Join(root, "docs", "TASKS.md"))
	if !strings.Contains(string(board), "<!-- маркер -->") {
		t.Fatal("откатился коммит доски")
	}
	log := gitT(t, root, "log", "--format=%s")
	if !strings.HasPrefix(log, "docs(tasks): XR-001 обратно в In progress") ||
		!strings.Contains(log, "revert: XR-001 откат") {
		t.Fatalf("история после revert:\n%s", log)
	}
	calls, _ := os.ReadFile(callLog)
	if !strings.Contains(string(calls), "move XR-001 in-progress") {
		t.Errorf("taskctl move не вызван: %q", calls)
	}
	if !strings.Contains(msg, "откачено коммитов: 1") {
		t.Fatalf("сообщение: %q", msg)
	}
	// Повторный запуск не находит что откатывать: свой revert не трогается.
	if _, err := cmdRevert(root, RevertParams{ID: "XR-001"}); err == nil ||
		!strings.Contains(err.Error(), "откатывать нечего") {
		t.Fatalf("повторный revert должен отбиваться: %v", err)
	}
}

// Автономный откат публикуется перед повторным выкатом.
// Revert пушит откат до повторного выката (команда выката сверяет origin/main
// с main, маркер появится только на свежем origin) и пушит доску следом.
func TestRevertAutonomous(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, "", rowInProg) // задача в Check
	bare := addRemote(t, root)
	write(t, root, "code.txt", "broken\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "feat: XR-001 фича")
	gitT(t, root, "push", "-q")
	write(t, root, ".devkit/deploy.local",
		"deploy = test \"$(git rev-parse origin/main)\" = \"$(git rev-parse main)\" && touch redeployed.marker\nautonomous = true\n")

	msg, err := cmdRevert(root, RevertParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "redeployed.marker")); err != nil {
		t.Fatalf("повторный выкат до пуша отката или не отработал: %q", msg)
	}
	if !strings.Contains(msg, "origin/main принял") || !strings.Contains(msg, "повторный выкат прошёл") {
		t.Fatalf("автономный revert должен публиковать и выкатывать: %q", msg)
	}
	if remote, local := gitT(t, bare, "rev-parse", "main"), gitT(t, root, "rev-parse", "main"); remote != local {
		t.Fatalf("правки доски после отката не синхронизированы: %s != %s", remote, local)
	}
	rl := gitT(t, bare, "log", "main", "--format=%s")
	if !strings.Contains(rl, "revert: XR-001 откат") || !strings.Contains(rl, "обратно в In progress") {
		t.Fatalf("откат и доска не уехали в origin:\n%s", rl)
	}
}

const rowInProg3 = "| XR-003 | Вторая мелочь | task | P3 | 8 (0+3+0+5+0) |  |\n"

// branchFor заводит фичеветку задачи с одним коммитом кода и остаётся на ней:
// merge запускается с фичеветки. Тестовый файл зовётся по ID задачи, чтобы у
// веток разных задач не было ложного пересечения по одному и тому же файлу.
func branchFor(t *testing.T, root, id, branch, file string) {
	t.Helper()
	gitT(t, root, "checkout", "-qb", branch, "main")
	write(t, root, file, id+"\n")
	write(t, root, strings.ToLower(id)+"_test.go", "package main\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "fix: "+id+" правка")
	if _, err := os.Stat(filepath.Join(root, "docs/tasks/"+id+".md")); err == nil {
		completeReviewAudit(t, root, id, true)
	}
}

// taskWithScenario пишет минимальный файл задачи со сценарием проверки и
// коммитит его на текущую ветку: ворот сценария проверяет наличие раздела, а не
// его содержание. Звать до branchFor, чтобы файл ушёл на main и поднялся веткой.
func taskWithScenario(t *testing.T, root, id string) {
	t.Helper()
	write(t, root, "docs/tasks/"+id+".md", "# "+id+": заголовок\n\n## Сценарий проверки\n\nАгентский: `shipctl status`.\n"+fixtureRehearsal+fixtureReviewLevel)
	gitT(t, root, "add", "docs/tasks/"+id+".md")
	gitT(t, root, "commit", "-qm", "docs(tasks): "+id+" файл задачи")
}

// Два независимых локальных слияния ждут общего выката. Ship двигает
// тег и переводит обе задачи в Check за один выпуск.
func TestTrainMergeAndShip(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg+rowInProg3, "")

	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "в поезде: XR-001") || strings.Contains(msg, "Check") {
		t.Fatalf("поездное слияние: %q", msg)
	}
	if calls, _ := os.ReadFile(callLog); strings.Contains(string(calls), "move") {
		t.Fatalf("поездное слияние не должно двигать доску: %q", calls)
	}
	gitT(t, root, "rev-parse", "--verify", "deployed") // первый merge --train заводит тег

	// Коммит только по файлам задач попадает в окно тега, но членства в
	// поезде не даёт: запись «в работу» это не код. Сценарий в файле нужен,
	// чтобы дальше XR-003 прошла ворот сценария при своём слиянии.
	write(t, root, "docs/tasks/XR-003.md", "# XR-003\n\n## Сценарий проверки\n\nАгентский: `shipctl status`.\n"+fixtureRehearsal+fixtureReviewLevel)
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-003 файл")
	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "поезд: XR-001 слиты") {
		t.Fatalf("в поезде должна быть одна XR-001, без XR-003:\n%s", st)
	}

	// Следующее независимое слияние не ждёт публикации первой задачи.
	branchFor(t, root, "XR-003", "xr-003-fix", "b.txt")
	msg, err = cmdMerge(root, MergeParams{ID: "XR-003", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "в поезде: XR-001, XR-003") {
		t.Fatalf("состав поезда после второго слияния: %q", msg)
	}

	write(t, root, ".devkit/deploy.local", "deploy = touch deployed.marker\nautonomous = false\n")
	msg, err = cmdShip(root, ShipParams{Deploy: "touch shipped.marker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "shipped.marker")); err != nil {
		t.Fatalf("выкат поезда не отработал: %q", msg)
	}
	calls, _ := os.ReadFile(callLog)
	if !strings.Contains(string(calls), "move XR-001 check") || !strings.Contains(string(calls), "move XR-003 check") {
		t.Fatalf("ship должен перевести обе задачи в Check: %q", calls)
	}
	log := gitT(t, root, "log", "--format=%s", "-1")
	if !strings.Contains(log, "XR-001, XR-003 в Check поездом") {
		t.Fatalf("коммит доски после ship: %s", log)
	}
	if gitT(t, root, "rev-parse", "deployed") != gitT(t, root, "rev-parse", "main^") {
		// main^ это состояние до коммита доски: тег двигается на выкаченный код.
		t.Fatal("тег deployed не сдвинут на выкаченный main")
	}
	// Поезд после выката пуст.
	if _, err := cmdShip(root, ShipParams{Deploy: "true"}); err == nil ||
		!strings.Contains(err.Error(), "поезд пуст") {
		t.Fatalf("повторный ship должен отбиваться: %v", err)
	}
}

// TestMergeTrainQueueBusy: занятая очередь запирает прод, а не main. Поездное
// слияние на прод ничего не везёт и проходит; выкат и одиночный merge на той
// же доске отбиваются как раньше.
func TestMergeTrainQueueBusy(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg+rowInProg3, rowCheck)
	codeCommit(t, root, "XR-009", "nine.txt")
	gitT(t, root, "tag", "deployed") // XR-009 уехала на прод и ждёт проверки

	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true})
	if err != nil {
		t.Fatalf("поездное слияние при занятой очереди должно проходить: %v", err)
	}
	if !strings.Contains(msg, "в поезде: XR-001") {
		t.Fatalf("поездное слияние: %q", msg)
	}
	if calls, _ := os.ReadFile(callLog); strings.Contains(string(calls), "move") {
		t.Fatalf("поездное слияние не должно двигать доску: %q", calls)
	}

	// Выкат остаётся запертым: непроверенный выкат один.
	if _, err := cmdShip(root, ShipParams{Deploy: "true"}); err == nil ||
		!strings.Contains(err.Error(), "очередь занята: XR-009") {
		t.Fatalf("ship при занятой очереди должен отбиваться: %v", err)
	}

	// Одиночный merge при занятой очереди переводит себя в поезд: событие
	// освобождения очереди может застать уже без сессии, ветке нечего ждать
	// в своём дереве. Ворота сценария действуют и тут: ship повезёт задачу
	// в Check, проверять выкат будет нечем.
	taskWithScenario(t, root, "XR-003")
	branchFor(t, root, "XR-003", "xr-003-fix", "b.txt")
	msg, err = cmdMerge(root, MergeParams{ID: "XR-003", Test: "true"})
	if err != nil {
		t.Fatalf("одиночный merge при занятой очереди должен литься в поезд: %v", err)
	}
	if !strings.Contains(msg, "очередь занята: XR-009") ||
		!strings.Contains(msg, "в поезде: XR-001, XR-003") {
		t.Fatalf("состав поезда после второго слияния: %q", msg)
	}
}

// TestShipPreconditions: пустой поезд и занятая очередь это чистые ошибки.
func TestShipPreconditions(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	if _, err := cmdShip(root, ShipParams{}); err == nil ||
		!strings.Contains(err.Error(), "поезд пуст") {
		t.Fatalf("ship без поезда должен отбиваться: %v", err)
	}
	root, _ = setup(t, rowInProg, rowCheck)
	codeCommit(t, root, "XR-009", "nine.txt")
	if _, err := cmdShip(root, ShipParams{}); err == nil ||
		!strings.Contains(err.Error(), "очередь занята") {
		t.Fatalf("ship при занятой очереди должен отбиваться: %v", err)
	}
}

// TestRevertFromTrain: откат задачи из невыкаченного поезда не катит деплой
// (он увёз бы на прод остальной поезд) и выводит задачу из состава.
func TestRevertFromTrain(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	addRemote(t, root)
	taskWithScenario(t, root, "XR-003")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	branchFor(t, root, "XR-003", "xr-003-fix", "b.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-003", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	// autonomous=true: без защиты revert покатил бы повторный выкат сам и увёз
	// на прод невыкаченную XR-001 вместе с откатом.
	write(t, root, ".devkit/deploy.local", "deploy = touch redeployed.marker\nautonomous = true\n")
	msg, err := cmdRevert(root, RevertParams{ID: "XR-003", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "redeployed.marker")); err == nil {
		t.Fatalf("откат из поезда не должен катить выкат: %q", msg)
	}
	if !strings.Contains(msg, "повторный выкат не нужен") {
		t.Fatalf("сообщение отката из поезда: %q", msg)
	}
	b, err := loadBoard(root)
	if err != nil {
		t.Fatal(err)
	}
	train, _, err := trainTasks(root, "main", b)
	if err != nil {
		t.Fatal(err)
	}
	if len(train) != 1 || train[0] != "XR-001" {
		t.Fatalf("после отката в поезде должна остаться одна XR-001: %v", train)
	}
}

// Тег после локального слияния остаётся локальным. Ship публикует
// подтверждённую точку выката и доску.
func TestTrainTagPushed(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	bare := addRemote(t, root)
	write(t, root, ".devkit/deploy.local", "deploy = printf \"%s\\n\" \"$DEVKIT_PUBLISHED_SHA\" >> \"$DEVKIT_PROJECT_ROOT/shipped.marker\"\nautonomous = true\n")

	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "shipped.marker")); err == nil {
		t.Fatal("merge --train не должен катить выкат даже при autonomous=true")
	}
	if tags := gitT(t, bare, "tag", "--list", "deployed"); tags != "" {
		t.Fatal("локальное слияние отправило тег")
	}

	published := gitT(t, root, "rev-parse", "main")
	msg, err := cmdShip(root, ShipParams{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "shipped.marker")); err != nil || strings.TrimSpace(string(got)) != published {
		t.Fatalf("автономный ship не выкатил опубликованную версию %s: %q, %v, %s", published, got, err, msg)
	}
	if gitT(t, bare, "rev-parse", "deployed") != published || gitT(t, root, "rev-parse", "deployed") != published {
		t.Fatal("deployed после ship не указывает на опубликованную версию")
	}
	if remote, local := gitT(t, bare, "rev-parse", "main"), gitT(t, root, "rev-parse", "main"); remote != local {
		t.Fatalf("после автономного ship не синхронизирована доска: %q", msg)
	}
}

// Задача с кодом, выведенная из In progress, удерживает выкат поезда
// до отката или возвращения в работу.
func TestTrainStray(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg+rowInProg3, "")
	bare := addRemote(t, root)
	before := gitT(t, bare, "rev-parse", "main")
	taskWithScenario(t, root, "XR-003")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	branchFor(t, root, "XR-003", "xr-003-fix", "b.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-003", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	// Задачу увели в Blocked мимо shipctl.
	data, _ := os.ReadFile(filepath.Join(root, "docs", "TASKS.md"))
	moved := strings.Replace(string(data),
		"## Blocked\n\nНет.\n", "## Blocked\n\n"+section(rowInProg), 1)
	moved = strings.Replace(moved, boardTable+rowInProg, boardTable, 1)
	write(t, root, "docs/TASKS.md", moved)
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): руками в Blocked")

	if _, err := cmdShip(root, ShipParams{Deploy: "true"}); err == nil ||
		!strings.Contains(err.Error(), "не в In progress") {
		t.Fatalf("ship с осиротевшей задачей должен отбиваться: %v", err)
	}
	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "аномалия") {
		t.Fatalf("status молчит про осиротевшую задачу:\n%s", st)
	}
	if strings.Contains(st, "очередь свободна") {
		t.Fatalf("вердикт про свободную очередь противоречит аномалии:\n%s", st)
	}

	// Откат осиротевшей не должен катить повторный выкат: он увёз бы на прод
	// невыкаченную XR-003. После отката аномалия снята и поезд едет.
	write(t, root, ".devkit/deploy.local", "deploy = printf \"%s\\n\" \"$DEVKIT_PUBLISHED_SHA\" >> \"$DEVKIT_PROJECT_ROOT/shipped.marker\"\nautonomous = true\n")
	msg, err := cmdRevert(root, RevertParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "shipped.marker")); err == nil {
		t.Fatalf("откат осиротевшей задачи покатил выкат: %q", msg)
	}
	if !strings.Contains(msg, "повторный выкат не нужен") {
		t.Fatalf("сообщение отката осиротевшей: %q", msg)
	}
	if got := gitT(t, bare, "rev-parse", "main"); got != before {
		t.Fatalf("локальный откат преждевременно опубликовал состав: %s", got)
	}
	// The taskctl stub records the return to In progress. Restore the actual
	// row as well so the following release could move it if scope leaks.
	write(t, root, "docs/TASKS.md", string(data))
	tpl, err := plans.Parse("bug.toml", `title = "Проба"
[push]
title = "Публикация"
by = "сам"
confirm = "manual"
trace = "pushed"
`)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(plans.NewSnapshot("XR-001", "bug", "agent", tpl, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	path, err := plans.TaskPath("XR-001")
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, path, string(snapshot))
	gitT(t, root, "add", "docs")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 снова в работе")
	published := gitT(t, root, "rev-parse", "main")
	msg, err = cmdShip(root, ShipParams{})
	if err != nil {
		t.Fatalf("после отката осиротевшей поезд должен ехать: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "shipped.marker")); err != nil || strings.TrimSpace(string(got)) != published {
		t.Fatalf("оставшийся поезд должен выкатить %s ровно один раз: %q, %v, %s", published, got, err, msg)
	}
	if published == before || gitT(t, bare, "rev-parse", "deployed") != published ||
		gitT(t, bare, "show", "main:b.txt") != "XR-003" || gitT(t, bare, "ls-tree", "main", "a.txt") != "" {
		t.Fatalf("опубликован или выкачен чужой состав: %s", msg)
	}
	calls, err := os.ReadFile(callLog)
	if err != nil || !strings.Contains(string(calls), "move XR-003 check\n") || strings.Contains(string(calls), "move XR-001 check\n") {
		t.Fatalf("после выпуска в Check должна уйти только XR-003: %q, %v", calls, err)
	}
	merges, err := latestMergedShasAt(root, published, "XR-003")
	if err != nil || len(merges) == 0 {
		t.Fatalf("нет слияния XR-003: %v, %v", merges, err)
	}
	receipt, err := publication.FindForTask(root, "XR-003", gitT(t, root, "rev-parse", merges[0]))
	if err != nil || receipt == nil || receipt.PublishedSHA != published ||
		slices.ContainsFunc(receipt.Tasks, func(task publication.Task) bool { return task.ID == "XR-001" }) {
		t.Fatalf("квитанция должна привязать выпуск к XR-003 без откаченной XR-001: %+v, %v", receipt, err)
	}
	merges, err = latestMergedShasAt(root, published, "XR-001")
	if err != nil || len(merges) == 0 || !slices.Contains(receipt.Commits, gitT(t, root, "rev-parse", merges[0])) {
		t.Fatalf("исходное слияние XR-001 должно остаться в истории публикации: %v, %v", merges, err)
	}
	decision, err := plannext.Decide(root, "XR-001")
	if err != nil || decision.Reason.Code != "publication_required" {
		t.Fatalf("решение плана присвоило откаченной задаче чужую публикацию: %+v, %v", decision, err)
	}
}

// TestShipTagPushRejected сохраняет подтверждённый результат, пока origin
// отвергает тег. Повтор доводит тег и Check без нового запуска установки.
func TestShipTagPushRejected(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	base := gitT(t, root, "rev-parse", "main")
	gitT(t, root, "tag", "deployed", base)
	gitT(t, root, "push", "origin", "refs/tags/deployed")
	write(t, root, ".devkit/deploy.local",
		"deploy = printf \"%s\\n\" \"$DEVKIT_PUBLISHED_SHA\" >> \"$DEVKIT_PROJECT_ROOT/shipped.marker\"\nautonomous = true\n")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(bare, "hooks", "pre-receive")
	write(t, bare, "hooks/pre-receive",
		"#!/bin/sh\nwhile read old new ref; do case \"$ref\" in refs/tags/*) exit 1;; esac; done\nexit 0\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(root, ShipParams{}); err == nil ||
		!strings.Contains(err.Error(), "тег deployed не принят") || !strings.Contains(err.Error(), "повторить shipctl ship") {
		t.Fatalf("ship должен назвать отказ тега и подсказать восстановление: %v", err)
	}
	published := gitT(t, bare, "rev-parse", "main")
	if published == base || gitT(t, root, "rev-parse", "deployed") != base || gitT(t, bare, "rev-parse", "deployed") != base {
		t.Fatal("при отказе тега публикация должна сохраниться, оба тега остаться на старой версии")
	}
	assertOneDeploy := func() {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, "shipped.marker"))
		if err != nil || strings.TrimSpace(string(got)) != published {
			t.Fatalf("установка должна выполниться один раз для %s: %q, %v", published, got, err)
		}
	}
	assertOneDeploy()
	calls, err := os.ReadFile(callLog)
	if err != nil || strings.Contains(string(calls), "move XR-001 check\n") {
		t.Fatalf("до отправки тега доску нельзя переводить в Check: %q, %v", calls, err)
	}

	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(root, ShipParams{}); err != nil {
		t.Fatalf("повтор должен завершить выпуск после снятия запрета: %v", err)
	}
	assertOneDeploy()
	if gitT(t, root, "rev-parse", "deployed") != published || gitT(t, bare, "rev-parse", "deployed") != published {
		t.Fatal("повтор не записал опубликованную версию в оба тега")
	}
	calls, err = os.ReadFile(callLog)
	if err != nil || strings.Count(string(calls), "move XR-001 check\n") != 1 {
		t.Fatalf("после отправки тега нужен один перевод в Check: %q, %v", calls, err)
	}
}

// TestTrainDocsNotCargo: правка только под docs/ в окне выката не делает
// задачу ни грузом поезда, ни осиротевшей: LLD-задача из Backlog не роняет
// ship и не уезжает в Check с чужим выкатом.
func TestTrainDocsNotCargo(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg, "")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	lldCommit(t, root, "XR-002") // XR-002 лежит в Backlog
	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(st, "аномалия") || !strings.Contains(st, "поезд: XR-001 слиты") {
		t.Fatalf("LLD-правка не должна давать ни аномалии, ни места в поезде:\n%s", st)
	}
	msg, err := cmdShip(root, ShipParams{Deploy: "true"})
	if err != nil {
		t.Fatalf("ship с LLD-правкой в окне должен ехать: %v", err)
	}
	if !strings.Contains(msg, "поезд выкачен (XR-001)") {
		t.Fatalf("состав поезда: %q", msg)
	}
	if calls, _ := os.ReadFile(callLog); strings.Contains(string(calls), "XR-002") {
		t.Fatalf("ship не должен переводить LLD-задачу: %q", calls)
	}
}

// TestRevertDocsOnly: откат задачи, правившей только docs/, не катит
// повторный выкат (прод не менялся, а деплой увёз бы копящийся поезд) и не
// двигает тег. Docs-коммит лежит под тегом, вне окна поезда: тут задачу не
// спасает защита inTrain, работает именно фильтр docs/.
func TestRevertDocsOnly(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	addRemote(t, root)
	lldCommit(t, root, "XR-003")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	tag := gitT(t, root, "rev-parse", "deployed")
	write(t, root, ".devkit/deploy.local", "deploy = touch redeployed.marker\nautonomous = true\n")
	msg, err := cmdRevert(root, RevertParams{ID: "XR-003", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "redeployed.marker")); err == nil {
		t.Fatalf("откат документной правки покатил выкат: %q", msg)
	}
	if !strings.Contains(msg, "повторный выкат не нужен") {
		t.Fatalf("сообщение отката: %q", msg)
	}
	if gitT(t, root, "rev-parse", "deployed") != tag {
		t.Fatal("тег deployed сдвинут, хотя прод не менялся")
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "lld", "train.md")); err == nil {
		t.Fatal("правка docs/ не откатилась")
	}
	b, err := loadBoard(root)
	if err != nil {
		t.Fatal(err)
	}
	train, strays, err := trainTasks(root, "main", b)
	if err != nil {
		t.Fatal(err)
	}
	if len(train) != 1 || train[0] != "XR-001" || len(strays) != 0 {
		t.Fatalf("поезд после отката: train=%v strays=%v", train, strays)
	}
}

// TestTrainRevertCustomMsg: откат с кастомным -m (белый список префиксов)
// распознаётся по слову «откат», задача выбывает из поезда.
func TestTrainRevertCustomMsg(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdRevert(root, RevertParams{ID: "XR-001", Msg: "fix: XR-001 откат правки"}); err != nil {
		t.Fatal(err)
	}
	b, err := loadBoard(root)
	if err != nil {
		t.Fatal(err)
	}
	train, strays, err := trainTasks(root, "main", b)
	if err != nil {
		t.Fatal(err)
	}
	if len(train) != 0 || len(strays) != 0 {
		t.Fatalf("после отката поезд должен опустеть: train=%v strays=%v", train, strays)
	}
	// Кастомное сообщение работает и границей: второй заход не находит, что
	// откатывать, а не откатывает прошлый откат вместе со старой правкой.
	if _, err := cmdRevert(root, RevertParams{ID: "XR-001", Msg: "fix: XR-001 откат правки"}); err == nil ||
		!strings.Contains(err.Error(), "откатывать нечего") {
		t.Fatalf("второй откат должен упереться в границу: %v", err)
	}
}

func TestLoadBoardAndReview(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	b, err := loadBoard(root)
	if err != nil {
		t.Fatal(err)
	}
	if b.sectOf("XR-001") != "in-progress" || b.sectOf("XR-002") != "backlog" || b.sectOf("XR-404") != "" {
		t.Fatalf("секции разобраны неверно: %+v", b.sects)
	}
	open, err := trace.OpenReviewNotes(root, "XR-001")
	if err != nil || len(open) != 0 {
		t.Fatalf("закрытое ревью считается открытым: %v %v", open, err)
	}
	if open, _ := trace.OpenReviewNotes(root, "XR-404"); open != nil {
		t.Fatal("отсутствующий файл задачи не должен давать замечаний")
	}
}

// TestPushCarriesGateEnv: разрешение на пуш едет хуку pre-push вместе с самим
// пушем. Окружение вызова собирает общий пакет (DK-697), и проверяется оно
// здесь так, как его видит рубеж: хук отбивает пуш без переменной.
func TestPushCarriesGateEnv(t *testing.T) {
	isolateGit(t)
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	hook := filepath.Join(root, ".git", "hooks", "pre-push")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n[ \"$DEVKIT_PUSH_OK\" = 1 ] || exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, root, "code.txt", "ещё\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "chore: правка")
	if _, err := git(root, "push"); err != nil {
		t.Fatalf("рубеж pre-push отбил пуш: %v", err)
	}
}

// Без taskctl не начинается ни start, ни merge, и отказ обязан называть
// работающую команду установки: старая подсказка звала собирать утилиту из
// devkit/taskctl, каталога, которого после переезда (DK-139, DK-140) нет.
func TestMissingTaskctlNamesTheInstallCommand(t *testing.T) {
	t.Setenv("PATH", "")
	root := t.TempDir()
	for _, c := range []struct {
		name string
		err  error
	}{
		{"start", func() error { _, err := cmdStart(root, StartParams{ID: "XR-001"}); return err }()},
		{"preflight", func() error { _, err := preflight(root); return err }()},
	} {
		if c.err == nil {
			t.Fatalf("%s: без taskctl в PATH команда не отказала", c.name)
		}
		msg := c.err.Error()
		if !strings.Contains(msg, "devkitctl.py update") {
			t.Fatalf("%s: отказ не называет команду установки: %s", c.name, msg)
		}
		if strings.Contains(msg, "devkit/taskctl") {
			t.Fatalf("%s: отказ зовёт в каталог, которого нет после переезда: %s", c.name, msg)
		}
	}
}

// TestCmdoutFrameCatchesSignificant это регрессионный тест DK-266: на выводе со
// значимым маркером (FAIL, panic:) в середине и хвостом без маркеров бывшая
// tail(out) показывала только последние 30 строк, и значимая строка из середины
// пропадала. cmdoutFrame строит сводку по формату LLD, и значимая строка видна
// агенту в блоке significant, а полный вывод лежит в файле по path. Тест падает
// на прежнем tail (в выводе нет ни significant, ни path), на новом проходит.
func TestCmdoutFrameCatchesSignificant(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	// Двести строк: в середине строки 40 и 80 несут FAIL и panic:, последние 30
	// строк (171..200) без маркеров. Прежняя tail(out) отдала бы только хвост.
	var b strings.Builder
	for i := 1; i <= 200; i++ {
		switch i {
		case 40:
			b.WriteString("FAIL middle_row\n")
		case 80:
			b.WriteString("panic: middle_row_two\n")
		default:
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	rendered := cmdoutFrame(root, "test", b.String())
	for _, want := range []string{
		"exit: 1",
		"lines_total: 200",
		"significant:",
		"FAIL middle_row",
		"panic: middle_row_two",
		"tail:",
		"line 200",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("в выжимке нет %q:\n%s", want, rendered)
		}
	}
	// path указывает на существующий файл внутри .devkit/cmdout.
	pathLine := ""
	for _, l := range strings.Split(strings.TrimRight(rendered, "\n"), "\n") {
		if strings.HasPrefix(l, "path: ") {
			pathLine = strings.TrimPrefix(l, "path: ")
			break
		}
	}
	if pathLine == "" {
		t.Fatalf("в выжимке нет path:\n%s", rendered)
	}
	if info, err := os.Stat(pathLine); err != nil || info.Size() == 0 {
		t.Errorf("файл вывода по path не читается или пуст: %s (err=%v)", pathLine, err)
	}
	// Хвост без маркеров: значимые строки из середины в хвост не попадают.
	for _, bad := range []string{"FAIL middle_row", "panic: middle_row_two"} {
		tailStart := strings.Index(rendered, "tail:\n")
		if tailStart < 0 {
			t.Fatal("хвост не найден в выжимке")
		}
		if strings.Contains(rendered[tailStart:], bad) {
			t.Errorf("значимая строка %q попала в хвост, а хвост был без маркеров", bad)
		}
	}
}

// TestCmdoutFrameShortOutput: ниже порога выжимка не строится, полный вывод
// отдаётся как есть, к нему приписывается path к файлу. Это путь коротких
// статусных выводов git (status --porcelain с парой строк), где резать нечего.
func TestCmdoutFrameShortOutput(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	out := " M code.txt\n?? draft.txt\n"
	rendered := cmdoutFrame(root, "git-status", out)
	if !strings.HasPrefix(rendered, out) {
		t.Errorf("короткий вывод не прошёл как есть: %q", rendered)
	}
	if !strings.Contains(rendered, "path: ") {
		t.Errorf("path пропал в коротком выводе: %q", rendered)
	}
	if strings.Contains(rendered, "lines_total") {
		t.Errorf("поле lines_total не должно присутствовать ниже порога: %q", rendered)
	}
}

// branchSewnWithMain собирает длинную ветку, которую догнали слиянием, а не
// ребейзом: ветка и main правят одну строку, конфликт разведён один раз в
// merge-коммите. Ребейз такую ветку расплющивает и возвращает конфликт по
// коммиту, поэтому звать его после сшивки нельзя (DK-637).
func branchSewnWithMain(t *testing.T, root string) {
	t.Helper()
	gitT(t, root, "checkout", "-qb", "xr-001-fix")
	write(t, root, "code.txt", "правка ветки\n")
	write(t, root, "fix_test.go", "package main\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "fix: XR-001 правка")
	gitT(t, root, "checkout", "-q", "main")
	write(t, root, "code.txt", "правка main\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "chore: правка на main")
	gitT(t, root, "checkout", "-q", "xr-001-fix")
	if out, err := exec.Command("git", "-C", root, "merge", "main").CombinedOutput(); err == nil {
		t.Fatalf("сшивка обязана конфликтовать, иначе тест не про то:\n%s", out)
	}
	write(t, root, "code.txt", "сшито руками\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "merge: XR-001 сшивка с main")
	completeReviewAudit(t, root, "XR-001", true)
}

// TestMergeSewnBranchKeepsHistory: ветка, вобравшая main слиянием, сливается
// без ребейза. До DK-637 ребейз звался безусловно, расплющивал сшивку и падал
// на возвращённом конфликте, так что длинная ветка не сливалась вообще никак.
func TestMergeSewnBranchKeepsHistory(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchSewnWithMain(t, root)
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatalf("сшитая ветка не слилась: %v", err)
	}
	if !strings.Contains(msg, "слита в main fast-forward") {
		t.Fatalf("слияние не fast-forward: %q", msg)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "code.txt")); string(got) != "сшито руками\n" {
		t.Fatalf("на main уехало не разведённое слиянием: %q", got)
	}
	log := gitT(t, root, "log", "--format=%s")
	for _, want := range []string{"fix: XR-001 правка", "merge: XR-001 сшивка с main"} {
		if !strings.Contains(log, want) {
			t.Fatalf("ребейз расплющил историю, нет %q:\n%s", want, log)
		}
	}
}

// Слияние заводит начальный тег без подписи. Два отдельных выката
// и откат двигают deployed даже при tag.gpgsign=true.
func TestDeployTagUnderGPGSign(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	gitT(t, root, "config", "tag.gpgsign", "true")

	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatalf("поездной merge с включённой подписью тегов: %v", err)
	}
	gitT(t, root, "rev-parse", "--verify", "deployed") // первый merge --train завёл тег

	write(t, root, ".devkit/deploy.local", "deploy = touch shipped.marker\nautonomous = false\n")
	if _, err := cmdShip(root, ShipParams{Deploy: "true"}); err != nil {
		t.Fatalf("ship с включённой подписью тегов: %v", err)
	}
	afterShip := gitT(t, root, "rev-parse", "deployed")
	if afterShip != gitT(t, root, "rev-parse", "main^") {
		t.Fatal("тег deployed не сдвинут выкатом при включённой подписи")
	}

	write(t, root, "docs/tasks/XR-003.md", "# XR-003\n\n## Сценарий проверки\n\nАгентский: `shipctl status`.\n"+fixtureRehearsal+fixtureReviewLevel)
	// Добавляется только свой файл, а не «.»: .devkit/deploy.local уже лежит
	// untracked (написан выше для ship), и без глобального excludesFile машины
	// (свежий HOME обкатки его не несёт) «git add .» увёз бы его в этот же
	// коммит, испортив его docs-only статус и подмешав XR-003 в поезд раньше
	// времени.
	gitT(t, root, "add", "docs/tasks/XR-003.md")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-003 файл")
	branchFor(t, root, "XR-003", "xr-003-fix", "b.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-003", Test: "true"}); err != nil {
		t.Fatalf("одиночный merge на существующий тег с включённой подписью: %v", err)
	}
	if got := gitT(t, root, "rev-parse", "deployed"); got != afterShip {
		t.Fatal("локальное слияние сдвинуло точку выката")
	}
	if _, err := cmdShip(root, ShipParams{Deploy: "true"}); err != nil {
		t.Fatalf("второй выкат при включённой подписи: %v", err)
	}
	afterSecondShip := gitT(t, root, "rev-parse", "deployed")
	if afterSecondShip == afterShip {
		t.Fatal("второй выкат не сдвинул тег deployed")
	}

	if _, err := cmdRevert(root, RevertParams{ID: "XR-003"}); err != nil {
		t.Fatalf("revert с включённой подписью тегов: %v", err)
	}
	afterRevert := gitT(t, root, "rev-parse", "deployed")
	if afterRevert == afterSecondShip {
		t.Fatal("тег deployed не сдвинут откатом при включённой подписи")
	}
}
