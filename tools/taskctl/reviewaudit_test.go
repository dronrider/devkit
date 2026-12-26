package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/taskstate"
)

func TestReviewAuditTemplateShowsTypedEvidence(t *testing.T) {
	body, err := cmdReviewAuditTemplate(".", "ARCH-016", "", "export.go:9", "checked", "")
	if err != nil {
		t.Fatal(err)
	}
	var entries []reviewaudit.Evidence
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Check != "with_consumer" || entries[1].Check != "without_consumer" ||
		entries[1].ReadScenario == nil || entries[1].ReadScenario.CallAt != "export.go:9" {
		t.Fatalf("неверные заготовки чтения: %s", body)
	}
	body, err = cmdReviewAuditTemplate(".", "STYLE-001", "result", "export.go:9", "violated", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ResultEvidence == nil || entries[0].ResultEvidence.Word == nil || entries[0].ObjectComparison == nil {
		t.Fatalf("неверная заготовка имени: %s", body)
	}
	body, err = cmdReviewAuditTemplate(".", "STYLE-001", "result", "export.go:9", "checked", "flow")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ObjectComparison == nil || entries[0].ObjectComparison.EquivalentFlow == nil {
		t.Fatalf("нет заготовки для цепочки результата: %s", body)
	}
	body, err = cmdReviewAuditTemplate(".", "STYLE-001", "result", "export.go:9", "pending", "contract")
	if err != nil {
		t.Fatal(err)
	}
	entries = nil
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Kind != "contract" || len(entries[0].Facts["question"]) != 1 {
		t.Fatalf("нет заготовки для открытого вопроса об имени: %s", body)
	}
	body, err = cmdReviewAuditTemplate(".", "ARCH-019", "proposed_binding", "запрос", "checked", "collection")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].SQLProposal == nil || entries[0].SQLProposal.ProbeFile == "" {
		t.Fatalf("в заготовке запроса нет файла пробы: %s", body)
	}
	body, err = cmdReviewAuditTemplate(".", "ARCH-019", "parameters", "query.sql:1", "violated", "collection")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	filters := entries[0].Facts["filter"]
	if len(filters) != 1 || filters[0].SQLLiteral == nil || filters[0].SQLLiteral.Source != "constant" ||
		filters[0].Quote == "" || filters[0].Parameter == "" {
		t.Fatalf("в заготовке запроса нет доказательства для литерала: %s", body)
	}
	body, err = cmdReviewAuditTemplate(".", "ARCH-018", "", "repo.go:9", "checked", "loop")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || entries[0].QueryCalls == nil || entries[0].QueryCalls.Probe == nil ||
		entries[0].QueryCalls.Probe.File == "" || entries[1].QueryInputs == nil || entries[1].QueryInputs.TwoScenario == nil {
		t.Fatalf("в заготовке цикла нет файла замера или штатного входа: %s", body)
	}
	if _, err := cmdReviewAuditTemplate(".", "ARCH-016", "unknown", "", "checked", ""); err == nil {
		t.Fatal("неизвестная подпроверка принята")
	}
}

func TestReviewAuditTemplateKeepsCompleteName(t *testing.T) {
	body, err := cmdReviewAuditTemplate(".", "STYLE-001", "writes", "export.go:9#Service.exportSingleToken", "checked", "cli")
	if err != nil {
		t.Fatal(err)
	}
	var entries []reviewaudit.Evidence
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	pair := entries[0].ObjectComparison
	if strings.Join(pair.Expected, " ") != "Single Token" || len(pair.Proof.Words) != 2 || *entries[0].WriteEvidence.Word != "Token" {
		t.Fatalf("потеряны слова исходного имени: %s", body)
	}
}

func TestReviewAuditTemplateShowsAllCommentFragments(t *testing.T) {
	root := t.TempDir()
	gitOut(t, root, "init", "-q")
	file := filepath.Join(root, "export.go")
	body := "package sample\n\n// Сохраняет SQL NULL. Общий конвертер\n// сохраняет прежнее поведение.\nfunc export() {}\n"
	if err := os.WriteFile(file, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := cmdReviewAuditTemplate(root, "STYLE-015", "", "export.go:3", "pending", "")
	if err != nil {
		t.Fatal(err)
	}
	var entries []reviewaudit.Evidence
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatal(err)
	}
	claims := entries[0].Facts["claim"]
	if len(claims) != 2 || claims[0].Quote != "Сохраняет SQL NULL." ||
		claims[1].Quote != "Общий конвертер сохраняет прежнее поведение." {
		t.Fatalf("в заготовке нужны оба фрагмента: %s", out)
	}
}

func TestReviewAuditTemplateShowsCLICountAndExitCode(t *testing.T) {
	body, err := cmdReviewAuditTemplate(".", "STYLE-001", "writes", "export.go:9", "checked", "cli")
	if err != nil {
		t.Fatal(err)
	}
	var entries []reviewaudit.Evidence
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ObjectComparison == nil || entries[0].ObjectComparison.Proof == nil {
		t.Fatalf("отсутствует заготовка CLI: %s", body)
	}
	cli := entries[0].ObjectComparison.Proof.CLI
	if cli == nil || cli.CountAt == "" || cli.Count == "" || cli.SuccessCodeAt == "" {
		t.Fatalf("в заготовке CLI отсутствуют проверки количества или кода завершения: %s", body)
	}
}

