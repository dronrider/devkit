package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/boardpush"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/freshtree"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/sessions"
	"github.com/dronrider/devkit/internal/stage"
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

func taskFilePath(root, id string) string {
	return filepath.Join(root, "docs", "tasks", id+".md")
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

func readTaskDocAt(root, ref, id string) (string, error) {
	if ref != "" {
		rel := "docs/tasks/" + id + ".md"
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

const (
	firstDeployNote       = "- начало первого выката "
	singleDeployNote      = "- одиночный выкат от "
	failedFirstDeployNote = "- требуется сверка первого выката "
	installedFirstNote    = "- подтверждён первый выкат "
	manualFirstNote       = "- ручной первый выкат передан в Check "
)

// recordMerge дописывает в файл задачи коммиты слитого диапазона и коммитит
// правку. Файла может не быть (однострочная задача из бэклога), тогда его
// заводит taskctl вместе со ссылкой в строке; отказ taskctl не роняет
// слияние, файл тогда пишется голым заголовком.
func recordMerge(root, id string, shas []string) (string, error) {
	return recordMergeWithBoundary(root, id, shas, "")
}

func recordMergeWithBoundary(root, id string, shas []string, boundary string) (string, error) {
	if len(shas) == 0 {
		return "", nil
	}
	path := taskFilePath(root, id)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		exec.Command("taskctl", "-C", root, "file", id).Run()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		data = []byte("# " + id + "\n")
	}
	line := "- " + time.Now().Format("2006-01-02") + " слито: " + strings.Join(shas, ", ")
	if boundary != "" {
		line += "\n" + singleDeployNote + boundary
	}
	if err := os.WriteFile(path, []byte(appendToSection(string(data), line)), 0o644); err != nil {
		return "", err
	}
	if _, err := git(root, "add", "--", "docs/TASKS.md", "docs/tasks/"+id+".md"); err != nil {
		return "", err
	}
	if _, err := git(root, "commit", "-m", fmt.Sprintf("docs(tasks): %s коммиты слияния", id),
		"--", "docs/TASKS.md", "docs/tasks/"+id+".md"); err != nil {
		return "", err
	}
	return git(root, "rev-parse", "--short", "HEAD")
}

func recordMergeRange(root, id, base, head, boundary string) (string, error) {
	shas, err := git(root, "log", base+".."+head, "--format=%h")
	if err != nil || shas == "" {
		return "", err
	}
	if boundary == "" {
		return recordMerge(root, id, strings.Split(shas, "\n"))
	}
	return recordMergeWithBoundary(root, id, strings.Split(shas, "\n"), boundary)
}

type firstDeployState struct {
	base, installed string
	active, failed  []string
}

func firstDeployOnBoard(root, main string, b *board) (state firstDeployState, err error) {
	for _, section := range []string{"in-progress", "blocked", "check"} {
		for _, row := range b.sects[section] {
			doc, err := readTaskDocAt(root, main, row.ID)
			if err != nil {
				return state, err
			}
			for _, line := range taskform.SectionLines(doc, taskform.Merged) {
				line = strings.TrimSpace(line)
				if sha, ok := strings.CutPrefix(line, installedFirstNote); ok {
					if err := checkFirstDeploySHA(root, main, row.ID, sha); err != nil {
						return state, err
					}
					if state.installed == "" {
						state.installed = sha
					} else if _, err := git(root, "merge-base", "--is-ancestor", state.installed, sha); err == nil {
						state.installed = sha
					} else if _, err := git(root, "merge-base", "--is-ancestor", sha, state.installed); err != nil {
						return state, fmt.Errorf("подтверждённые первые выкаты разошлись: %w", err)
					}
					continue
				}
				if section == "check" {
					continue
				}
				sha, ok := strings.CutPrefix(line, firstDeployNote)
				if ok {
					base, published, exact := strings.Cut(sha, " ")
					if exact {
						if err := checkFirstDeploySHA(root, main, row.ID, published); err != nil {
							return state, err
						}
					}
					sha = base
				} else {
					if start, found := strings.CutPrefix(line, singleDeployNote); found {
						sha = start
						state.active = append(state.active, row.ID)
					} else if failed, found := strings.CutPrefix(line, failedFirstDeployNote); found {
						base, installed, _ := strings.Cut(failed, " ")
						if err := checkFirstDeploySHA(root, main, row.ID, installed); err != nil {
							return state, err
						}
						sha = base
						state.failed = append(state.failed, row.ID)
					} else {
						continue
					}
				}
				if err := checkFirstDeploySHA(root, main, row.ID, sha); err != nil {
					return state, err
				}
				if state.base == "" {
					state.base = sha
				} else if state.base, err = git(root, "merge-base", state.base, sha); err != nil {
					return state, err
				}
			}
		}
	}
	return state, nil
}

func checkFirstDeploySHA(root, main, id, sha string) error {
	if (len(sha) != 40 && len(sha) != 64) || !isSha(sha) {
		return fmt.Errorf("%s: некорректная граница первого выката", id)
	}
	if _, err := git(root, "merge-base", "--is-ancestor", sha, main); err != nil {
		return fmt.Errorf("%s: граница первого выката вне истории main: %w", id, err)
	}
	return nil
}

func firstDeployHandoff(base, published string) string {
	handoff := firstDeployNote + base + " " + published
	return handoff
}

func failedFirstDeployOutcome(result firstDeployResult) string {
	outcome := failedFirstDeployNote + result.Base + " " + result.SHA
	return outcome
}

// Use the latest record because a task card can span several deployments.
func firstDeployRecordAt(root, ref, id string) (string, error) {
	doc, err := readTaskDocAt(root, ref, id)
	var record string
	for _, line := range taskform.SectionLines(doc, taskform.Merged) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, singleDeployNote) || strings.HasPrefix(line, firstDeployNote) ||
			strings.HasPrefix(line, failedFirstDeployNote) || strings.HasPrefix(line, installedFirstNote) ||
			strings.HasPrefix(line, manualFirstNote) {
			record = line
		}
	}
	return record, err
}

