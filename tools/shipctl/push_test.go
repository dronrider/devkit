package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/publication"
)

// boardCommit кладёт коммит, трогающий только файл задачи: то, что рубеж
// DK-602 обязан считать чистой доской вне зависимости от ID в subject.
func boardCommit(t *testing.T, root, id, note string) {
	t.Helper()
	write(t, root, "docs/tasks/"+id+".md", "# "+id+"\n"+note+"\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): "+id+" "+note)
}

// Разрешённый ID позволяет подготовить вопрос про весь смешанный состав.
func TestPushMixedRangePasses(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	codeCommit(t, root, "XR-001", "feature.txt")
	boardCommit(t, root, "XR-001", "ход")
	acceptFixturePublication(t, root, bare, "XR-001", 2)
}

func acceptFixturePublication(t *testing.T, root, bare, taskID string, count int) {
	t.Helper()
	before := gitT(t, bare, "rev-parse", "main")
	local := gitT(t, root, "rev-parse", "main")
	msg, err := cmdPush(root, PushParams{})
	if err != nil || !strings.Contains(msg, "Опубликовать") ||
		!strings.Contains(msg, taskID) || !strings.Contains(msg, local) {
		t.Fatalf("вопрос не назвал задачу и состав: %q, %v", msg, err)
	}
	request, err := publication.CurrentRequest(root)
	if err != nil || request == nil || request.BaseSHA != before ||
		request.PublishedSHA != local || len(request.Commits) != count {
		t.Fatalf("запрос не сохраняет весь диапазон: %+v, %v", request, err)
	}
	if _, err := cmdPush(root, PushParams{}); err != nil || gitT(t, bare, "rev-parse", "main") != before {
		t.Fatalf("публикация началась до ответа: %v", err)
	}
	if _, err := cmdPush(root, PushParams{AnswerID: request.ID, Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, bare, "rev-parse", "main"); got != before {
		t.Fatalf("запись ответа сдвинула origin: %s", got)
	}
	if msg, err := cmdPush(root, PushParams{}); err != nil || !strings.Contains(msg, local) {
		t.Fatalf("согласованная отправка не завершилась: %q, %v", msg, err)
	}
	if got := gitT(t, bare, "rev-parse", "main"); got != local {
		t.Fatalf("согласованный состав не принят: origin=%s local=%s", got, local)
	}
}

// TestPushPureBoardRangePasses: чистая доска без единого кода проходит, как и
// раньше до DK-602.
func TestPushPureBoardRangePasses(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	boardCommit(t, root, "XR-001", "ход")

	if _, err := cmdPush(root, PushParams{}); err != nil {
		t.Fatalf("чистая доска должна пройти: %v", err)
	}
	local := gitT(t, root, "rev-parse", "main")
	if remote := gitT(t, bare, "rev-parse", "main"); remote != local {
		t.Fatalf("origin не сдвинулся: origin=%s local=%s", remote, local)
	}
}

// TestPushBareCodeWithoutIDRefused: голый код без ID задачи в subject рубеж
// отбивает по-старому, origin остаётся нетронутым.
func TestPushBareCodeWithoutIDRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	before := gitT(t, bare, "rev-parse", "main")
	write(t, root, "tools/app.txt", "правка\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "правка без ID задачи")

	_, err := cmdPush(root, PushParams{})
	if err == nil {
		t.Fatal("голый код без ID должен отбить пуш")
	}
	if !strings.Contains(err.Error(), "без ID задачи") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
	if after := gitT(t, bare, "rev-parse", "main"); after != before {
		t.Fatalf("origin сдвинулся при отказе: было %s стало %s", before, after)
	}
}

// TestPushCodeWithBacklogIDRefused: код с ID задачи, которая ещё в Backlog
// (XR-002 в setup), рубеж тоже отбивает: работа над ней не начата.
func TestPushCodeWithBacklogIDRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	before := gitT(t, bare, "rev-parse", "main")
	codeCommit(t, root, "XR-002", "backlog.txt")

	_, err := cmdPush(root, PushParams{})
	if err == nil {
		t.Fatal("код с ID из Backlog должен отбить пуш")
	}
	if !strings.Contains(err.Error(), "XR-002") || !strings.Contains(err.Error(), "Backlog") {
		t.Fatalf("отказ не называет задачу и Backlog: %v", err)
	}
	if after := gitT(t, bare, "rev-parse", "main"); after != before {
		t.Fatalf("origin сдвинулся при отказе: было %s стало %s", before, after)
	}
}

