package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/sessions"
	"github.com/dronrider/devkit/internal/taskform"
)

// Принадлежность коммита задаче, откат и правка одной доски считаются тем же
// кодом, что признак «слита» (internal/merged, решение 2 LLD DK-933): поезд,
// откат и ожидание обязаны сходиться в том, чей это коммит.

// ownsSubject: владелец коммита это первый ID в subject с префиксом задачи.
// Упомянуть соседнюю задачу в сообщении законно («пробел DoD цели XR-002
// снят»), и поиск ID словом записывал бы такой коммит в чужой код.
func ownsSubject(subj, id string) bool { return merged.OwnsSubject(subj, id) }

// firstID возвращает первый ID вида «<pref>-<число>», стоящий в s словом.
func firstID(s, pref string) string { return merged.FirstID(s, pref) }

// isRevertSubject распознаёт коммит-откат: штатное «revert: ...» либо своё
// сообщение со словом «откат» (конвенция для проектов с белым списком
// префиксов, см. README).
func isRevertSubject(subj string) bool { return merged.IsRevert(subj) }

// boardOnly: коммит трогает только доску и файлы задач. Пути сверяются от
// корня доски; в корп-контуре боковые директории лежат подкаталогами
// репозитория, и корень доски ищется подъёмом от файла (DK-796).
func boardOnly(root, files string) bool { return merged.BoardOnlyAt(root, files) }

// Раздел «Выкат» в файле задачи держит коммиты, которые shipctl слил под этим
// ID. До него связь задачи с её коммитами выводилась поиском ID в subject
// (codeCommits, taskCommits), и ветка, где ID в сообщения не попал, пропадала
// разом из очереди, из состава поезда и из отката. Пропадала молча: пустой
// ответ там неотличим от честного «кода нет». Запись эту связь фиксирует,
// поиск по subject остаётся для задач, слитых до неё или руками мимо shipctl.
const mergedSection = taskform.Merged

const mergeBoardPath = "docs/TASKS.md"

func taskFileRel(id string) string {
	return "docs/tasks/" + id + ".md"
}

func taskFilePath(root, id string) string {
	return filepath.Join(root, taskFileRel(id))
}

// mergedShas возвращает коммиты из раздела «Выкат» файла задачи. Нет файла
// или раздела значит «записи нет», и это не ошибка: так живут все задачи,
// слитые до появления раздела.
func mergedShas(root, id string) ([]string, error) {
	return mergedShasAt(root, "", id)
}

func mergedShasAt(root, ref, id string) ([]string, error) {
	doc, err := readTaskDocAt(root, ref, id)
	return taskform.MergedShas(doc), err
}

func latestMergedShasAt(root, ref, id string) ([]string, error) {
	doc, err := readTaskDocAt(root, ref, id)
	return taskform.LatestMergedShas(doc), err
}

func readTaskDocAt(root, ref, id string) (string, error) {
	if ref != "" {
		rel := taskFileRel(id)
		paths, err := git(root, "ls-tree", "--name-only", ref, "--", rel)
		if err != nil || paths == "" {
			return "", err
		}
		return git(root, "show", ref+":"+rel)
	}
	data, err := os.ReadFile(taskFilePath(root, id))
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(data), err
}

// smokeNote это начало строки отметки прогона smoke в разделе «Выкат». Разбор
// самой отметки живёт в форме файла задачи: по ней считает очередь выката
// shipctl и отбирает строки на закрытие taskctl.
const smokeNote = taskform.SmokeNote

// smokeDone говорит, действует ли на последний выкат отметка прогона smoke.
// Файла нет значит выкат непроверенный.
func smokeDone(root, id string) (bool, error) { return smokeDoneAt(root, "", id) }

func smokeDoneAt(root, ref, id string) (bool, error) {
	doc, err := readTaskDocAt(root, ref, id)
	if err != nil {
		return false, err
	}
	return taskform.SmokeCovers(doc), nil
}

// isSha отсеивает прозу в строке записи: коммит это семь и больше знаков
// шестнадцатеричного числа.
func isSha(s string) bool { return taskform.IsSha(s) }

// inRecord сверяет полный sha из лога с записанным сокращённым.
func inRecord(rec []string, sha string) bool {
	for _, r := range rec {
		if strings.HasPrefix(sha, r) || strings.HasPrefix(r, sha) {
			return true
		}
	}
	return false
}