func firstDeployClaim(root, published, id string) (string, error) {
	if err := checkFirstDeploySHA(root, published, id, published); err != nil {
		return "", err
	}
	claim, err := firstDeployRecordAt(root, published, id)
	if err != nil {
		return "", err
	}
	base, ok := strings.CutPrefix(claim, singleDeployNote)
	if !ok {
		return "", fmt.Errorf("%s: в опубликованном снимке нет начала одиночного выката", id)
	}
	if err := checkFirstDeploySHA(root, published, id, base); err != nil {
		return "", err
	}
	parentClaim, err := firstDeployRecordAt(root, published+"^", id)
	if err != nil {
		return "", err
	}
	if parentClaim == claim {
		return "", fmt.Errorf("%s: подготовленный SHA не записал начало одиночного выката", id)
	}
	return claim, nil
}

func remoteFirstDeploy(root, main, id, published string) (string, string, error) {
	if _, err := git(root, "fetch", "origin", main); err != nil {
		return "", "", err
	}
	tip, err := git(root, "rev-parse", "refs/remotes/origin/"+main)
	if err != nil {
		return "", "", err
	}
	if _, err := git(root, "merge-base", "--is-ancestor", published, tip); err != nil {
		return "", "", fmt.Errorf("origin/%s сменил историю первого слияния: %w", main, err)
	}
	record, err := firstDeployRecordAt(root, tip, id)
	return tip, record, err
}

func confirmFirstDeployState(root, main, id, published, expected string) error {
	_, actual, err := remoteFirstDeploy(root, main, id, published)
	if err != nil {
		return err
	}
	return compareFirstDeployRecord(id, actual, expected)
}

func compareFirstDeployRecord(id, actual, expected string) error {
	if actual != expected {
		return fmt.Errorf("%s: запись первого выката в origin не совпадает: ожидалось %q, найдено %q", id, expected, actual)
	}
	return nil
}

func editFirstDeploy(root, id, expected, replacement string) (bool, error) {
	path := taskFilePath(root, id)
	doc, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, line := range taskform.SectionLines(string(doc), taskform.Merged) {
		if strings.TrimSpace(line) == expected {
			body := strings.Replace(string(doc), line+"\n", replacement, 1)
			return true, os.WriteFile(path, []byte(body), 0644)
		}
	}
	return false, nil
}