// archiveCommit заводит строку архива для ID: доска (docs/TASKS-archive.md)
// это тоже boardOnly, не код, а рубеж обязан считать такой ID легитимным для
// последующего код-коммита с ним же (DK-602, замечание ревью: фикс уже
// закрытой и заархивированной задачи это обычный код-коммит, а не дыра).
func archiveCommit(t *testing.T, root, id string) {
	t.Helper()
	row := "| " + id + " | Тест | task | P3 | 2026-01-01 | [tasks/archive/2026/" + id + ".md](tasks/archive/2026/" + id + ".md) |\n"
	write(t, root, "docs/TASKS-archive.md",
		"# devkit: сделано\n\n| ID | Задача | Тип | P | Закрыто | Ссылка |\n|--------|--------|-----|---|---|--------|\n"+row)
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): "+id+" закрыта, строка в архив")
}

// TestPushCodeWithUnknownIDRefused: ID задачи, которой на доске нет вообще
// (не в живом docs/TASKS.md и не в docs/TASKS-archive.md, опечатка,
// выдуманный номер, незаведённая задача), рубеж отбивает явно, а не
// пропускает молча (DK-602, замечание ревью на rangeVerdict/sectOf).
func TestPushCodeWithUnknownIDRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	before := gitT(t, bare, "rev-parse", "main")
	codeCommit(t, root, "XR-404", "unknown.txt")

	_, err := cmdPush(root, PushParams{})
	if err == nil {
		t.Fatal("код с ID, которого нет ни на доске, ни в архиве, должен отбить пуш")
	}
	if !strings.Contains(err.Error(), "XR-404") || !strings.Contains(err.Error(), "архив") {
		t.Fatalf("отказ не называет задачу и архив: %v", err)
	}
	if after := gitT(t, bare, "rev-parse", "main"); after != before {
		t.Fatalf("origin сдвинулся при отказе: было %s стало %s", before, after)
	}
}

// ID из архива тоже допустим в запросе на публикацию.
func TestPushCodeWithArchivedIDPasses(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	archiveCommit(t, root, "XR-050")
	bare := addRemote(t, root)
	codeCommit(t, root, "XR-050", "fix-after-close.txt")
	acceptFixturePublication(t, root, bare, "XR-050", 1)
}

// TestPushCheckOnlyDoesNotPush: --check-only только отвечает вердиктом по
// названной паре sha и не трогает origin, тем самым флагом её зовёт
// hooks/pre-push.
func TestPushCheckOnlyDoesNotPush(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	before := gitT(t, bare, "rev-parse", "main")
	remoteSHA := gitT(t, root, "rev-parse", "origin/main")
	codeCommit(t, root, "XR-001", "feature.txt")
	localSHA := gitT(t, root, "rev-parse", "main")
	// След ревью на HEAD: без него код диапазона отбивает ворот следа, и
	// предмет этого теста (что --check-only не пушит) до проверки не доедет.
	completeReviewAudit(t, root, "external-review", false)
	reviewNote(t, root, "Ярлык: external-review\nУровень 1 до "+short(localSHA)+": рутина")

	if _, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: remoteSHA, LocalSHA: localSHA}); err != nil {
		t.Fatalf("check-only с легитимным ID должен пройти: %v", err)
	}
	if after := gitT(t, bare, "rev-parse", "main"); after != before {
		t.Fatalf("--check-only не должен пушить: было %s стало %s", before, after)
	}

	write(t, root, "tools/bare.txt", "код\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "код без ID")
	localSHA2 := gitT(t, root, "rev-parse", "main")
	if _, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: remoteSHA, LocalSHA: localSHA2}); err == nil {
		t.Fatal("check-only с голым кодом должен отказать")
	}
	if after := gitT(t, bare, "rev-parse", "main"); after != before {
		t.Fatalf("--check-only не должен пушить и при отказе: было %s стало %s", before, after)
	}
}