// Existing workflow tests supply an assessed report; gate failures below call
// production commands directly so this fixture cannot mask a missing gate.
func completeReviewAudit(t *testing.T, root, id string) string {
	t.Helper()
	dk := t.TempDir()
	t.Setenv("DEVKIT_HOME", dk)
	for p, body := range map[string]string{taskhead.TaskRunRel: "marker", "RULES.architecture.md": "- **ARCH-001.** Сохраняется инвариант.\n", "RULES.style.md": "- **STYLE-001.** Имя соответствует смыслу.\n", "RULES.md": "## Тесты обязательны\n\n- **TEST-001.** Проверяется результат.\n"} {
		full := filepath.Join(dk, p)
		if e := os.MkdirAll(filepath.Dir(full), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(full, []byte(body), 0644); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := headSha(root); e != nil {
		gitSetup(t, root)
	}
	path, e := reviewAuditPath(root, id)
	if e != nil {
		t.Fatal(e)
	}
	_, stat := os.Stat(path)
	if _, e = reviewaudit.Create(root, path, id, "HEAD", stat == nil); e != nil {
		t.Fatal(e)
	}
	fillReviewAudit(t, path)
	return path
}
func fillReviewAudit(t *testing.T, path string) {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var r reviewaudit.Report
	if e = json.Unmarshal(b, &r); e != nil {
		t.Fatal(e)
	}
	r.Architecture = reviewaudit.Architecture{Goal: "результат", Decision: "один владелец", Boundaries: "граница хранения", Alternative: "дубликат отклонён", Justification: "сохраняется инвариант", Result: "checked", Evidence: []string{"code.txt:1 операция"}}
	for i := range r.Rules {
		r.Rules[i].Applicability = "applicable"
		r.Rules[i].Result = "checked"
		r.Rules[i].Reason = "Относится к операции"
		evidence := reviewaudit.Evidence{Object: "операция", Location: "code.txt:1", Observation: "состояние сохраняется"}
		if r.Rules[i].ID == "common-style:STYLE-001" {
			r.Rules[i].Applicability = "not_applicable"
			r.Rules[i].Reason = "Фикстура конвейера не меняет имён или обязанностей символов"
			continue
		}
		r.Rules[i].Evidence = []reviewaudit.Evidence{evidence}
	}
	b, e = json.MarshalIndent(r, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, b, 0644); e != nil {
		t.Fatal(e)
	}
}

func cleanWithAudit(t *testing.T, root, id, note string, newRound bool, c CommitOpts) (string, error) {
	t.Helper()
	completeReviewAudit(t, root, id)
	return cmdReviewClean(root, id, note, newRound, c)
}

func TestReviewAuditRequiredForClean(t *testing.T) {
	for _, board := range []bool{true, false} {
		name := "notes"
		if board {
			name = "board"
		}
		t.Run(name, func(t *testing.T) {
			root := noteRepo(t)
			id := "MR-42"
			if board {
				root = setup(t)
				gitSetup(t, root)
				id = "XR-005"
			}
			clean := func() error {
				var e error
				if board {
					_, e = cmdReviewClean(root, id, "", false, CommitOpts{})
				} else {
					_, e = cmdNoteClean(root, id, "", CommitOpts{})
				}
				return e
			}
			if e := clean(); e == nil || !strings.Contains(e.Error(), "отчёт") {
				t.Fatalf("missing report accepted: %v", e)
			}
			path := completeReviewAudit(t, root, id)
			b, _ := os.ReadFile(path)
			var r reviewaudit.Report
			json.Unmarshal(b, &r)
			r.Rules = r.Rules[1:]
			b, _ = json.Marshal(r)
			os.WriteFile(path, b, 0644)
			if e := clean(); e == nil {
				t.Fatal("incomplete report accepted")
			}
			completeReviewAudit(t, root, id)
			if e := clean(); e != nil {
				t.Fatalf("complete report rejected: %v", e)
			}
		})
	}
}

func TestReviewResumeUsesCurrentAuditAndStopsAtBudget(t *testing.T) {
	root := setup(t)
	const id = "XR-005"
	gitSetup(t, root)
	path := completeReviewAudit(t, root, id)
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var report reviewaudit.Report
	if err := json.Unmarshal(full, &report); err != nil {
		t.Fatal(err)
	}
	report.Architecture.Result = "pending"
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkReviewAudit(root, root, id); err == nil || !strings.Contains(err.Error(), "архитектурная оценка не завершена") {
		t.Fatalf("фикстура пропуска: %v", err)
	}
	var attempts taskstate.ReviewRecovery
	first, err := resumeAudit(root, root, id, "", &attempts)
	if err != nil || first.Stop || !strings.Contains(first.Order, "архитектурная оценка не завершена") {
		t.Fatalf("пропуск не передан ревьюверу: %+v, %v", first, err)
	}
	gitOut(t, root, "commit", "--allow-empty", "-m", "новый HEAD без изменения кода")
	for range 2 {
		next, err := resumeAudit(root, root, id, "", &attempts)
		if err != nil || next.Stop || !strings.Contains(next.Order, "другому ревьюверу") {
			t.Fatalf("неподвижный аудит не передан с диагностикой: %+v, %v", next, err)
		}
	}
	last, err := resumeAudit(root, root, id, "", &attempts)
	if err != nil || !last.Stop || !strings.Contains(last.Order, "архитектурная оценка не завершена") {
		t.Fatalf("исчерпание попыток: %+v, %v", last, err)
	}
	if err := os.WriteFile(path, full, 0600); err != nil {
		t.Fatal(err)
	}
	finished, err := resumeAudit(root, root, id, "", &attempts)
	if err != nil || finished.Stop || finished.Order != "" {
		t.Fatalf("полный аудит не продолжил задачу: %+v, %v", finished, err)
	}
}

func TestReviewResumeRoutesRequiredObservationOnce(t *testing.T) {
	testReviewResumePublication(t, false)
}

func TestReviewResumeKeepsIndependentLocalGoalDuringObservation(t *testing.T) {
	testReviewResumePublication(t, true)
}

func testReviewResumePublication(t *testing.T, withLocal bool) {
	t.Helper()
	root := setup(t)
	const id = "XR-005"
	gitSetup(t, root)
	path := completeReviewAudit(t, root, id)
	source := `package sample
import "os"
func writePath(temp, path string) {
	if os.Link(temp, path) != nil {
		panic("publication failed")
	}
}
`
	if withLocal {
		source = strings.Replace(source, `if os.Link(temp, path) != nil {
		panic("publication failed")`, `if err := os.Link(temp, path); err != nil {
		panic(err)`, 1)
	}
	gitCommitFiles(t, root, "публикация", map[string]string{"publication.go": source})
	if _, err := reviewaudit.Create(root, path, id, "HEAD^", true); err != nil {
		t.Fatal(err)
	}
	fillReviewAudit(t, path)
	var report reviewaudit.Report
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	const at = "publication.go:4"
	var object string
	for i := range report.Rules {
		rule := &report.Rules[i]
		if rule.ID != "common-style:STYLE-001" {
			continue
		}
		target := rule.Targets[0]
		object = target.Object
		word := "Path"
		rule.Applicability, rule.Result = "applicable", "pending"
		rule.Evidence = []reviewaudit.Evidence{
			{Object: object, Check: "meaning", Result: "checked", Location: target.Location,
				Symbol: target.Symbol, Observation: "Записывает файл по пути.", WordChecks: []reviewaudit.WordCheck{
					{Word: "write", Meaning: "пишет", Fact: "вызывает os.Link", Location: at, Result: "checked"},
					{Word: word, Meaning: "путь назначения", Fact: "передаёт path в os.Link", Location: at, Result: "checked"},
				}},
			{Object: object, Check: "result", Result: "not_applicable", Location: target.Location, Observation: "Функция без результата."},
			{Object: object, Check: "writes", Result: "checked", Location: at, Observation: "Использован конечный путь.",
				ObjectComparison: &reviewaudit.NameObjectComparison{Expected: []string{word}, Actual: "path", ActualAt: at},
				WriteEvidence: &reviewaudit.WriteEvidence{Word: &word, Target: "path", Value: "os.Link(temp, path)", WriteAt: at,
					File: &reviewaudit.NameFileWrite{Path: "path", Role: "destination"}}},
		}
	}
	save := func() {
		t.Helper()
		body, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0644); err != nil {
			t.Fatal(err)
		}
	}
	save()
	home, owner := os.Getenv("HOME"), os.Getpid()
	main := stage.MainRoot(root)
	atTime := time.Now()
	if err := stage.Put(home, main, id, stage.Stage{Kind: stage.Review, Start: atTime.Add(-time.Minute), End: atTime}); err != nil {
		t.Fatal(err)
	}
	lock := taskhead.LockPath(home, id)
	if err := taskhead.Take(lock, owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { taskhead.Release(lock, owner) })
	resume := func() reviewResume {
		t.Helper()
		body, err := reviewResumeForOwner(root, root, id, home, owner)
		if err != nil {
			t.Fatal(err)
		}
		var out reviewResume
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	auditProgress := func() reviewaudit.NameProgressState {
		t.Helper()
		body, err := cmdReviewAuditProgress(root, root, id, "", "", true)
		if err != nil {
			t.Fatal(err)
		}
		var progress reviewaudit.NameProgressState
		if err := json.Unmarshal([]byte(body), &progress); err != nil {
			t.Fatal(err)
		}
		return progress
	}
	assertReserved := func(waiting bool) {
		t.Helper()
		state, err := taskstate.Acquire(home, main, id)
		if err != nil {
			t.Fatal(err)
		}
		defer state.Close()
		recovery := state.State.Review
		if recovery == nil || recovery.Attempts != 0 || recovery.Observations == nil ||
			len(recovery.Observations.Causes) != 1 {
			t.Fatalf("изменился счётчик ревью или потеряно назначение наблюдателю: %+v", recovery)
		}
		wait := recovery.AuditWait
		if !waiting {
			if wait != nil {
				t.Fatalf("причина ожидания осталась после нового поручения: %+v", wait.Status)
			}
			return
		}
		progress := auditProgress()
		if len(progress.ObservationNeeds) != 1 || len(progress.ObservationFailures) != 1 {
			t.Fatalf("audit-progress: %+v", progress)
		}
		want := taskstate.AuditWaitStatus{
			Rule: "STYLE-001", Object: object, Check: "writes",
			Reason: progress.ObservationNeeds[0].Message,
			Next:   "После восстановления наблюдателя выполните agentctl attest XR-005 --required.",
			Closed: progress.Closed, TargetsTotal: progress.TargetsTotal, AnalyzerLimitedChecks: progress.AnalyzerLimitedChecks,
		}
		if wait == nil || wait.Status != want || wait.Head != progress.HeadSHA ||
			!reviewaudit.ObservationWaitCurrent(root, id, wait.ReportDigest) {
			t.Fatalf("состояние карточки = %+v, ожидалось %+v", wait, want)
		}
	}
	first := resume()
	if first.Wait || first.Stop || !strings.Contains(first.Order, "agentctl attest XR-005 --required") ||
		!strings.Contains(first.Order, object) {
		t.Fatalf("нужно одно назначение наблюдателю: %+v", first)
	}
	if withLocal {
		progress := auditProgress()
		if len(progress.OpenFiles) != 1 || !slices.ContainsFunc(progress.OpenFiles[0].Goals, func(goal reviewaudit.NameProgressGoal) bool {
			return goal.Object == "publication.go:4#err" && slices.Contains(goal.MissingChecks, "meaning")
		}) {
			t.Fatalf("локальное объявление выпало из открытых целей: %+v", progress)
		}
		_, stamp, targets, err := reviewaudit.RuntimeObservationTargets(home, root, id)
		if err != nil || len(targets) != 1 {
			t.Fatalf("назначение наблюдателю: %v, %v", targets, err)
		}
		if err := reviewaudit.RecordObservationFailure(home, root, id, stamp, targets[0], reviewaudit.ObserverUnavailable); err != nil {
			t.Fatal(err)
		}
		again := resume()
		if again.Wait || again.Stop || !strings.Contains(again.Order, "Наблюдатель недоступен") ||
			strings.Contains(again.Order, "agentctl attest XR-005 --required") {
			t.Fatalf("отказ наблюдения остановил проверку локального объявления или повторил поручение: %+v", again)
		}
		return
	}
	assertReserved(false)
	_, stamp, targets, err := reviewaudit.RuntimeObservationTargets(home, root, id)
	if err != nil || len(targets) != 1 {
		t.Fatalf("назначение наблюдателю: %v, %v", targets, err)
	}
	if err := reviewaudit.RecordObservationFailure(home, root, id, stamp, targets[0], reviewaudit.ObserverUnavailable); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		again := resume()
		if !again.Wait || again.Stop || !strings.Contains(again.Order, object) ||
			!strings.Contains(again.Order, "Наблюдатель недоступен") {
			t.Fatalf("повтор без новых условий назначил работу: %+v", again)
		}
		assertReserved(true)
	}
	observerPolicy := filepath.Join(home, ".devkit", "style-runtime.json")
	if err := os.WriteFile(observerPolicy, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	configured := resume()
	if configured.Wait || configured.Stop || !strings.Contains(configured.Order, "agentctl attest XR-005 --required") ||
		strings.Contains(configured.Order, "Наблюдатель недоступен") {
		t.Fatalf("изменение настроек не обновило назначение: %+v", configured)
	}
	if progress := auditProgress(); len(progress.ObservationNeeds) != 1 || len(progress.ObservationFailures) != 0 {
		t.Fatalf("после изменения настроек audit-progress сохранил прежний отказ: %+v", progress)
	}
	assertReserved(false)
	report.Architecture.Result = "pending"
	save()
	other := resume()
	if other.Wait || other.Stop || !strings.Contains(other.Order, "архитектурная оценка не завершена") ||
		strings.Contains(other.Order, "agentctl attest XR-005 --required") {
		t.Fatalf("отдельная архитектурная проверка потеряна или наблюдение назначено повторно: %+v", other)
	}
	_, stamp, targets, err = reviewaudit.RuntimeObservationTargets(home, root, id)
	if err != nil || len(targets) != 1 {
		t.Fatalf("назначение после изменения условий: %v, %v", targets, err)
	}
	if err := reviewaudit.RecordObservationFailure(home, root, id, stamp, targets[0], reviewaudit.NegativeControlRejected); err != nil {
		t.Fatal(err)
	}
	withFailure := resume()
	if withFailure.Wait || !strings.Contains(withFailure.Order, "Отрицательный контроль наблюдения отклонён") ||
		!strings.Contains(withFailure.Order, "архитектурная оценка не завершена") ||
		strings.Contains(withFailure.Order, "agentctl attest XR-005 --required") {
		t.Fatalf("отказ наблюдения остановил независимую работу или выдал повтор: %+v", withFailure)
	}
	gitOut(t, root, "commit", "--allow-empty", "-m", "новый SHA для наблюдения")
	changed := resume()
	if changed.Wait || changed.Stop || !strings.Contains(changed.Order, "agentctl attest XR-005 --required") ||
		strings.Contains(changed.Order, "Отрицательный контроль наблюдения отклонён") {
		t.Fatalf("новый SHA не привёл к свежему назначению: %+v", changed)
	}
	if progress := auditProgress(); len(progress.ObservationNeeds) != 1 || len(progress.ObservationFailures) != 0 {
		t.Fatalf("после нового SHA audit-progress сохранил прежний отказ: %+v", progress)
	}
}

func TestReviewResumeReservesNewTargetsWithTheSameCause(t *testing.T) {
	first := reviewaudit.RuntimeTarget{Object: "a.go:2#publish", Check: "writes", Location: "a.go:3"}
	second := reviewaudit.RuntimeTarget{Object: "b.go:2#publish", Check: "writes", Location: "b.go:3"}
	need := reviewaudit.ObservationNeed{Rule: "common-style:STYLE-001", Code: "hard_link_publication", Targets: []reviewaudit.RuntimeTarget{first}}
	var recovery taskstate.ReviewRecovery
	reserveReviewObservations("same-tree", []reviewaudit.ObservationNeed{need}, &recovery)
	need.Targets = []reviewaudit.RuntimeTarget{first, second}
	got := reserveReviewObservations("same-tree", []reviewaudit.ObservationNeed{need}, &recovery)
	if len(got) != 1 || len(got[0].Targets) != 1 || got[0].Targets[0] != second ||
		len(recovery.Observations.Causes) != 1 {
		t.Fatalf("прежняя цель назначена снова или добавлена повторная причина: %+v, %+v", got, recovery.Observations)
	}
}

func TestReviewResumeFindsUnregisteredReviewAfterDevelopment(t *testing.T) {
	root := setup(t)
	home := os.Getenv("HOME")
	const id = "XR-005"
	gitSetup(t, root)
	if _, err := cmdReviewLevel(root, root, id, 2, "проверяем изменение", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", filepath.Join("docs", "tasks", id+".md"))
	gitOut(t, root, "commit", "-m", "запись уровня ревью")
	path := completeReviewAudit(t, root, id)
	if _, err := reviewaudit.Create(root, path, id, "", true); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if err := stage.Put(home, stage.MainRoot(root), id, stage.Stage{Kind: stage.Dev, Start: at.Add(-time.Minute), End: at}); err != nil {
		t.Fatal(err)
	}
	lock, owner := taskhead.LockPath(home, id), os.Getpid()
	if err := taskhead.Take(lock, owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { taskhead.Release(lock, owner) })
	if _, err := reviewResumeForOwner(root, root, id, home, os.Getppid()); err == nil {
		t.Fatal("посторонний вызов прошёл под чужим замком")
	}
	if out, err := reviewResumeForOwner(root, root, id, home, owner); err != nil || !strings.Contains(out, "архитектурная оценка не завершена") {
		t.Fatalf("текущий аудит без этапа ревью потерян: %s, %v", out, err)
	}
	fillReviewAudit(t, path)
	if _, err := cmdReviewAdd(root, id, "блокирует: операция вернула неверный итог", "реализация", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if out, err := reviewResumeForOwner(root, root, id, home, owner); err != nil || !strings.Contains(out, "Сверь каждое замечание") {
		t.Fatalf("открытое замечание при полном аудите потеряно: %s, %v", out, err)
	}
	if _, err := cmdReviewResolve(root, id, 1, "rejected", "в текущей реализации итог верен", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if out, err := reviewResumeForOwner(root, root, id, home, owner); err != nil || out != "{}" {
		t.Fatalf("полное ревью не продолжило задачу: %s, %v", out, err)
	}
	state, err := taskstate.Acquire(home, stage.MainRoot(root), id)
	if err != nil {
		t.Fatal(err)
	}
	attempts := state.State.Review
	state.Close()
	if attempts != nil {
		t.Fatalf("после полного ревью остался счётчик прежних попыток: %+v", attempts)
	}
	gitCommitFiles(t, root, "смена кода", map[string]string{"code.txt": "новая реализация\n"})
	if out, err := reviewResumeForOwner(root, root, id, home, owner); err != nil || out != "{}" {
		t.Fatalf("устаревший аудит подменил разработку: %s, %v", out, err)
	}
	if _, err := reviewaudit.Create(root, path, id, "", true); err != nil {
		t.Fatal(err)
	}
	if out, err := reviewResumeForOwner(root, root, id, home, owner); err != nil || out != "{}" {
		t.Fatalf("уровень прежнего кода привязан к новому аудиту: %s, %v", out, err)
	}
}

func TestReviewResumeRoutesFindingsBeforeIncompleteAudit(t *testing.T) {
	root := setup(t)
	const id = "XR-005"
	gitSetup(t, root)
	path := completeReviewAudit(t, root, id)
	if _, err := reviewaudit.Create(root, path, id, "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdReviewAdd(root, id, "блокирует: операция возвращает неверное состояние", "реализация", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	var attempts taskstate.ReviewRecovery
	first, err := resumeAudit(root, root, id, "", &attempts)
	if err != nil || !strings.Contains(first.Order, "Сначала передай автору") ||
		!strings.Contains(first.Order, "неверное состояние") || !strings.Contains(first.Order, "архитектурная оценка не завершена") {
		t.Fatalf("замечание или пропуск потерялись: %+v, %v", first, err)
	}
	gitCommitFiles(t, root, "изменение операции", map[string]string{"code.txt": "исправленная операция\n"})
	stale, err := resumeAudit(root, root, id, "", &attempts)
	if err != nil || strings.Contains(stale.Order, "Сначала передай автору") ||
		!strings.Contains(stale.Order, "Сверь каждое замечание с текущим кодом") || !strings.Contains(stale.Order, "код или постановка изменились") {
		t.Fatalf("устаревшие выводы не переданы на сверку: %+v, %v", stale, err)
	}
}

func TestReviewResumeCountsNewProgressAfterChangedSnapshot(t *testing.T) {
	root := setup(t)
	const id = "XR-005"
	gitSetup(t, root)
	path := completeReviewAudit(t, root, id)
	read := func() reviewaudit.Report {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var report reviewaudit.Report
		if err := json.Unmarshal(body, &report); err != nil {
			t.Fatal(err)
		}
		return report
	}
	write := func(report reviewaudit.Report) {
		t.Helper()
		body, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var attempts taskstate.ReviewRecovery
	resume := func() {
		t.Helper()
		out, err := resumeAudit(root, root, id, "", &attempts)
		if err != nil || out.Stop || out.Order == "" {
			t.Fatalf("неполное ревью преждевременно остановилось: %+v, %v", out, err)
		}
	}
	old := read()
	architecture := old.Architecture
	old.Architecture.Result = "pending"
	write(old)
	resume()
	oldScope, oldBest := attempts.Scope, attempts.Best
	gitCommitFiles(t, root, "изменились исходники", map[string]string{"code.txt": "новый код\n"})
	resume()
	if attempts.Scope != oldScope || attempts.Best != oldBest || attempts.Stalled != 1 {
		t.Fatalf("устаревший аудит изменил счёт результатов: %+v", attempts)
	}
	if _, err := reviewaudit.Create(root, path, id, "", true); err != nil {
		t.Fatal(err)
	}
	resume()
	if attempts.Scope == oldScope || attempts.Stalled != 1 || attempts.Attempts != 3 {
		t.Fatalf("новый снимок списал прежние попытки или зачёл смену кода: %+v", attempts)
	}
	newReport := read()
	newReport.Architecture = architecture
	write(newReport)
	resume()
	if attempts.Stalled != 0 || attempts.Attempts != 4 || attempts.Best >= oldBest {
		t.Fatalf("принятая проверка нового снимка не засчитана: %+v", attempts)
	}
}
func TestReviewAuditCLIWorkflow(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	path := completeReviewAudit(t, root, "XR-005")
	if _, e := cmdReviewAudit(root, root, "XR-005", "", "", "", false, true); e != nil {
		t.Fatal(e)
	}
	if _, e := cmdReviewAudit(root, root, "XR-005", "", "", "", false, false); e == nil {
		t.Fatal("overwrote report")
	}
	out, e := cmdReviewAudit(root, root, "XR-005", "", "", "", true, false)
	if e != nil || !strings.Contains(out, path) {
		t.Fatalf("refresh: %s %v", out, e)
	}
	if _, e := cmdReviewAudit(root, root, "XR-005", "", "", "", false, true); e == nil {
		t.Fatal("pending refresh accepted")
	}
}

func prepareApprovalAudit(t *testing.T, root string) string {
	t.Helper()
	if _, e := headSha(root); e != nil {
		gitSetup(t, root)
	}
	sha := gitOut(t, root, "rev-parse", "HEAD")
	d := draftOf(t, root)
	d.Sha = sha
	if e := d.save(); e != nil {
		t.Fatal(e)
	}
	completeReviewAudit(t, root, "XR-005")
	return sha
}
func TestApproveMRRequiresReportAndCurrentRemoteVersion(t *testing.T) {
	root, _ := pollEnv(t)
	writeReviewConf(t, root, "publish = auto\n")
	d := draftOf(t, root)
	d.Blocks[0].State = reviewStateDropped
	d.save()
	gitSetup(t, root)
	calls := stubPoll(t, mrOpen, threadQuiet)
	if _, e := cmdReviewApproveMR(root, "XR-005", false, CommitOpts{}); e == nil {
		t.Fatal("approved without report")
	}
	if len(*calls) != 0 {
		t.Fatal("network used before completeness gate")
	}
	prepareApprovalAudit(t, root)
	if _, e := cmdReviewApproveMR(root, "XR-005", false, CommitOpts{}); e == nil || !strings.Contains(e.Error(), "вершина MR") {
		t.Fatalf("stale remote: %v", e)
	}
	if len(*calls) != 1 || strings.Contains((*calls)[0], "/approve") {
		t.Fatalf("stale MR approved: %v", *calls)
	}
}

func TestReviewAuditCorporateCodeRoot(t *testing.T) {
	board := setup(t)
	code := noteRepo(t)
	completeReviewAudit(t, board, "XR-005") // supplies standards and a deliberately wrong board snapshot
	corpGitT(t, code, "config", "devkit.local", board)
	path, _ := reviewAuditPath(board, "XR-005")
	if _, e := cmdReviewCleanFrom(board, code, "XR-005", "", false, CommitOpts{}); e == nil {
		t.Fatal("board snapshot accepted for corporate code")
	}
	if _, e := cmdReviewAudit(board, code, "XR-005", "HEAD", "", "", true, false); e != nil {
		t.Fatal(e)
	}
	fillReviewAudit(t, path)
	b, _ := os.ReadFile(path)
	var report reviewaudit.Report
	json.Unmarshal(b, &report)
	if report.HeadSHA != noteGit(t, code, "rev-parse", "HEAD") {
		t.Fatalf("snapshot uses board HEAD: %+v", report)
	}
	if _, e := cmdReviewCleanFrom(board, code, "XR-005", "проверено", false, CommitOpts{}); e != nil {
		t.Fatal(e)
	}
	if got := readTaskFile(t, board, "XR-005"); !strings.Contains(got, noteGit(t, code, "rev-parse", "--short=7", "HEAD")) {
		t.Fatalf("verdict SHA is not code HEAD: %s", got)
	}
}
func TestReviewAuditCleanCommitIncludesReport(t *testing.T) {
	root := setup(t)
	completeReviewAudit(t, root, "XR-005")
	if _, e := cmdReviewClean(root, "XR-005", "", false, CommitOpts{Msg: "docs(tasks): XR-005 assessed"}); e != nil {
		t.Fatal(e)
	}
	names := gitOut(t, root, "show", "--pretty=", "--name-only", "HEAD")
	if !strings.Contains(names, "docs/tasks/XR-005.review-audit.json") {
		t.Fatalf("report omitted from commit: %s", names)
	}
	if e := checkReviewAudit(root, root, "XR-005"); e != nil {
		t.Fatalf("report stale after clean commit: %v", e)
	}
}

func TestApproveScriptPinsReviewedCommit(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, kind := range []string{"gitlab", "github", "gitea"} {
		t.Run(kind, func(t *testing.T) {
			script, e := approveScript(mrTarget{Kind: kind, Host: "https://example.com", Project: "team/project", Number: "42", TokenEnv: "TEST_TOKEN"}, sha)
			if e != nil {
				t.Fatal(e)
			}
			field := "commit_id"
			if kind == "gitlab" {
				field = "sha"
			}
			if !strings.Contains(script, field) || !strings.Contains(script, sha) {
				t.Fatalf("approval is not bound: %s", script)
			}
			if kind != "github" && !strings.Contains(script, "curl --fail ") {
				t.Fatalf("HTTP conflict silently succeeds: %s", script)
			}
		})
	}
	if _, e := approveScript(mrTarget{Kind: "github"}, "HEAD"); e == nil {
		t.Fatal("mutable commit accepted")
	}
}
func TestApproveMRRemoteConflictDoesNotRecordApproval(t *testing.T) {
	root, _ := pollEnv(t)
	writeReviewConf(t, root, "publish = auto\n")
	d := draftOf(t, root)
	d.Blocks[0].State = reviewStateDropped
	d.save()
	sha := prepareApprovalAudit(t, root)
	old := runPublish
	t.Cleanup(func() { runPublish = old })
	runPublish = func(script string) ([]byte, error) {
		if strings.Contains(script, "/approve") {
			return nil, os.ErrPermission
		}
		return []byte(`{"sha":"` + sha + `"}`), nil
	}
	if _, e := cmdReviewApproveMR(root, "XR-005", false, CommitOpts{}); e == nil {
		t.Fatal("conflicting API approval accepted")
	}
	if draftOf(t, root).Mark == reviewMarkApproved {
		t.Fatal("failed approval marked done")
	}
}

func TestNoteCleanMultipleLabels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	root := noteRepo(t)
	for _, id := range []string{"MR-42", "MR-43"} {
		completeReviewAudit(t, root, id)
		if _, e := cmdNoteClean(root, id, "проверено", CommitOpts{}); e != nil {
			t.Fatalf("%s: %v", id, e)
		}
	}
}

func TestReviewCleanNewRoundRechecksChangedRulesAndTask(t *testing.T) {
	for _, change := range []string{"rules", "task"} {
		t.Run(change, func(t *testing.T) {
			root := setup(t)
			path := completeReviewAudit(t, root, "XR-005")
			if _, e := cmdReviewClean(root, "XR-005", "first", false, CommitOpts{}); e != nil {
				t.Fatal(e)
			}
			if change == "rules" {
				corpWrite(t, filepath.Join(os.Getenv("DEVKIT_HOME"), "RULES.style.md"), "- **STYLE-001.** Updated naming rule.\n")
			} else {
				corpWrite(t, taskFileAbs(root, "XR-005"), readTaskFile(t, root, "XR-005")+"\n## New requirement\nChanged behavior.\n")
			}
			if _, e := cmdReviewClean(root, "XR-005", "second", true, CommitOpts{}); e == nil {
				t.Fatal("new-round bypassed stale audit")
			}
			if _, e := cmdReviewAudit(root, root, "XR-005", "", "", "", true, false); e != nil {
				t.Fatal(e)
			}
			fillReviewAudit(t, path)
			if _, e := cmdReviewClean(root, "XR-005", "second", true, CommitOpts{}); e != nil {
				t.Fatalf("refreshed audit cannot finish: %v", e)
			}
		})
	}
}

func TestReviewAuditRefreshJSONMatchesTextRefresh(t *testing.T) {
	root := setup(t)
	if err := os.WriteFile(filepath.Join(root, "code.txt"), []byte("operation\n"), 0644); err != nil {
		t.Fatal(err)
	}
	const id = "XR-001"
	path := completeReviewAudit(t, root, id)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "-C", root, "review", "audit", id, "--base", "HEAD"); err != nil {
		t.Fatalf("первый снимок: %s, %v", out, err)
	}
	fillReviewAudit(t, path)
	var report reviewaudit.Report
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	const ruleID = "common-architecture:ARCH-001"
	for i := range report.Rules {
		if report.Rules[i].ID == ruleID {
			report.Rules[i].Evidence[0].Dependencies = []string{"code.txt"}
		}
	}
	previous, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	putPrevious := func() {
		t.Helper()
		if err := os.WriteFile(path, previous, 0600); err != nil {
			t.Fatal(err)
		}
	}
	putPrevious()
	if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte("another operation\n"), 0644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "other.txt")
	gitOut(t, root, "commit", "-qm", "independent change")
	args := []string{"-C", root, "review", "audit", id, "--refresh"}
	if out, err := runCLI(t, args...); err != nil || !strings.Contains(out, ruleID+" / операция") {
		t.Fatalf("обычное обновление не показало перенесённое свидетельство: %s, %v", out, err)
	}
	textReport, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	putPrevious()
	out, err := runCLI(t, append(args, "--json")...)
	if err != nil {
		t.Fatalf("обновление с JSON: %s, %v", out, err)
	}
	var receipt struct {
		AuditPath    string `json:"audit_path"`
		PreviousPath string `json:"previous_path"`
		AuditSHA     string `json:"audit_sha"`
		Retained     []struct {
			Rule   string `json:"rule"`
			Object string `json:"object"`
		} `json:"retained"`
	}
	if err := json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	sha := sha256.Sum256(got)
	if err != nil || !bytes.Equal(got, textReport) || receipt.AuditSHA != hex.EncodeToString(sha[:]) ||
		receipt.AuditPath != path || len(receipt.Retained) != 1 || receipt.Retained[0].Rule != ruleID || receipt.Retained[0].Object != "операция" {
		t.Fatalf("расхождение обычного и машинного обновления: %s, %v", out, err)
	}
	archive, err := os.ReadFile(receipt.PreviousPath)
	if err != nil || !bytes.Equal(archive, previous) {
		t.Fatalf("прежний отчёт не сохранён: %v", err)
	}
	retried, err := runCLI(t, append(args, "--json", "--previous-head", report.HeadSHA, "--previous-base", report.BaseSHA)...)
	if err != nil || retried != out {
		t.Fatalf("повтор сменил квитанцию: %s, %v", retried, err)
	}
}

func TestReviewAssignmentCannotEditSharedAuditOrVerdict(t *testing.T) {
	root := setup(t)
	t.Setenv("DEVKIT_REVIEW_ASSIGNMENT", filepath.Join(t.TempDir(), "assignment.json"))
	for _, args := range [][]string{
		{"audit", "XR-001", "--refresh"},
		{"audit", "XR-001", "--refresh", "--json"},
		{"audit-repair", "XR-001", "--targets"},
		{"audit-record", "XR-001", "--batch", "--input", "evidence.json"},
		{"add", "XR-001", "Shared finding"},
		{"resolve", "XR-001", "1", "fixed"},
		{"level", "XR-001", "1"},
		{"clean", "XR-001", "Checked"},
		{"verdict", "XR-001"},
	} {
		out, err := runCLI(t, append([]string{"-C", root, "review"}, args...)...)
		if err == nil || !strings.Contains(out, "доступно ответственному ревьюверу") {
			t.Fatalf("review %v: %s / %v", args, out, err)
		}
	}
	if out, err := runCLI(t, "-C", root, "review", "audit-template", "ARCH-016", "--object", "export.go:9"); err != nil {
		t.Fatalf("чтение заготовки недоступно помощнику: %s / %v", out, err)
	}
}