// resumeFirstDeployment publishes evidence that the first deploy command
// returned. No installation command is run while this result is pending.
func resumeFirstDeployment(root string, p ShipParams, result firstDeployResult) (string, error) {
	confirming := p.ResolveFirst != "" || p.Outcome != ""
	if result.Outcome == "prepared" && confirming {
		return "", fmt.Errorf("первый выкат %s не запускался, продолжите передачу обычным ship", result.Task)
	}
	if result.Outcome == "installing" && !confirming {
		return drainOr(p.Drain, fmt.Errorf("исход первого выката %s не записан; после сверки запустите shipctl ship --resolve-first %s --outcome installed или not-installed", result.Task, result.Task))
	}
	if confirming && (p.ResolveFirst != result.Task || (p.Outcome != "installed" && p.Outcome != "not-installed") ||
		(p.Outcome != result.Outcome && result.Outcome != "installing" && result.Outcome != "unknown") ||
		p.Deploy != "" || p.Drain) {
		return "", fmt.Errorf("подтвердите сверенный исход %s через --resolve-first и --outcome, без --deploy и --drain", result.Task)
	}
	plan, err := resolveDeploy(root, p.Deploy)
	if err != nil {
		return "", err
	}
	if !p.Push && !plan.autonomous {
		return drainOr(p.Drain, fmt.Errorf("публикация первого выката %s ждёт --push или autonomous=true", result.Task))
	}
	main, err := preflightMain(root)
	if err != nil {
		return "", err
	}
	current, err := git(root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || current != "refs/heads/"+main {
		return "", fmt.Errorf("результат первого выката нужно опубликовать из ветки %s", main)
	}
	if result.Outcome == "prepared" {
		return resumePreparedFirstDeployment(root, main, result)
	}
	for _, sha := range []string{result.Base, result.SHA} {
		if err := checkFirstDeploySHA(root, main, result.Task, sha); err != nil {
			return "", err
		}
	}
	claim, err := firstDeployClaim(root, result.SHA, result.Task)
	if err != nil {
		return "", err
	}
	if claim != singleDeployNote+result.Base {
		return "", fmt.Errorf("%s: граница в журнале не соответствует SHA первого выката", result.Task)
	}
	if confirming && p.Outcome != result.Outcome {
		result.Outcome = p.Outcome
		if err := saveFirstDeployResult(root, result); err != nil {
			return "", fmt.Errorf("сверенный исход первого выката не сохранён: %w", err)
		}
	}
	local, err := firstDeployRecordAt(root, main, result.Task)
	if err != nil {
		return "", err
	}
	var resultNote, previous string
	switch result.Outcome {
	case "installed":
		resultNote = installedFirstNote + result.SHA
		previous = failedFirstDeployOutcome(result)
	case "not-installed":
		resultNote = firstDeployHandoff(result.Base, result.SHA)
		previous = failedFirstDeployOutcome(result)
	case "unknown":
		resultNote = failedFirstDeployOutcome(result)
	}
	if result.Decision {
		err = publishFirstDeployDecision(root, main, &result, claim, previous, resultNote)
	} else if result.Outcome != "unknown" && local == resultNote {
		// Replay a locally committed result together with its Check move.
		tip, actual, readErr := remoteFirstDeploy(root, main, result.Task, result.SHA)
		if readErr != nil {
			return "", readErr
		}
		switch actual {
		case claim, previous:
			_, err = boardpush.Push(root)
		case resultNote:
			// A peer can have committed the same decision while this clone
			// had a private copy. Reconcile that diverged board without
			// issuing another decision.
			head, headErr := git(root, "rev-parse", main)
			if headErr != nil {
				return "", headErr
			}
			common, baseErr := git(root, "merge-base", head, tip)
			if baseErr != nil {
				return "", baseErr
			}
			if common != head && common != tip {
				_, err = boardpush.Push(root)
			}
		default:
			err = compareFirstDeployRecord(result.Task, actual, resultNote)
		}
		if err == nil {
			err = confirmFirstDeployState(root, main, result.Task, result.SHA, resultNote)
		}
	} else {
		replacement := resultNote
		if result.Outcome == "installed" {
			replacement += "\n- " + movePendingNote + "первый выкат завершён, публикация прервалась"
		}
		err = publishFirstDeployState(root, main, result.Task, result.SHA, replacement, previous)
	}
	if err != nil {
		return "", fmt.Errorf("результат первого выката %s сохранён, публикация остановилась: %w", result.Task, err)
	}
	if result.Outcome == "installed" {
		if err := finishSingleDeploy(root, result.SHA, true); err != nil {
			return "", fmt.Errorf("установка %s подтверждена, точка выката не опубликована: %w", result.Task, err)
		}
	}
	if err := prepareMergeMain(root, main, true); err != nil {
		return "", fmt.Errorf("результат %s опубликован, локальный main ждёт синхронизации: %w", result.Task, err)
	}
	if err := confirmFirstDeployState(root, main, result.Task, result.SHA, resultNote); err != nil {
		return "", err
	}
	if result.Decision && result.Outcome == "installed" && result.Commit != nil {
		if err := acknowledgeFirstDeployStages(root, main, result); err != nil {
			return "", err
		}
	}
	if err := clearFirstDeployResult(root); err != nil {
		return "", fmt.Errorf("результат %s опубликован, журнал первого выката не снят: %w", result.Task, err)
	}
	message := fmt.Sprintf("%s: результат первого выката опубликован", result.Task)
	if result.Decision && result.Outcome == "installed" {
		stageOpen(root, result.Task, stage.WaitHuman, "проверка после выката")
		message += notifyWithReason(root, result.Task, "task_check",
			fmt.Sprintf("%s: %s в Check", filepath.Base(root), result.Task), "сверка первого выката")
	}
	return message, nil
}

// The prepared step precedes the push and the command. Confirm the exact
// claim before replacing it, even when the owner has yet to fast-forward.
func resumePreparedFirstDeployment(root, main string, result firstDeployResult) (string, error) {
	if err := checkFirstDeploySHA(root, result.SHA, result.Task, result.SHA); err != nil {
		return "", err
	}
	if err := checkFirstDeploySHA(root, result.SHA, result.Task, result.Base); err != nil {
		return "", err
	}
	claim, err := firstDeployClaim(root, result.SHA, result.Task)
	if err != nil {
		return "", fmt.Errorf("%s: задача и граница в журнале не соответствуют подготовленному SHA: %w", result.Task, err)
	}
	if claim != singleDeployNote+result.Base {
		return "", fmt.Errorf("%s: задача и граница в журнале не соответствуют подготовленному SHA", result.Task)
	}
	if _, err := git(root, "fetch", "origin", main); err != nil {
		return "", err
	}
	common, err := git(root, "merge-base", "refs/remotes/origin/"+main, result.SHA)
	if err != nil {
		return "", err
	}
	if common != result.SHA {
		if err := clearFirstDeployResult(root); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s: подготовленный выкат не публиковался, ветка может ждать слияния", result.Task), nil
	}
	expected := firstDeployHandoff(result.Base, result.SHA)
	message := "установка не запускалась, первый выкат передан в поезд"
	manual := manualFirstNote + result.SHA
	local, err := firstDeployRecordAt(root, main, result.Task)
	if err != nil {
		return "", err
	}
	_, actual, err := remoteFirstDeploy(root, main, result.Task, result.SHA)
	if err != nil {
		return "", err
	}
	if actual == manual || local == manual {
		expected = manual
		message = "передача ручного выката в Check подтверждена"
		if actual == claim {
			if _, err := boardpush.Push(root); err != nil {
				return "", err
			}
			if err := confirmFirstDeployState(root, main, result.Task, result.SHA, expected); err != nil {
				return "", err
			}
		} else if err := compareFirstDeployRecord(result.Task, actual, expected); err != nil {
			return "", err
		}
		if err := finishSingleDeploy(root, result.SHA, true); err != nil {
			return "", err
		}
	} else if err := publishFirstDeployState(root, main, result.Task, result.SHA, expected, ""); err != nil {
		return "", fmt.Errorf("%s: установка не запускалась, передача в поезд ждёт публикации: %w", result.Task, err)
	}
	if err := prepareMergeMain(root, main, true); err != nil {
		return "", fmt.Errorf("%s: локальный main после публикации ждёт синхронизации: %w", result.Task, err)
	}
	if err := confirmFirstDeployState(root, main, result.Task, result.SHA, expected); err != nil {
		return "", err
	}
	if err := clearFirstDeployResult(root); err != nil {
		return "", fmt.Errorf("%s: журнал первого выката не снят: %w", result.Task, err)
	}
	return fmt.Sprintf("%s: %s", result.Task, message), nil
}

// resolveFirstDeployment records an observed result without running a deploy.
// cmdShip holds the regular conveyor lock while the result is committed.
func resolveFirstDeployment(root string, p ShipParams) (string, error) {
	if !touchIDRe.MatchString(p.ResolveFirst) || (p.Outcome != "installed" && p.Outcome != "not-installed") ||
		p.Deploy != "" || p.Drain {
		return "", fmt.Errorf("нужны --resolve-first ID и --outcome installed или not-installed, без --deploy и --drain")
	}
	main, err := preflightMain(root)
	if err != nil {
		return "", err
	}
	branch, err := git(root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || branch != "refs/heads/"+main {
		return "", fmt.Errorf("сверку первого выката нужно записать из ветки %s", main)
	}
	if err := prepareMergeMain(root, main, true); err != nil {
		return "", err
	}
	id := p.ResolveFirst
	record, err := firstDeployRecordAt(root, main, id)
	if err != nil {
		return "", err
	}
	value, failed := strings.CutPrefix(record, failedFirstDeployNote)
	if !failed {
		return "", fmt.Errorf("%s не ждёт сверки исхода первого выката", id)
	}
	base, installed, _ := strings.Cut(value, " ")
	for _, sha := range []string{base, installed} {
		if err := checkFirstDeploySHA(root, main, id, sha); err != nil {
			return "", err
		}
	}
	plan, err := resolveDeploy(root, "")
	if err != nil {
		return "", err
	}
	doPush := p.Push || plan.autonomous
	if !doPush {
		return "", fmt.Errorf("публикация сверенного исхода %s ждёт --push или autonomous=true", id)
	}
	decision := firstDeployResult{Task: id, Base: base, SHA: installed, Outcome: p.Outcome, Decision: true}
	paths := firstDeployDecisionPaths(decision)
	if err := requireCleanScoped(root, paths); err != nil {
		return "", err
	}
	claim, err := firstDeployClaim(root, installed, id)
	if err != nil {
		return "", err
	}
	if claim != singleDeployNote+base {
		return "", fmt.Errorf("%s: граница сверки не соответствует SHA первого выката", id)
	}
	if err := confirmFirstDeployState(root, main, id, installed, record); err != nil {
		return "", err
	}
	if err := saveFirstDeployResult(root, decision); err != nil {
		return "", fmt.Errorf("сверенный исход первого выката не сохранён: %w", err)
	}
	return resumeFirstDeployment(root, p, decision)
}

func firstDeployDecisionPaths(result firstDeployResult) []string {
	paths := []string{"docs/tasks/" + result.Task + ".md"}
	if result.Outcome == "installed" {
		paths = append(paths, "docs/TASKS.md")
	}
	return paths
}

// A resolution is committed and pushed from an isolated Git index. A board
// move in the live checkout cannot become part of this commit during a hook
// or while Git is reading the staged tree.
func publishFirstDeployDecision(root, main string, result *firstDeployResult, claim, previous, receipt string) error {
	limit, err := gitrun.Timeout()
	if err != nil {
		return err
	}
	branch := "refs/heads/" + main
	var denied error
	for i := 0; i < 3; i++ {
		tip, actual, err := remoteFirstDeploy(root, main, result.Task, result.SHA)
		if err != nil {
			return err
		}
		if actual == receipt {
			if result.Outcome != "installed" {
				return nil
			}
			b, err := loadBoardRef(root, tip)
			if err != nil {
				return err
			}
			if b.sectOf(result.Task) == "check" {
				return nil
			}
		} else if actual != claim && actual != previous {
			return compareFirstDeployRecord(result.Task, actual, receipt)
		}
		paths := firstDeployDecisionPaths(*result)
		if err := requireCleanScoped(root, paths); err != nil {
			return err
		}
		current, err := firstDeployStagesCurrent(root, *result)
		if err != nil {
			return err
		}
		if result.Commit == nil || result.Commit.Parent != tip || !current {
			pending, err := prepareFirstDeployDecision(root, tip, *result, actual, receipt)
			if err != nil {
				return err
			}
			result.Commit = pending
			if err := saveFirstDeployResult(root, *result); err != nil {
				return fmt.Errorf("подготовленные правки сверки не сохранены: %w", err)
			}
		}

		tree, _, cleanup, err := freshtree.Make(root, tip, freshtree.MergePrefix)
		if err != nil {
			return err
		}
		candidate, err := commitFirstDeployDecision(tree, *result, paths)
		if err != nil {
			cleanup()
			return err
		}
		current, err = firstDeployStagesCurrent(root, *result)
		if err != nil || !current {
			cleanup()
			if err != nil {
				return err
			}
			denied = fmt.Errorf("этапы %s изменились до публикации", result.Task)
			continue
		}
		if len(result.Commit.Stages) != 0 {
			result.Commit.SHA = candidate
			if err := saveFirstDeployResult(root, *result); err != nil {
				cleanup()
				return fmt.Errorf("коммит этапов сверки не записан до публикации: %w", err)
			}
		}
		out, err := gitrun.RunRawEnv(tree, []string{"push", "--porcelain", "origin", candidate + ":" + branch}, []string{"LC_ALL=C"}, limit)
		cleanup()
		if err == nil {
			return nil
		}
		if !boardpush.RemoteAdvanced(out, branch, err) {
			return err
		}
		denied = err
	}
	return fmt.Errorf("повторы публикации сверки %s исчерпаны: %w", result.Task, denied)
}

func firstDeployStagesCurrent(root string, result firstDeployResult) (bool, error) {
	if result.Commit == nil || len(result.Commit.Stages) == 0 {
		return true, nil
	}
	current, err := stage.Snapshot(stage.Home(), stage.MainRoot(root), result.Task)
	if err != nil {
		return false, err
	}
	prefix := stage.HasPrefix(current, result.Commit.Stages)
	return prefix, nil
}

// Run the regular taskctl gates in an independent checkout and retain the
// resulting file images before applying them to the candidate Git index.
func prepareFirstDeployDecision(root, parent string, result firstDeployResult, previous, receipt string) (*firstDeployCommit, error) {
	paths := firstDeployDecisionPaths(result)
	dir, err := os.MkdirTemp("", "shipctl-first-decision-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	tree := filepath.Join(dir, "tree")
	if _, err := git(root, "clone", "--quiet", "--shared", "--no-checkout", "--", root, tree); err != nil {
		return nil, err
	}
	if _, err := git(tree, "-c", "core.hooksPath="+os.DevNull, "checkout", "--quiet", "--detach", parent); err != nil {
		return nil, err
	}
	pending := &firstDeployCommit{Parent: parent}
	for _, path := range paths {
		before, err := drafttx.Read(filepath.Join(tree, path))
		if err != nil {
			return nil, err
		}
		pending.Changes = append(pending.Changes, drafttx.Change{Path: path, Before: before})
	}
	if result.Outcome == "installed" {
		if err := prepareFirstDeployCheck(root, tree, filepath.Join(dir, "home"), result.Task, pending); err != nil {
			return nil, err
		}
	}
	changed, err := editFirstDeploy(tree, result.Task, previous, receipt+"\n")
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, fmt.Errorf("%s: запись о сверке первого выката изменилась", result.Task)
	}
	for i, path := range paths {
		after, err := drafttx.Read(filepath.Join(tree, path))
		if err != nil {
			return nil, err
		}
		pending.Changes[i].After = after
	}
	return pending, nil
}

func prepareFirstDeployCheck(root, tree, stagingHome, id string, pending *firstDeployCommit) error {
	if err := taskMoveGate(root, id); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := os.Mkdir(stagingHome, 0700); err != nil {
		return err
	}
	cmd := exec.Command("taskctl", "-C", tree, "move", id, "check")
	cmd.Env = append(freshtree.Env(home, stagingHome, ""), "DEVKIT_NOTIFY_OFF=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: подготовка Check остановилась: %w (%s)", id, err, strings.TrimSpace(string(out)))
	}

	stages, err := stage.Snapshot(home, stage.MainRoot(root), id)
	if err != nil {
		return err
	}
	if len(stages) == 0 {
		return nil
	}
	pending.Stages = stages
	path := taskFilePath(tree, id)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	doc := stage.InsertIntoSection(string(data), taskform.Stages, stage.Lines(stages, time.Now())...)
	return os.WriteFile(path, []byte(doc), 0644)
}

// The card renders times and notes for people. The commit marker identifies
// the full package, including Work, which the rendered lines omit.
const firstDeployStagesMarker = " [Devkit-First-Deploy-Stages="

func firstDeployStageMarker(digest string) string {
	marker := firstDeployStagesMarker + digest + "]"
	return marker
}

func firstDeployStageDigest(stages []stage.Stage) (string, error) {
	data, err := json.Marshal(stages)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func checkFirstDeployStageMarker(root, sha, digest string) error {
	message, err := git(root, "show", "-s", "--format=%B", sha)
	if err != nil {
		return err
	}
	marker := firstDeployStageMarker(digest)
	if strings.Contains(message, "\n") || !strings.HasSuffix(message, marker) {
		return fmt.Errorf("%s: отпечаток этапов в коммите сверки не совпадает с журналом", sha)
	}
	return nil
}

func acknowledgeFirstDeployStages(root, main string, result firstDeployResult) error {
	commit := result.Commit
	if len(commit.Stages) == 0 || commit.SHA == "" {
		return nil
	}
	digest, err := firstDeployStageDigest(commit.Stages)
	if err != nil {
		return err
	}
	// Start with the fetched history. A rejected candidate may have been
	// collected locally, while a published candidate is reachable here.
	history := result.SHA + "..refs/remotes/origin/" + main
	published, err := git(root, "log", "--format=%H", "--fixed-strings",
		"--grep="+firstDeployStageMarker(digest), history, "--")
	if err != nil {
		return err
	}
	if !slices.Contains(strings.Fields(published), commit.SHA) {
		return nil // A different clone published its own decision.
	}
	if err := checkFirstDeployStageMarker(root, commit.SHA, digest); err != nil {
		return err
	}
	return stage.Acknowledge(stage.Home(), stage.MainRoot(root), result.Task, commit.Stages)
}

func commitFirstDeployDecision(tree string, result firstDeployResult, paths []string) (string, error) {
	pending := result.Commit
	if len(pending.Changes) != len(paths) {
		return "", fmt.Errorf("%s: неполная запись подготовленной сверки", result.Task)
	}
	for i, path := range paths {
		change := pending.Changes[i]
		if change.Path != path || !change.Before.Exists || !change.After.Exists {
			return "", fmt.Errorf("%s: в журнале неверный путь сверки %s", result.Task, path)
		}
		file := filepath.Join(tree, path)
		before, err := drafttx.Read(file)
		if err != nil {
			return "", err
		}
		if !before.Exists || before.Mode != change.Before.Mode || !bytes.Equal(before.Data, change.Before.Data) {
			return "", fmt.Errorf("%s: подготовленная база %s изменилась", result.Task, path)
		}
		if err := os.WriteFile(file, change.After.Data, os.FileMode(change.After.Mode)); err != nil {
			return "", err
		}
	}
	if _, err := git(tree, append([]string{"add", "--"}, paths...)...); err != nil {
		return "", err
	}
	expected, err := git(tree, "write-tree")
	if err != nil {
		return "", err
	}
	message := fmt.Sprintf("docs(tasks): %s исход первого выката подтверждён", result.Task)
	var digest string
	if len(pending.Stages) != 0 {
		digest, err = firstDeployStageDigest(pending.Stages)
		if err != nil {
			return "", err
		}
		message += firstDeployStageMarker(digest)
	}
	if _, err := git(tree, "commit", "-m", message); err != nil {
		return "", fmt.Errorf("%s: подготовленная сверка сохранена, коммит остановился: %w", result.Task, err)
	}
	sha, err := git(tree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	actual, err := git(tree, "rev-parse", sha+"^{tree}")
	if err != nil {
		return "", err
	}
	if actual != expected {
		return "", fmt.Errorf("%s: коммит изменил подготовленный снимок, публикация остановилась", result.Task)
	}
	if digest != "" {
		if err := checkFirstDeployStageMarker(tree, sha, digest); err != nil {
			return "", err
		}
	}
	return sha, nil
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
	plan, err := resolveDeploy(root, "")
	if err != nil {
		return "", err
	}
	var tail string
	if p.Push || plan.autonomous {
		tail, err = boardpush.Push(root)
		if err != nil {
			return "", fmt.Errorf("отметка поставлена (коммит %s), публикация доски остановилась: %w", hash, err)
		}
		if tail != "" {
			hash, err = git(root, "log", "-1", "--format=%h", "--fixed-strings", "--grep="+subject)
			if err != nil {
				return "", err
			}
		} else {
			tail = ", доска запушена"
		}
	}
	msg := fmt.Sprintf("smoke за %s отмечен в разделе «Выкат», очередь выката задача больше не держит; приёмка глазами остаётся в Check, коммит %s", p.ID, hash)
	if archived {
		msg = fmt.Sprintf("smoke за %s отмечен в архиве, коммит %s; теперь задачу можно вернуть через taskctl reopen", p.ID, hash)
	}
	msg += tail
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