// TestPushRenameIntoBoardIsRefused: перенос кода в docs/tasks/ не должен
// сходить за доску, --no-renames в rangeVerdict держит ту же дыру закрытой,
// что и старый разбор в hooks/pre-push (DK-119).
func TestPushRenameIntoBoardIsRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	before := gitT(t, bare, "rev-parse", "main")
	write(t, root, "tools/movable.txt", "код\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "код перед переносом")
	gitT(t, root, "mv", "tools/movable.txt", "docs/tasks/movable.md")
	gitT(t, root, "commit", "-qm", "перенос кода в доску без ID")

	if _, err := cmdPush(root, PushParams{}); err == nil {
		t.Fatal("перенос кода в docs/tasks/ не должен сходить за доску")
	}
	if after := gitT(t, bare, "rev-parse", "main"); after != before {
		t.Fatalf("origin сдвинулся при отказе: было %s стало %s", before, after)
	}
}

// TestPushNothingToPush: main и origin/main совпадают, команда молчит без
// ошибки и без пуша.
func TestPushNothingToPush(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)

	msg, err := cmdPush(root, PushParams{})
	if err != nil {
		t.Fatalf("нечего пушить не должно быть ошибкой: %v", err)
	}
	if !strings.Contains(msg, "пушить нечего") {
		t.Fatalf("сообщение не называет пустой диапазон: %q", msg)
	}
}

// reviewNote кладёт след ревью git-заметкой на HEAD, тем же способом, каким его
// пишет `taskctl review level` в репозитории без доски.
func reviewNote(t *testing.T, root, line string) {
	t.Helper()
	gitT(t, root, "notes", "--ref=review", "add", "-f", "-m", line, "HEAD")
}

// checkOnly зовёт проверку диапазона от origin/main до текущей ветки тем же
// способом, каким её зовёт hooks/pre-push: парой sha и пушимой ссылкой
// текущей ветки.
func checkOnly(t *testing.T, root string) error {
	t.Helper()
	remote := gitT(t, root, "rev-parse", "origin/main")
	local := gitT(t, root, "rev-parse", "HEAD")
	branch := gitT(t, root, "rev-parse", "--abbrev-ref", "HEAD")
	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: remote, LocalSHA: local,
		PushedRef: "refs/heads/" + branch})
	return err
}

// TestPushGateRefusesCodeWithoutReviewTrace: код с легитимным ID задачи, но без
// следа ревью, ворот отбивает. ID в subject говорит, чья это правка, а не
// то, что её кто-то читал.
func TestPushGateRefusesCodeWithoutReviewTrace(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	codeCommit(t, root, "XR-001", "feature.txt")

	err := checkOnly(t, root)
	if err == nil {
		t.Fatal("код без следа ревью должен отбиваться")
	}
	if !strings.Contains(err.Error(), "нет следа ревью") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
	if !strings.Contains(err.Error(), "taskctl review level") {
		t.Fatalf("отказ не говорит, чем поставить след: %v", err)
	}
	// DK-763: отказ не подсказывает субагенту обход рубежа, тот читает
	// подсказку как разрешённую команду, а не как след прямого слова
	// человека.
	if strings.Contains(err.Error(), "DEVKIT_PUSH_OK") {
		t.Fatalf("отказ называет переменную обхода: %v", err)
	}
	if strings.Contains(err.Error(), "--no-verify") {
		t.Fatalf("отказ подсказывает --no-verify: %v", err)
	}
}