func requireMergeRecordOnRetry(root, main, branch, id string) error {
	source, err := git(root, "rev-parse", branch)
	if err != nil {
		return err
	}
	entries, err := git(root, "reflog", "show", "--format=%H%x09%gs", main)
	if err != nil {
		return err
	}
	for _, entry := range strings.Split(entries, "\n") {
		merged, action, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		switch action {
		case mergeReflogAction(id, source) + ": Fast-forward":
		case "shipctl merge " + id + ": Fast-forward", "merge " + branch + ": Fast-forward":
			if merged != source {
				continue
			}
		default:
			continue
		}
		if _, err := git(root, "merge-base", "--is-ancestor", merged, main); err != nil {
			continue
		}
		recorded, err := mergedShasAt(root, main, id)
		if err != nil {
			return err
		}
		if inRecord(recorded, merged) {
			return nil
		}
		return fmt.Errorf("в %s слит кандидат %s ветки %s, а в %s нет записи этого коммита. "+
			"Ветка сохранена. Найдите прежнюю вершину %s в git reflog и сверьте диапазон до %s перед восстановлением раздела «Выкат»",
			main, merged, branch, taskFileRel(id), main, merged)
	}
	return nil
}

// mergeRecordPreflight берёт карточку из кандидата на слияние. Доска нужна
// для ссылки на новую карточку и для перевода бескодовой задачи в Check.
func mergeRecordPreflight(root, from, to, id string) (docsRange bool, err error) {
	docsRange, err = rangeDocsOnly(root, from, to)
	if err != nil {
		return false, err
	}
	card := taskFileRel(id)
	paths := []string{card}
	present, err := git(root, "ls-tree", "--name-only", to, "--", card)
	if err != nil {
		return false, err
	}
	if docsRange || present == "" {
		paths = append(paths, mergeBoardPath)
	}
	return docsRange, requireCleanPaths(root, paths...)
}

// recordMerge дописывает в карточку коммиты слитого диапазона. Для старой
// строки без карточки создание файла и ссылку коммитит taskctl file.
func recordMerge(root, id string, shas []string) (string, error) {
	if len(shas) == 0 {
		return "", nil
	}
	if _, err := os.Stat(taskFilePath(root, id)); os.IsNotExist(err) {
		msg := fmt.Sprintf("docs(tasks): %s карточка для записи слияния", id)
		out, err := exec.Command("taskctl", "-C", root, "file", id, "-m", msg, "--clean-commit").CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("создание карточки %s: %w (%s)", id, err, strings.TrimSpace(string(out)))
		}
	}
	card := taskFileRel(id)
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", err
	}
	defer func() {
		if lock != nil {
			lock.Close()
		}
	}()
	branch, err := git(root, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	base, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	before, err := drafttx.Read(taskFilePath(root, id))
	if err != nil {
		return "", err
	}
	if !before.Exists {
		return "", fmt.Errorf("карточка %s исчезла до записи слияния", card)
	}
	if err := requireCleanPaths(root, card); err != nil {
		return "", err
	}
	line := "- " + time.Now().Format("2006-01-02") + " слито: " + strings.Join(shas, ", ")
	after := before
	after.Data = []byte(appendToSection(string(before.Data), line))
	changes := []drafttx.Change{{Path: card, Before: before, After: after}}
	if err := lock.Apply(root, changes); err != nil {
		return "", err
	}
	token, err := lock.BeginPublication()
	if err != nil {
		return "", err
	}
	closeErr := lock.Close()
	lock = nil
	if closeErr != nil {
		return "", errors.Join(closeErr, drafttx.FinishPublication(root, token))
	}
	hash, err := publishMergeRecord(root, id, branch, base, changes)
	if err := errors.Join(err, drafttx.FinishPublication(root, token)); err != nil {
		return "", err
	}
	return git(root, "rev-parse", "--short", hash)
}

func publishMergeRecord(root, id, branch, base string, changes []drafttx.Change) (string, error) {
	unlock, err := publication.LockLocal(root)
	if err != nil {
		return "", err
	}
	defer unlock()
	msg := fmt.Sprintf("docs(tasks): %s коммиты слияния", id)
	return publication.CommitSnapshot(root, msg, branch, base, changes, nil)
}

// Пометки о переводе в Check после выката. Строка «выкачено» без перевода это
// код на проде без Check, и след этого состояния живёт в файле задачи: по нему
// следующий ship узнаёт хвост прошлого выката и доводит перевод (DK-781).
// Пометки идут парой, потому что задача возвращается из Check в работу и её
// файл переживает несколько кругов: судит не наличие пометки, а последняя из
// пары в разделе «Выкат».
const (
	movePendingNote = "выкачено, перевод в Check отбит: "
	moveDoneNote    = "перевод в Check доведён"
)