// TestPushGatePassesWithReviewNote: заметка ревью ровно на HEAD пропускает код.
func TestPushGatePassesWithReviewNote(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	codeCommit(t, root, "XR-001", "feature.txt")
	completeReviewAudit(t, root, "external-review", false)
	reviewNote(t, root, "Ярлык: external-review\nУровень 2 до a1b2c3d: неопределённость 1")

	if err := checkOnly(t, root); err != nil {
		t.Fatalf("заметка ревью на HEAD должна пропускать код: %v", err)
	}
}

// TestPushGateRefusesNoteOnAncestor: заметка на прошлом коммите след с HEAD не
// снимает, иначе код, дописанный после ревью, уезжал бы под чужим следом.
func TestPushGateRefusesNoteOnAncestor(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	codeCommit(t, root, "XR-001", "feature.txt")
	reviewNote(t, root, "Уровень 2 до a1b2c3d: неопределённость 1")
	codeCommit(t, root, "XR-001", "later.txt")

	if err := checkOnly(t, root); err == nil {
		t.Fatal("код, дописанный после ревью, должен отбиваться")
	}
}

// TestPushGatePassesWithTaskFileLevel: у ветки задачи доски след живёт строкой
// уровня в файле задачи, и заметки такой ветке не нужно.
func TestPushGatePassesWithTaskFileLevel(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	gitT(t, root, "checkout", "-q", "-b", "xr-001-worktree")
	codeCommit(t, root, "XR-001", "feature.txt")

	completeReviewAudit(t, root, "XR-001", true)
	if err := checkOnly(t, root); err != nil {
		t.Fatalf("строка уровня в docs/tasks/XR-001.md должна пропускать код ветки: %v", err)
	}
}

// TestPushGateRefusesTaskBranchWithoutLevel: та же ветка задачи, но со снятой
// строкой уровня, отбивается, и отказ называет файл, в котором её нет.
func TestPushGateRefusesTaskBranchWithoutLevel(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	gitT(t, root, "checkout", "-q", "-b", "xr-001")
	write(t, root, "docs/tasks/XR-001.md", "# XR-001\n\n## Ревью\n\n- гонка в close: исправлено\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 ревью без уровня")
	codeCommit(t, root, "XR-001", "feature.txt")

	err := checkOnly(t, root)
	if err == nil {
		t.Fatal("ветка задачи без строки уровня должна отбиваться")
	}
	if !strings.Contains(err.Error(), "docs/tasks/XR-001.md") {
		t.Fatalf("отказ не называет файл задачи: %v", err)
	}
}

// TestPushGatePassesPureBoard: чистая доска без кода проходит без следа ревью,
// как и раньше: коммит доски пушится сразу, а ревьюить там нечего.
func TestPushGatePassesPureBoard(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	boardCommit(t, root, "XR-001", "ход")

	if err := checkOnly(t, root); err != nil {
		t.Fatalf("чистая доска должна проходить без следа ревью: %v", err)
	}
}

// TestPushGateOutsideBoard: в репозитории без доски критерий DK-602 про ID
// неприменим, а ворот следа ревью работает: голый код отбит, код с заметкой
// проходит.
func TestPushGateOutsideBoard(t *testing.T) {
	t.Setenv("DEVKIT_HOME", fakeDevkit(t, false))
	root := t.TempDir()
	gitT(t, root, "init", "-q", "-b", "main")
	gitT(t, root, "config", "user.email", "test@test")
	gitT(t, root, "config", "user.name", "test")
	write(t, root, "code.txt", "первый\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "feat: первая правка")
	base := gitT(t, root, "rev-parse", "HEAD")
	write(t, root, "code.txt", "второй\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "feat: правка без ID задачи")
	head := gitT(t, root, "rev-parse", "HEAD")

	if _, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: base, LocalSHA: head}); err == nil {
		t.Fatal("код без следа ревью должен отбиваться и вне доски")
	}
	completeReviewAudit(t, root, "outside", false)
	reviewNote(t, root, "Ярлык: outside\nКруг 1 до "+short(head)+": без замечаний")
	if _, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: base, LocalSHA: head}); err != nil {
		t.Fatalf("заметка ревью должна пропускать код вне доски: %v", err)
	}
}

// corpRepo собирает репозиторий контурной раскладки: боковые директории
// проектов лежат подкаталогами одного репозитория, доска каждого это
// <проект>/docs/TASKS.md, привязка корп-контура у корня доски (DK-796).
func corpRepo(t *testing.T) (root, base string) {
	t.Helper()
	root = t.TempDir()
	gitT(t, root, "init", "-q", "-b", "main")
	gitT(t, root, "config", "user.email", "test@test")
	gitT(t, root, "config", "user.name", "test")
	write(t, root, "authn/docs/TASKS.md", "# Доска authn\n")
	write(t, root, "authn/docs/TASKS-archive.md", "| архив authn |\n")
	write(t, root, "authn/docs/tasks/AU-001.md", "# AU-001\n")
	write(t, root, "authn/.devkit/tracker.local", "repo = ../../authn\n")
	write(t, root, "cap_autotests/docs/TASKS.md", "# Доска cap_autotests\n")
	write(t, root, "cap_autotests/docs/tasks/CA-001.md", "# CA-001\n")
	write(t, root, "cap_autotests/.devkit/tracker.local", "repo = ../../cap_autotests\n")
	write(t, root, "README.md", "контур\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "seed")
	return root, gitT(t, root, "rev-parse", "HEAD")
}

// TestPushCorpNestedBoardPasses: коммит доски подкаталога контура проходит
// --check-only без ID в subject и без следа ревью, как и домашняя доска.
// До DK-796 путь authn/docs/TASKS.md не сходил под docs/TASKS.md от корня
// репозитория, и калитка считала его кодом.
func TestPushCorpNestedBoardPasses(t *testing.T) {
	t.Parallel()
	root, base := corpRepo(t)
	write(t, root, "authn/docs/TASKS.md", "# Доска authn\n| AU-001 | ход |\n")
	write(t, root, "authn/docs/TASKS-archive.md", "| архив authn |\n| AU-001 | сдана |\n")
	write(t, root, "authn/docs/tasks/AU-001.md", "# AU-001\nход\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "chore(authn): доска проекта с префиксом AU")
	head := gitT(t, root, "rev-parse", "HEAD")

	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: base, LocalSHA: head})
	if err != nil {
		t.Fatalf("коммит доски подкаталога должен проходить check-only: %v", err)
	}
}

// TestPushCorpNestedTaskFilePasses: правка файла задачи боковой директории
// (cap_autotests/docs/tasks/CA-001.md) идёт тем же порядком, что и доска.
func TestPushCorpNestedTaskFilePasses(t *testing.T) {
	t.Parallel()
	root, base := corpRepo(t)
	write(t, root, "cap_autotests/docs/tasks/CA-001.md", "# CA-001\nход\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): CA-001 ход")
	head := gitT(t, root, "rev-parse", "HEAD")

	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: base, LocalSHA: head})
	if err != nil {
		t.Fatalf("правка файла задачи подкаталога должна проходить check-only: %v", err)
	}
}

// TestPushNestedStandBoardStillRefused: вложенный docs/TASKS.md без привязки
// корп-контура (стенд tools/obeycheck/testdata/project внутри обычного
// проекта) за доску не сходит и по-прежнему отбивается как код.
func TestPushNestedStandBoardStillRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	write(t, root, "tools/obeycheck/testdata/project/docs/TASKS.md", "# стенд\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "правка стенда с доской")

	if err := checkOnly(t, root); err == nil {
		t.Fatal("правка стенда с доской должна отбиваться по-прежнему")
	}
}