// recordMovePending помечает выкаченную строку, чей перевод отбили ворота.
// Причина сжимается до первой строки: отказ move приходит абзацем со
// следующим шагом, а в записи нужен повод, читаемый одной строкой.
func recordMovePending(root, id, reason string) error {
	first, _, _ := strings.Cut(strings.TrimSpace(reason), "\n")
	return appendRecord(root, id, movePendingNote+strings.TrimSpace(first))
}

// recordMoveDone гасит пометку: перевод доведён, и хвост закрыт.
func recordMoveDone(root, id string) error { return appendRecord(root, id, moveDoneNote) }

// movePending отвечает, висит ли на задаче недоведённый перевод в Check, и
// возвращает записанную причину отказа.
// Файла или раздела нет значит не висит: так живут все задачи, слитые до
// появления пометки.
func movePending(root, id string) (reason string, pending bool, err error) {
	return movePendingAt(root, "", id)
}

func movePendingAt(root, ref, id string) (reason string, pending bool, err error) {
	doc, err := readTaskDocAt(root, ref, id)
	if err != nil {
		return "", false, err
	}
	for _, ln := range taskform.SectionLines(doc, mergedSection) {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ln), "- "))
		switch {
		case strings.Contains(t, movePendingNote):
			_, tail, _ := strings.Cut(t, movePendingNote)
			reason, pending = strings.TrimSpace(tail), true
		case strings.Contains(t, moveDoneNote):
			reason, pending = "", false
		}
	}
	return reason, pending, nil
}

// appendRecord дописывает строку в раздел «Выкат» файла задачи и оставляет её
// незакоммиченной: коммит идёт общий, вместе с доской.
func appendRecord(root, id, note string) error {
	path := taskFilePath(root, id)
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		data = []byte("# " + id + "\n")
	}
	line := "- " + time.Now().Format("2006-01-02") + " " + note
	return os.WriteFile(path, []byte(appendToSection(string(data), line)), 0o644)
}

// appendToSection дописывает строку в конец раздела «Выкат», заводя сам
// раздел, если его нет: место ему выбирает форма TASKFORM.md, а не хвост
// файла, иначе «Выкат» вставал бы после «Проверки», написанной до слияния.
// Круг доработки после возврата из Check это второе слияние той же задачи, и
// его коммиты встают следующей строкой, а не затирают прежние.
func appendToSection(doc, line string) string {
	return taskform.InsertIntoSection(doc, mergedSection, line)
}

// SmokeParams это параметры отметки прогона smoke.
type SmokeParams struct {
	ID   string
	Push bool
}

// cmdSmoke отмечает прогон агентской части сценария после выката: строка
// «smoke прогнан, <дата>» в разделе «Выкат» файла задачи. Двухступенчатый
// Check (LLD DK-400, решение 7): с отметкой очередь выката свободна, а
// приёмка глазами остаётся в Check и закрытия не ждёт. У архивной задачи
// отметка закрывает пробел в истории проверки и позволяет вернуть задачу.
func cmdSmoke(root string, p SmokeParams) (string, error) {
	primary, _, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	root = primary
	if corpActive(root) {
		return "", corpRefused("smoke")
	}
	unlock, err := acquireLock(root, lockWho("smoke", p.ID))
	if err != nil {
		return "", err
	}
	defer unlock()
	main, err := preflightMain(root)
	if err != nil {
		return "", err
	}
	// Отметка ставится задаче с непроверенным выкатом, а выкат виден по тегу
	// точки выката: отставший от origin тег не находил бы выкат у задачи в
	// Check и отказывал бы «нет непроверенного выката» на ровном месте
	// (DK-1251). При недоступном origin очередь считается по локальному тегу,
	// а пометка называет причину, иначе отказ выглядел бы приговором.
	syncNote := ""
	if err := syncDeployTag(root); err != nil {
		syncNote = "тег " + deployTag + " не сверен с origin, очередь считается по локальному тегу: " + err.Error()
	}
	// Сужение до файлов задачи, как у merge (DK-720): к моменту отметки ветки
	// уже нет, файлы задачи известны по её слитым коммитам в истории main.
	taskPaths, err := taskTouchedPaths(root, main, p.ID)
	if err != nil {
		return "", err
	}
	if err := requireCleanScoped(root, taskPaths); err != nil {
		return "", err
	}
	b, err := loadBoard(root)
	if err != nil {
		return "", err
	}
	path := taskFilePath(root, p.ID)
	var data []byte
	section := b.sectOf(p.ID)
	archived := section == ""
	switch section {
	case "":
		path, data, err = archivedSmokeTarget(root, main, p.ID)
	case "check":
		data, err = checkSmokeTarget(root, main, b, p.ID, path, syncNote)
	default:
		err = noSmokeTarget(p.ID)
	}
	if err != nil {
		return "", err
	}
	line := "- " + smokeNote + ", " + time.Now().Format("2006-01-02")
	// Сессия прогонявшего едет в отметке хвостом: smoke и этап проверки
	// связываются с фактической сессией проверяющего (DK-1360), и судить
	// отметку по сессии ворота не судят, но след у неё есть. Вне харнеса хвоста
	// нет, и отметка выглядит по-старому.
	if sid := sessions.Own(); sid != "" {
		line += ", сессия " + sid
	}
	if err := os.WriteFile(path, []byte(appendToSection(string(data), line)), 0o644); err != nil {
		return "", err
	}
	subject := fmt.Sprintf("docs(tasks): %s smoke прогнан", p.ID)
	var hash string
	if archived {
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return "", relErr
		}
		hash, err = commitPaths(root, subject, []string{rel})
	} else {
		hash, err = commitBoard(root, subject, p.ID)
	}
	if err != nil {
		return "", err
	}
	msg := fmt.Sprintf("smoke за %s отмечен в разделе «Выкат», очередь выката задача больше не держит; приёмка глазами остаётся в Check, коммит %s", p.ID, hash)
	if archived {
		msg = fmt.Sprintf("smoke за %s отмечен в архиве, коммит %s; теперь задачу можно вернуть через taskctl reopen", p.ID, hash)
	}
	plan, err := resolveDeploy(root, "")
	if err != nil {
		return "", err
	}
	if p.Push || plan.autonomous {
		note, err := syncBoardPush(root, main)
		if err != nil {
			return "", fmt.Errorf("отметка поставлена (коммит %s), синхронизация доски ждёт: %w", hash, err)
		}
		msg += "\n" + note
	}
	if syncNote != "" {
		msg += "\n" + syncNote
	}
	return msg, nil
}