// TestPushGateAutonomousTaskBranchPasses: DK-1324, калитка веток задач.
// autonomous=true в deploy.local основного чекаута, текущая ветка это ветка
// задачи (xr-001), код с легитимным ID проходит без следа ревью.
func TestPushGateAutonomousTaskBranchPasses(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = true\n")
	gitT(t, root, "checkout", "-q", "-b", "xr-001")
	// Строку уровня снимаем: только автономность должна пускать этот диапазон,
	// а не случайно оставшийся след ревью из фикстуры.
	write(t, root, "docs/tasks/XR-001.md", "# XR-001\n\n## Ревью\n\n- гонка без уровня\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 ревью без уровня")
	codeCommit(t, root, "XR-001", "feature.txt")

	if err := checkOnly(t, root); err != nil {
		t.Fatalf("автономный режим и ветка задачи должны пускать код без следа ревью: %v", err)
	}
}

// TestPushGateAutonomousMainStillRefused: DK-1324, main остаётся вопросом
// человека. Даже при autonomous=true пуш main без следа ревью отбивается.
func TestPushGateAutonomousMainStillRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = true\n")
	codeCommit(t, root, "XR-001", "feature.txt")

	err := checkOnly(t, root)
	if err == nil {
		t.Fatal("main без следа ревью должен отбиваться даже при autonomous=true")
	}
	if !strings.Contains(err.Error(), "нет следа ревью") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestPushGateAutonomousFromWorktreeReadsPrimaryRoot: DK-1324, deploy.local
// лежит в основном чекауте (gitignored), worktree его не несёт. Пуш из
// worktree задачи читает autonomous через primaryRoot и пускает код.
func TestPushGateAutonomousFromWorktreeReadsPrimaryRoot(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = true\n")
	wt := filepath.Join(t.TempDir(), "wt-xr-001")
	gitT(t, root, "worktree", "add", "-q", "-b", "xr-001-wt", wt, "main")
	write(t, wt, "feature.txt", "правка\n")
	// Строку уровня в файле задачи снимаем: иначе ворот отпустил бы диапазон
	// по следу ревью, не читая deploy.local из основного чекаута.
	write(t, wt, "docs/tasks/XR-001.md", "# XR-001\n\n## Ревью\n\n- гонка без уровня\n")
	gitT(t, wt, "add", ".")
	gitT(t, wt, "commit", "-qm", "feat: XR-001 правка из worktree")

	remote := gitT(t, wt, "rev-parse", "origin/main")
	local := gitT(t, wt, "rev-parse", "HEAD")
	if _, err := cmdPush(wt, PushParams{CheckOnly: true, RemoteSHA: remote, LocalSHA: local,
		PushedRef: "refs/heads/xr-001-wt"}); err != nil {
		t.Fatalf("пуш из worktree при autonomous=true в основном чекауте должен проходить: %v", err)
	}
	_ = bare
}

// TestPushGateNonAutonomousTaskBranchStillRefused: DK-1324, при
// autonomous=false (значение по умолчанию) ветка задачи без следа ревью
// отбивается как раньше.
func TestPushGateNonAutonomousTaskBranchStillRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = false\n")
	gitT(t, root, "checkout", "-q", "-b", "xr-001")
	// Строку уровня в файле задачи снимаем: фикстура setup несёт её, и с ней
	// ворот отпустил бы диапазон, не проверив автономность.
	write(t, root, "docs/tasks/XR-001.md", "# XR-001\n\n## Ревью\n\n- гонка без уровня\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 ревью без уровня")
	codeCommit(t, root, "XR-001", "feature.txt")

	err := checkOnly(t, root)
	if err == nil {
		t.Fatal("при autonomous=false ветка задачи без следа ревью должна отбиваться")
	}
	if !strings.Contains(err.Error(), "нет следа ревью") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestPushGateAutonomousHeadMainRefused: DK-1324, обход судит пушимую ссылку,