func noSmokeTarget(id string) error {
	return fmt.Errorf("%s не в Check и не в архиве: smoke отмечается после выката", id)
}

func checkSmokeTarget(root, main string, b *board, id, path, syncNote string) ([]byte, error) {
	done, err := smokeDone(root, id)
	if err != nil {
		return nil, err
	}
	if done {
		return nil, fmt.Errorf("smoke за %s уже отмечен, действующей на последний выкат отметки достаточно одной", id)
	}
	busy, err := checkQueue(root, main, b)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(busy, id) {
		reason := fmt.Sprintf("за %s нет непроверенного выката: очередь она не держит, и отметка ей не нужна", id)
		if syncNote != "" {
			reason += "; " + syncNote
		}
		return nil, errors.New(reason)
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		exec.Command("taskctl", "-C", root, "file", id).Run()
		data, err = os.ReadFile(path)
		if os.IsNotExist(err) {
			return []byte("# " + id + "\n"), nil
		}
	}
	return data, err
}

func archivedSmokeTarget(root, main, id string) (string, []byte, error) {
	cells, err := archivedCells(root, id)
	if err != nil {
		return "", nil, err
	}
	if cells == nil {
		return "", nil, noSmokeTarget(id)
	}
	if len(cells) < 6 || filepath.Base(id) != id {
		return "", nil, fmt.Errorf("некорректная архивная строка %s", id)
	}
	closed, err := time.Parse("2006-01-02", strings.TrimSpace(cells[4]))
	if err != nil {
		return "", nil, fmt.Errorf("дата закрытия %s: %w", id, err)
	}
	path := filepath.Join(root, "docs", "tasks", "archive", closed.Format("2006"), id+".md")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		path = taskFilePath(root, id)
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", nil, err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", nil, err
	}
	if err := requireCleanScoped(root, []string{rel, "docs/TASKS-archive.md"}); err != nil {
		return "", nil, err
	}
	doc := string(data)
	if taskform.SmokeCovers(doc) {
		return "", nil, fmt.Errorf("smoke за %s уже отмечен, действующей на последний выкат отметки достаточно одной", id)
	}
	shas := taskform.MergedShas(doc)
	if len(shas) == 0 {
		return "", nil, fmt.Errorf("в архивной карточке %s нет записи выката", id)
	}
	docsOnly, err := merged.CommitsDocsOnly(root, shas)
	if err != nil {
		return "", nil, err
	}
	if docsOnly {
		return "", nil, fmt.Errorf("последнее слияние %s не меняло код, отметка smoke не нужна", id)
	}
	ref := main
	if hasTag(root) {
		ref = deployTag
	}
	for _, sha := range shas {
		if _, err := git(root, "merge-base", "--is-ancestor", sha, ref); err != nil {
			return "", nil, fmt.Errorf("выкат коммита %s задачи %s не подтверждён по %s: %w", sha, id, ref, err)
		}
	}
	return path, data, nil
}