// а не текущую ветку работы: git push HEAD:main из-под ветки задачи обходом
// не идёт, и без следа ревью пуш main отбивается.
func TestPushGateAutonomousHeadMainRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = true\n")
	gitT(t, root, "checkout", "-q", "-b", "xr-001")
	write(t, root, "docs/tasks/XR-001.md", "# XR-001\n\n## Ревью\n\n- гонка без уровня\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 ревью без уровня")
	codeCommit(t, root, "XR-001", "feature.txt")

	remote := gitT(t, root, "rev-parse", "origin/main")
	local := gitT(t, root, "rev-parse", "HEAD")
	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: remote, LocalSHA: local,
		PushedRef: "refs/heads/main"})
	if err == nil {
		t.Fatal("пуш HEAD:main из-под ветки задачи должен отбиваться без следа ревью")
	}
	if !strings.Contains(err.Error(), "нет следа ревью") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestPushGateAutonomousNewTaskBranchFirstPushPasses: DK-1324, первый пуш
// новой ветки задачи (нулевой remote_sha) в автономном режиме проходит:
// диапазон первых коммитов меряется от origin/main, вершина ветки после
// пуша становится опорой следующих.
func TestPushGateAutonomousNewTaskBranchFirstPushPasses(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = true\n")
	gitT(t, root, "checkout", "-q", "-b", "xr-001")
	write(t, root, "docs/tasks/XR-001.md", "# XR-001\n\n## Ревью\n\n- гонка без уровня\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 ревью без уровня")
	codeCommit(t, root, "XR-001", "feature.txt")

	local := gitT(t, root, "rev-parse", "HEAD")
	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: strings.Repeat("0", 40),
		LocalSHA: local, PushedRef: "refs/heads/xr-001"})
	if err != nil {
		t.Fatalf("первый пуш ветки задачи при autonomous=true должен проходить: %v", err)
	}
}

// TestPushGateAutonomousNewBareCodeWithoutIDRefused: DK-1324, голый код без
// ID задачи не уходит и первым пушем: диапазон меряется от origin/main,
// когда remote в дереве есть.
func TestPushGateAutonomousNewBareCodeWithoutIDRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = true\n")
	gitT(t, root, "checkout", "-q", "-b", "xr-001")
	write(t, root, "docs/tasks/XR-001.md", "# XR-001\n\n## Ревью\n\n- гонка без уровня\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 ревью без уровня")
	codeCommit(t, root, "", "feature.txt")

	local := gitT(t, root, "rev-parse", "HEAD")
	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: strings.Repeat("0", 40),
		LocalSHA: local, PushedRef: "refs/heads/xr-001"})
	if err == nil {
		t.Fatal("голый код без ID должен отбиваться и первым пушем ветки задачи")
	}
	if !strings.Contains(err.Error(), "код без ID задачи") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestPushGateAutonomousNewForeignBranchFirstPushRefused: DK-1324, первый пуш
// чужой ветки в автономном режиме отбивается: обход открывает только ветка
// задачи.
func TestPushGateAutonomousNewForeignBranchFirstPushRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	writeDeployCfg(t, root, "autonomous = true\n")
	gitT(t, root, "checkout", "-q", "-b", "feature")
	codeCommit(t, root, "XR-001", "feature.txt")

	local := gitT(t, root, "rev-parse", "HEAD")
	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: strings.Repeat("0", 40),
		LocalSHA: local, PushedRef: "refs/heads/feature"})
	if err == nil {
		t.Fatal("первый пуш чужой ветки должен отбиваться даже при autonomous=true")
	}
	if !strings.Contains(err.Error(), "новая ветка") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestPushGateAutonomousNewTaskBranchWithoutAutonomyRefused: DK-1324, без
// autonomous = true первый пуш ветки задачи отбивается как раньше.
func TestPushGateAutonomousNewTaskBranchWithoutAutonomyRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	addRemote(t, root)
	gitT(t, root, "checkout", "-q", "-b", "xr-001")
	codeCommit(t, root, "XR-001", "feature.txt")

	local := gitT(t, root, "rev-parse", "HEAD")
	_, err := cmdPush(root, PushParams{CheckOnly: true, RemoteSHA: strings.Repeat("0", 40),
		LocalSHA: local, PushedRef: "refs/heads/xr-001"})
	if err == nil {
		t.Fatal("при autonomous=false первый пуш ветки задачи должен отбиваться")
	}
	if !strings.Contains(err.Error(), "новая ветка") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestPushRuleCarriesAutonomyException: DK-1324, правило Git в RULES.core.md
// несёт исключение про автономный режим shipctl, иначе агент в автономном
// проекте стоял бы на рядовом пуше ветки задачи, прочитав запрет.
func TestPushRuleCarriesAutonomyException(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "RULES.core.md"))
	if err != nil {
		t.Fatal(err)
	}
	gitSec, after, ok := strings.Cut(string(data), "## Git")
	if !ok {
		t.Fatal("в RULES.core.md нет раздела Git")
	}
	gitSec = after
	if idx := strings.Index(gitSec, "\n## "); idx >= 0 {
		gitSec = gitSec[:idx]
	}
	gitSec = strings.Join(strings.Fields(gitSec), " ")
	if !strings.Contains(gitSec, "shipctl push") ||
		!strings.Contains(gitSec, "Согласие на весь исходящий диапазон") {
		t.Fatal("раздел Git не объясняет границу публикации main")
	}
	if !strings.Contains(gitSec, "В автономном режиме пуш ветки задач идёт без него") {
		t.Fatal("раздел Git не несёт исключения ревью для автономного режима")
	}
}

func TestPushRequiresReleasePreflight(t *testing.T) {
	root, callLog := setup(t, rowInProg, "")
	bare := addRemote(t, root)
	base := gitT(t, bare, "rev-parse", "main")
	writeDeployCfg(t, root, "autonomous = true\n")
	codeCommit(t, root, "XR-001", "feature.txt")
	script := filepath.Join(filepath.Dir(callLog), "taskctl")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' 'нет обкатки сценария'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := cmdPush(root, PushParams{})
	if err == nil || !strings.Contains(err.Error(), "ворота перевода в Check") ||
		!strings.Contains(err.Error(), "нет обкатки сценария") {
		t.Fatalf("прямая публикация пропустила ворота: %v", err)
	}
	if got := gitT(t, bare, "rev-parse", "main"); got != base {
		t.Fatalf("origin сдвинулся до готовности к выпуску: %s", got)
	}
}

func TestPublicationAppsReadPublishedTaskCard(t *testing.T) {
	root, _ := setup(t, rowInProg+rowInProg3, "")
	writeDeployCfg(t, root, webWorkerCfg(root, false))
	base := gitT(t, root, "rev-parse", "main")
	write(t, root, "web/a.go", "package web\n")
	gitT(t, root, "add", "--", "web/a.go")
	gitT(t, root, "commit", "-qm", "feat: веб")
	web := gitT(t, root, "rev-parse", "main")
	codeCommit(t, root, "XR-003", "worker/b.go")
	worker := gitT(t, root, "rev-parse", "main")

	card := "# XR-001\n\n## Выкат\n\n- 2026-12-23 слито: "
	write(t, root, "docs/tasks/XR-001.md", card+web+"\n")
	gitT(t, root, "add", "--", "docs/tasks/XR-001.md")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 коммиты слияния")
	tip := gitT(t, root, "rev-parse", "main")
	write(t, root, "docs/tasks/XR-001.md", card+worker+"\n")

	b, err := loadBoardRef(root, tip)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := publication.Snapshot{BaseSHA: base, PublishedSHA: tip, Commits: []string{web, worker, tip}}
	if err := publicationTasks(root, &snapshot, b, false); err != nil {
		t.Fatal(err)
	}
	for _, task := range snapshot.Tasks {
		if task.ID == "XR-001" && task.MergeSHA == web && strings.Join(task.Apps, ",") == "web" {
			return
		}
	}
	t.Fatalf("приложения задачи не соответствуют опубликованной карточке: %+v", snapshot.Tasks)
}
