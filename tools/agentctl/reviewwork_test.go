package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskhead"
)

func reviewGit(t *testing.T, tree string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", tree}, args...)...)
	body, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, body)
	}
	return strings.TrimSpace(string(body))
}

func reviewWorkFixture(t *testing.T) (reviewStore, reviewWorkPlan, string) {
	t.Helper()
	return reviewWorkFixtureWithPlan(t, nil)
}

func reviewWorkFixtureWithPlan(t *testing.T, plan *reviewWorkPlan) (reviewStore, reviewWorkPlan, string) {
	t.Helper()
	return reviewWorkFixtureWithAudit(t, plan, func(s reviewStore, base string) {
		if _, err := reviewaudit.Create(s.tree, s.audit, s.id, base, false); err != nil {
			t.Fatal(err)
		}
	})
}

func reviewWorkFixtureWithAudit(t *testing.T, plan *reviewWorkPlan, createAudit func(reviewStore, string)) (reviewStore, reviewWorkPlan, string) {
	t.Helper()
	kit := fakeKit(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv(reviewAssignmentEnv, "")
	writeFile(t, filepath.Dir(filepath.Join(kit, taskhead.TaskRunRel)), "task-run.py", "marker")
	writeFile(t, kit, "RULES.architecture.md", "# Архитектура\n\n- **ARCH-001.** Граница.\n")
	writeFile(t, kit, "RULES.style.md", "# Стиль\n\n- **STYLE-001.** Назначение.\n")
	writeFile(t, kit, "RULES.md", "## Тесты обязательны\n\n- **TEST-001.** Инвариант.\n")
	tree := writeBoard(t)
	board := strings.NewReplacer("T-001", "T-002", "T-002", "T-001").Replace(sampleBoard)
	writeFile(t, filepath.Join(tree, "docs"), "TASKS.md", board)
	writeFile(t, tree, ".gitignore", reviewWorkDir+"/\n.devkit/log\n")
	writeFile(t, tree, "code.go", "package sample\n")
	writeFile(t, filepath.Join(tree, "docs/tasks"), "T-001.md", "# Задача\n\n## DoD\n\nРезультат.\n")
	reviewGit(t, tree, "init", "-q", "-b", "main")
	reviewGit(t, tree, "config", "user.name", "Test")
	reviewGit(t, tree, "config", "user.email", "test@example.com")
	reviewGit(t, tree, "add", ".")
	reviewGit(t, tree, "commit", "-qm", "base")
	base := reviewGit(t, tree, "rev-parse", "HEAD")
	writeFile(t, tree, "code.go", "package sample\n\nconst n = 1\n")
	reviewGit(t, tree, "commit", "-qam", "code")
	s, err := openReviewStore(tree, "T-001")
	if err != nil {
		t.Fatal(err)
	}
	goal := func(id string, depends []string, checks ...reviewCheck) reviewGoal {
		return reviewGoal{ID: id, Question: id, Depends: depends, Checks: checks, Read: []string{"code.go"},
			Verification: []string{"проверить константу"}, ReturnIf: []string{"неизвестен контракт"}}
	}
	p := reviewWorkPlan{Owner: "editor", Author: "author", Goals: []reviewGoal{
		goal("contract", nil, reviewCheck{Rule: "ARCH-001", Object: "contract", Check: "boundaries"},
			reviewCheck{Rule: "ARCH-001", Object: "contract", Check: "dependencies"}),
		goal("consumer", []string{"contract"}, reviewCheck{Rule: "ARCH-001", Object: "consumer"}),
		goal("test", nil, reviewCheck{Rule: "TEST-001", Object: "test"}),
	}}
	if plan != nil {
		p = *plan
	}
	createAudit(s, base)
	if err := s.init(p, base, p.Owner); err != nil {
		t.Fatal(err)
	}
	return s, p, base
}

func loadJob(t *testing.T, s reviewStore, path string) reviewAssignment {
	t.Helper()
	var job reviewAssignment
	if err := readReviewJSON(path, &job); err != nil {
		t.Fatal(err)
	}
	if job.Review.Task != s.id {
		t.Fatalf("task: %+v", job.Review)
	}
	return job
}

func startReviewJob(t *testing.T, s reviewStore, goal, worker, recheck string) reviewAssignment {
	t.Helper()
	path, err := s.assign(goal, "editor", worker, recheck)
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := cmdReviewWork([]string{"prompt", path}, s.tree)
	if err != nil || !strings.Contains(prompt, reviewAssignmentPrompt) {
		t.Fatalf("prompt: %v %s", err, prompt)
	}
	return loadJob(t, s, path)
}

func replyReviewJob(t *testing.T, s reviewStore, job reviewAssignment, r reviewReply) {
	t.Helper()
	r.Attempt = job.Review.Attempt
	if err := writeReviewJSON(s.replyPath(r.Attempt), r); err != nil {
		t.Fatal(err)
	}
}

func reviewResult(job reviewAssignment, index int, outcome string) reviewFinding {
	return reviewFinding{reviewCheck: job.Review.Checks[index], Outcome: outcome,
		Evidence: []assignmentInput{{Source: "code.go:3", Version: job.Review.Scope.HeadSHA, Observation: "const n = 1"}}}
}

func TestReviewWorkParallelPartialResumeAndLostReply(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	if _, err := s.assign("consumer", "editor", "new", ""); err == nil {
		t.Fatal("поручение с открытой зависимостью выдано")
	}
	paths := make(chan string, 2)
	var attempts sync.WaitGroup
	for _, worker := range []string{"helper-one", "helper-two"} {
		attempts.Go(func() {
			path, err := s.assign("contract", "editor", worker, "")
			if err == nil {
				paths <- path
			}
		})
	}
	attempts.Wait()
	close(paths)
	if len(paths) != 1 {
		t.Fatalf("выдано %d поручений для одной цели", len(paths))
	}
	path := <-paths
	job := loadJob(t, s, path)
	if _, err := cmdReviewWork([]string{"prompt", path}, s.tree); err != nil {
		t.Fatal(err)
	}
	companion := startReviewJob(t, s, "test", "tests", "")
	if slices.Equal(companion.Assignment.Write, job.Assignment.Write) {
		t.Fatal("назначения пишут в один файл")
	}
	if _, err := cmdReviewWork([]string{"prompt", path}, s.tree); err == nil {
		t.Fatal("повторное поручение запущено")
	}
	replyReviewJob(t, s, job, reviewReply{Results: []reviewFinding{reviewResult(job, 0, "pass")}, Remaining: "стык ещё открыт"})
	if _, err := s.accept(job, "not-editor", ""); err == nil {
		t.Fatal("чужая сборка прошла")
	}
	if _, err := s.accept(job, "editor", ""); err != nil {
		t.Fatal(err)
	}
	repeat := startReviewJob(t, s, "contract", "replacement", "")
	if len(repeat.Review.Checks) != 1 || repeat.Review.Checks[0] != job.Review.Checks[1] || len(repeat.Assignment.Evidence) != 1 {
		t.Fatalf("повтор закрытого или потеря свидетельства: %+v", repeat)
	}
	if _, err := s.accept(job, "editor", ""); err == nil {
		t.Fatal("старый ответ принят повторно")
	}
	if err := s.finish(repeat, "сессия умерла"); err != nil {
		t.Fatal(err)
	}
	recovery := startReviewJob(t, s, "contract", "replacement-2", "")
	if len(recovery.Assignment.Remaining) != 1 || !strings.Contains(recovery.Assignment.Remaining[0], "сессия умерла") {
		t.Fatalf("причина потери утеряна: %+v", recovery.Assignment)
	}
	replyReviewJob(t, s, recovery, reviewReply{Results: []reviewFinding{reviewResult(recovery, 0, "pass")}})
	if _, err := s.accept(recovery, "editor", ""); err != nil {
		t.Fatal(err)
	}
	consumer := startReviewJob(t, s, "consumer", "replacement", "")
	if len(consumer.Assignment.Dependencies) != 2 {
		t.Fatalf("нет двух принятых результатов зависимости: %+v", consumer.Assignment)
	}
}

func TestReviewWorkConflictAndUnknownDependencyReopen(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	first := startReviewJob(t, s, "contract", "first", "")
	replyReviewJob(t, s, first, reviewReply{Results: []reviewFinding{reviewResult(first, 0, "pass"), reviewResult(first, 1, "pass")}})
	if _, err := s.accept(first, "editor", ""); err != nil {
		t.Fatal(err)
	}
	next := startReviewJob(t, s, "consumer", "second", "")
	if _, err := s.assign("contract", "editor", "first", "спорное наблюдение"); err == nil {
		t.Fatal("перепроверка тем же помощником прошла")
	}
	recheck := startReviewJob(t, s, "contract", "third", "спорное наблюдение")
	replyReviewJob(t, s, recheck, reviewReply{Results: []reviewFinding{reviewResult(recheck, 0, "defect"), reviewResult(recheck, 1, "pass")}})
	if _, err := s.accept(recheck, "editor", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.accept(next, "editor", ""); err == nil {
		t.Fatal("ответ с открытой зависимостью принят")
	}
	progress, err := s.resume("editor")
	if err != nil {
		t.Fatal(err)
	}
	if len(progress.Goals[0].Open) != 1 || len(progress.Goals[0].Open[0].Conflict) != 2 {
		t.Fatalf("конфликт потерян: %+v", progress.Goals[0])
	}
	recovery := startReviewJob(t, s, "contract", "fourth", "")
	replyReviewJob(t, s, recovery, reviewReply{Results: []reviewFinding{reviewResult(recovery, 0, "pass")}})
	if _, err := s.accept(recovery, "editor", ""); err == nil {
		t.Fatal("конфликт закрыт без обоснования")
	}
	if _, err := s.accept(recovery, "editor", "сверен исход ветки ошибки"); err != nil {
		t.Fatal(err)
	}
	consumer := startReviewJob(t, s, "consumer", "second", "")
	replyReviewJob(t, s, consumer, reviewReply{Results: []reviewFinding{reviewResult(consumer, 0, "pass")}, UnknownDependencies: []string{"внешний потребитель"}})
	if _, err := s.accept(consumer, "editor", ""); err != nil {
		t.Fatal(err)
	}
	progress, err = s.resume("editor")
	if err != nil || len(progress.Goals[1].Open) != 1 || len(progress.Goals[1].Accepted) != 0 {
		t.Fatalf("неизвестная зависимость не удержала цель открытой: %+v %v", progress, err)
	}
}

func TestReviewWorkStaleResultAndValidatedTransfer(t *testing.T) {
	s, p, base := reviewWorkFixture(t)
	first := startReviewJob(t, s, "contract", "first", "")
	if err := writeReviewJSON(s.replyPath(first.Review.Attempt), map[string]any{
		"attempt":   first.Review.Attempt,
		"results":   []reviewFinding{reviewResult(first, 0, "pass"), reviewResult(first, 1, "pass")},
		"remaining": "Осталось проверить сообщение о выходе за границу",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.accept(first, "editor", ""); err != nil {
		t.Fatal(err)
	}
	late := startReviewJob(t, s, "consumer", "second", "")
	replyReviewJob(t, s, late, reviewReply{Results: []reviewFinding{reviewResult(late, 0, "pass")}})
	writeFile(t, s.tree, "code.go", "package sample\n\nconst n = 2\n")
	reviewGit(t, s.tree, "commit", "-qam", "dependency change")
	if _, err := s.accept(late, "editor", ""); err == nil {
		t.Fatal("ответ старой ревизии принят")
	}
	// Install a taskctl fixture that emits the shared receipt contract while
	// internal/reviewaudit tests exercise the actual validator.
	next, err := s.scope(base)
	if err != nil {
		t.Fatal(err)
	}
	var audit reviewaudit.Report
	if err := readReviewJSON(s.audit, &audit); err != nil {
		t.Fatal(err)
	}
	audit.HeadSHA, audit.CodeHash, audit.TaskHash = next.HeadSHA, next.CodeHash, next.TaskHash
	if err := writeReviewJSON(s.audit, audit); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(s.audit)
	if err != nil {
		t.Fatal(err)
	}
	previous := first.Review.Scope
	receipt := reviewaudit.AuditRefreshResult{HeadSHA: next.HeadSHA, BaseSHA: base, CodeHash: next.CodeHash,
		TaskHash: next.TaskHash, Sources: next.Sources, AuditPath: s.audit, AuditSHA: "invalid",
		PreviousHeadSHA: previous.HeadSHA, PreviousBaseSHA: previous.BaseSHA, PreviousCodeHash: previous.CodeHash,
		PreviousTaskHash: previous.TaskHash, PreviousSources: previous.Sources,
		Retained: []reviewaudit.AuditRefreshGoal{{Rule: first.Review.Checks[0].Rule, Object: first.Review.Checks[0].Object, Check: first.Review.Checks[0].Check, Reason: "граница прежняя"}},
		Open:     []reviewaudit.AuditRefreshGoal{{Rule: first.Review.Checks[1].Rule, Object: first.Review.Checks[1].Object, Check: first.Review.Checks[1].Check, Reason: "изменилась зависимость"}}}
	toolDir := t.TempDir()
	tool := filepath.Join(toolDir, "taskctl")
	putReceipt := func(r reviewaudit.AuditRefreshResult) {
		t.Helper()
		body, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/bin/sh\ntest \"$*\" = 'review audit T-001 --refresh --json --base %s --previous-head %s --previous-base %s' || exit 7\ncat <<'RECEIPT'\n%s\nRECEIPT\n",
			base, previous.HeadSHA, previous.BaseSHA, body)
		if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	putReceipt(receipt)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := s.refresh("editor", base, nil); err == nil {
		t.Fatal("перенос по несверенной квитанции прошёл")
	}
	receipt.AuditSHA = fmt.Sprintf("%x", sha256.Sum256(body))
	badSources := receipt
	badSources.Sources = []reviewaudit.Source{{Name: "другой источник"}}
	putReceipt(badSources)
	if _, err := s.refresh("editor", base, nil); err == nil {
		t.Fatal("перенос по квитанции с чужими текущими источниками прошёл")
	}
	for _, tc := range []struct {
		name  string
		alter func(*reviewaudit.AuditRefreshResult)
	}{
		{"head", func(r *reviewaudit.AuditRefreshResult) { r.PreviousHeadSHA = next.HeadSHA }},
		{"base", func(r *reviewaudit.AuditRefreshResult) { r.PreviousBaseSHA = next.HeadSHA }},
		{"code", func(r *reviewaudit.AuditRefreshResult) { r.PreviousCodeHash = next.CodeHash }},
		{"task", func(r *reviewaudit.AuditRefreshResult) { r.PreviousTaskHash = "другая постановка" }},
		{"sources", func(r *reviewaudit.AuditRefreshResult) { r.PreviousSources = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mismatch := receipt
			tc.alter(&mismatch)
			putReceipt(mismatch)
			validated, err := s.transfer(reviewWorkState{Scope: previous}, reviewWorkState{Scope: next})
			if err != nil || len(validated.Retained) != 0 {
				t.Fatalf("квитанция чужого исходного снимка перенесла результаты: %+v; %v", validated, err)
			}
		})
	}
	putReceipt(receipt)
	if _, err := s.refresh("editor", base, nil); err != nil {
		t.Fatal(err)
	}
	resumed, err := cmdReviewWork([]string{"resume", s.id, "--owner", "editor"}, s.tree)
	if err != nil || !strings.Contains(resumed, "Осталось проверить сообщение о выходе за границу") ||
		!strings.Contains(resumed, first.Review.Scope.HeadSHA) {
		t.Fatalf("изменение ревизии скрыло открытый вопрос ведущего: %s %v", resumed, err)
	}
	reopen := startReviewJob(t, s, "contract", "third", "")
	if len(reopen.Review.Checks) != 1 || reopen.Review.Checks[0] != first.Review.Checks[1] ||
		len(reopen.Assignment.Remaining) != 1 || !strings.Contains(reopen.Assignment.Remaining[0], "изменилась зависимость") {
		t.Fatalf("неверный продолженный набор: %+v", reopen)
	}
	if _, err := s.accept(late, "editor", ""); err == nil {
		t.Fatal("запоздалый ответ принят после смены ревизии")
	}
	previous = next
	writeFile(t, filepath.Join(s.tree, "docs/tasks"), "T-001.md", "# Задача\n\n## DoD\n\nДругое требование.\n")
	if _, err := s.refresh("editor", base, nil); err == nil {
		t.Fatal("смена постановки прошла без нового плана")
	}
	next, err = s.scope(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := readReviewJSON(s.audit, &audit); err != nil {
		t.Fatal(err)
	}
	audit.TaskHash = next.TaskHash
	if err := writeReviewJSON(s.audit, audit); err != nil {
		t.Fatal(err)
	}
	body, err = os.ReadFile(s.audit)
	if err != nil {
		t.Fatal(err)
	}
	receipt.HeadSHA, receipt.TaskHash = next.HeadSHA, next.TaskHash
	receipt.PreviousHeadSHA, receipt.PreviousCodeHash, receipt.PreviousTaskHash = previous.HeadSHA, previous.CodeHash, previous.TaskHash
	receipt.AuditSHA = fmt.Sprintf("%x", sha256.Sum256(body))
	putReceipt(receipt)
	if _, err := s.refresh("editor", base, &p); err != nil {
		t.Fatal(err)
	}
	progress, err := s.resume("editor")
	if err != nil || len(progress.Goals[0].Accepted) != 0 || len(progress.Goals[0].Open) != 2 {
		t.Fatalf("при смене постановки сохранилось прежнее принятие: %+v %v", progress, err)
	}
}

func TestReviewWorkRefreshResumesPublishedAudit(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "taskctl")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = filepath.Join(repoRoot(t), "tools", "taskctl")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка taskctl: %v\n%s", err, out)
	}
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, mode := range []string{"direct", "audit-first", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			plan := reviewWorkPlan{Owner: "editor", Author: "author", Goals: []reviewGoal{{
				ID: "contract", Question: "Сохранены ли границы контракта?", Read: []string{"code.go"},
				Verification: []string{"сверить значение"}, ReturnIf: []string{"контракт недоступен"},
				Checks: []reviewCheck{{Rule: "ARCH-001", Object: "contract"}},
			}}}
			runAudit := func(s reviewStore, flags ...string) {
				t.Helper()
				cmd := exec.Command(bin, append([]string{"review", "audit", s.id}, flags...)...)
				cmd.Dir = s.tree
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("taskctl review audit: %v\n%s", err, out)
				}
			}
			s, _, base := reviewWorkFixtureWithAudit(t, &plan, func(s reviewStore, base string) {
				runAudit(s, "--base", base)
			})
			job := startReviewJob(t, s, "contract", "helper", "")
			replyReviewJob(t, s, job, reviewReply{Results: []reviewFinding{reviewResult(job, 0, "pass")}})
			if _, err := s.accept(job, "editor", ""); err != nil {
				t.Fatal(err)
			}
			var audit reviewaudit.Report
			if err := readReviewJSON(s.audit, &audit); err != nil {
				t.Fatal(err)
			}
			for i := range audit.Rules {
				rule := &audit.Rules[i]
				if rule.ID == "common-architecture:ARCH-001" {
					rule.Applicability, rule.Result = "applicable", "checked"
					rule.Evidence = []reviewaudit.Evidence{{Object: "contract", Location: "code.go:3",
						Observation: "const n = 1", Result: "checked", Dependencies: []string{"code.go"}}}
				}
			}
			if err := writeReviewJSON(s.audit, audit); err != nil {
				t.Fatal(err)
			}
			writeFile(t, s.tree, "other.txt", "different file\n")
			reviewGit(t, s.tree, "add", "other.txt")
			reviewGit(t, s.tree, "commit", "-qm", "unrelated change")
			switch mode {
			case "audit-first":
				runAudit(s, "--refresh", "--json")
			case "interrupted":
				state, err := s.load()
				if err != nil {
					t.Fatal(err)
				}
				scope, err := s.scope(base)
				if err != nil {
					t.Fatal(err)
				}
				next := reviewWorkState{Scope: scope, Plan: state.Plan}
				receipt, err := s.transfer(state, next)
				if err != nil || len(receipt.Retained) != 1 {
					t.Fatalf("первый перенос аудита: %+v, %v", receipt, err)
				}
				if err := s.register(&next); err != nil {
					t.Fatal(err)
				}
			}
			message, err := s.refresh("editor", base, nil)
			if err != nil {
				t.Fatal(err)
			}
			progress, err := s.resume("editor")
			if err != nil || len(progress.Goals) != 1 || len(progress.Goals[0].Accepted) != 1 || len(progress.Goals[0].Open) != 0 {
				t.Fatalf("принятое свидетельство потеряно: %s; %+v; %v", message, progress, err)
			}
			archive := reviewGit(t, s.tree, "rev-parse", "--path-format=absolute", "--git-path", "devkit/review-audit-archives")
			archives, err := filepath.Glob(filepath.Join(archive, filepath.Base(s.audit)+".previous-*"))
			if err != nil || len(archives) != 1 {
				t.Fatalf("ожидалась одна запись переноса, получены %v, %v", archives, err)
			}
		})
	}
}

func TestRunReviewAssignmentUsesNarrowPromptAndExitEvent(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	kit := os.Getenv("DEVKIT_HOME")
	writeProfile(t, kit, "helper", `[delegate]
mode = "cli"
command = ["/bin/sh", "-c", "test -n \"$DEVKIT_REVIEW_ASSIGNMENT\" || exit 6; printf '%s' \"$1\"; exit 9", "sh", "{prompt}"]

[hooks]

[quota]
`)
	writeMachine(t, kit, "enabled = [\"helper\"]\ndefault = \"helper\"\n\n[helper]\nmini = \"cheap\"\nbase = \"cheap\"\npro = \"strong\"\nmax = \"strong\"\n")
	path, err := s.assign("test", "editor", "helper", "")
	if err != nil {
		t.Fatal(err)
	}
	direct, err := reviewHelperPrompt(loadJob(t, s, path))
	if err != nil {
		t.Fatal(err)
	}
	// Поручение само служит входом модели. Проверяем адресованные ей
	// инструкции отдельно от данных задачи и от сообщения об исходе CLI.
	instructions, _, found := strings.Cut(direct, "\n{")
	if !found {
		t.Fatal("поручение без формы")
	}
	for _, clause := range []string{
		"сразу передай ведущему каждый подтверждённый блокирующий дефект",
		"повторных уведомлений и запросов статуса",
		"в итоговом ответе вместе с уже переданными",
		"уже видимые в этой сессии инструкции",
		"заново открой нужные строки первоисточника",
	} {
		if !strings.Contains(strings.Join(strings.Fields(instructions), " "), clause) {
			t.Errorf("в поручении отсутствует условие %q", clause)
		}
	}
	t.Setenv(runDepthEnv, "1")
	t.Setenv(runRoleEnv, roleReview)
	t.Setenv(taskEnv, s.id)
	var out bytes.Buffer
	code, err := cmdRun(s.board, s.id, roleReview, "", s.tree, path, &out, &out)
	if err != nil || code != 9 || strings.Count(out.String(), direct) != 1 ||
		strings.Contains(out.String(), "Тело определения review-") {
		t.Fatalf("узкое делегирование: %d %v\n%s", code, err, &out)
	}
	progress, err := s.resume("editor")
	if err != nil {
		t.Fatal(err)
	}
	testGoal := progress.Goals[2]
	if testGoal.Assignment != "" || len(testGoal.Open) != 1 || !strings.Contains(testGoal.Open[0].Reason, "код 9") {
		t.Fatalf("событие выхода не открыло цель: %+v", testGoal)
	}
	if _, err := os.Stat(stage.Path(kit, stage.MainRoot(s.tree), s.id)); !os.IsNotExist(err) {
		t.Fatalf("помощник открыл этап ревью: %v", err)
	}
}

func TestReviewWorkGatesCleanUntilEveryGoalIsAccepted(t *testing.T) {
	s, plan, base := reviewWorkFixture(t)
	scope, err := s.scope(base)
	if err != nil {
		t.Fatal(err)
	}
	gate := func(open bool) {
		t.Helper()
		err := reviewaudit.CheckDelegatedReview(s.tree, s.id, scope)
		if open != (err != nil) {
			t.Fatalf("open=%t: %v", open, err)
		}
	}
	gate(true)
	lost := startReviewJob(t, s, "contract", "lost", "")
	if err := s.finish(lost, "обрыв"); err != nil {
		t.Fatal(err)
	}
	gate(true)
	for _, g := range plan.Goals {
		job := startReviewJob(t, s, g.ID, "replacement", "")
		r := reviewReply{}
		for i := range job.Review.Checks {
			r.Results = append(r.Results, reviewResult(job, i, "pass"))
		}
		replyReviewJob(t, s, job, r)
		if _, err := s.accept(job, "editor", ""); err != nil {
			t.Fatal(err)
		}
	}
	gate(false)
	job := startReviewJob(t, s, "test", "check-again", "проверить исход на другой машине")
	gate(true)
	if err := s.cancel(job, "editor", "вторая машина недоступна"); err != nil {
		t.Fatal(err)
	}
	gate(true)
	job = startReviewJob(t, s, "test", "replacement", "")
	replyReviewJob(t, s, job, reviewReply{Results: []reviewFinding{reviewResult(job, 0, "pass")}})
	if _, err := s.accept(job, "editor", ""); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(s.tree, "docs/tasks"), "T-001.md", "# Задача\n\n## DoD\n\nРезультат.\n\n## Ревью\n\nЧисто.\n")
	reviewGit(t, s.tree, "commit", "-qam", "verdict")
	scope, err = s.scope(base)
	if err != nil {
		t.Fatal(err)
	}
	gate(false)
}

func TestReviewWorkRefusesToUseUnignoredDirectory(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	writeFile(t, s.tree, ".gitignore", "")
	if _, err := s.resume("editor"); err == nil || !strings.Contains(err.Error(), "doctor --fix") {
		t.Fatalf("жду указание на отсутствующее исключение: %v", err)
	}
}

func TestReviewWorkRequiresTaskInProgressOrCheck(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	writeFile(t, filepath.Join(s.tree, "docs"), "TASKS.md", sampleBoard)
	if _, err := openReviewStore(s.tree, s.id); err == nil || !strings.Contains(err.Error(), "вне In progress и Check") {
		t.Fatalf("запуск для очереди без допуска: %v", err)
	}
}

func TestReviewWorkRejectsStaleOrMissingEvidence(t *testing.T) {
	s, _, base := reviewWorkFixture(t)
	job := startReviewJob(t, s, "test", "helper", "")
	for _, tc := range []struct{ source, version, reason string }{
		{"code.go:3", base, "версия доказательства"},
		{"base:code.go:3", base, "строка из доказательства"},
		{"code.go:30", job.Review.Scope.HeadSHA, "строка из доказательства"},
	} {
		result := reviewResult(job, 0, "pass")
		result.Evidence[0].Source, result.Evidence[0].Version = tc.source, tc.version
		replyReviewJob(t, s, job, reviewReply{Results: []reviewFinding{result}})
		if _, err := s.accept(job, "editor", ""); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Fatalf("%s: %v", tc.source, err)
		}
	}
}

func TestReviewWorkConflictingEvidenceReopensAcceptedDependent(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	job := startReviewJob(t, s, "contract", "helper", "")
	first := reviewResult(job, 0, "pass")
	replyReviewJob(t, s, job, reviewReply{Results: []reviewFinding{first, reviewResult(job, 1, "pass")}})
	if _, err := s.accept(job, "editor", ""); err != nil {
		t.Fatal(err)
	}
	child := startReviewJob(t, s, "consumer", "first-dependent", "")
	replyReviewJob(t, s, child, reviewReply{Results: []reviewFinding{reviewResult(child, 0, "pass")}})
	if _, err := s.accept(child, "editor", ""); err != nil {
		t.Fatal(err)
	}
	recheck := startReviewJob(t, s, "contract", "another-helper", "противоречие")
	other := reviewResult(recheck, 0, "pass")
	other.Evidence[0].Observation = "смежная проверка прочла другой контракт"
	replyReviewJob(t, s, recheck, reviewReply{Results: []reviewFinding{other, reviewResult(recheck, 1, "pass")}})
	if _, err := s.accept(recheck, "editor", ""); err != nil {
		t.Fatal(err)
	}
	progress, err := s.resume("editor")
	if err != nil {
		t.Fatal(err)
	}
	if len(progress.Goals[0].Open) != 1 || len(progress.Goals[0].Open[0].Conflict) != 2 ||
		progress.Goals[0].Open[0].Conflict[0].Evidence[0] != first.Evidence[0] {
		t.Fatalf("первое доказательство потеряно: %+v", progress.Goals[0])
	}
	if len(progress.Goals[1].Accepted) != 0 || len(progress.Goals[1].Open) != 1 {
		t.Fatalf("зависимый результат не переоткрыт: %+v", progress.Goals[1])
	}
}

func TestReviewWorkSealRefusesAcceptedDefect(t *testing.T) {
	s, p, _ := reviewWorkFixture(t)
	for _, goal := range p.Goals {
		job := startReviewJob(t, s, goal.ID, "helper", "")
		reply := reviewReply{}
		for i := range job.Review.Checks {
			outcome := "pass"
			if goal.ID == "test" {
				outcome = "defect"
			}
			reply.Results = append(reply.Results, reviewResult(job, i, outcome))
		}
		replyReviewJob(t, s, job, reply)
		if _, err := s.accept(job, "editor", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cmdReviewWork([]string{"seal", s.id, "--owner", "editor"}, s.tree); err == nil ||
		!strings.Contains(err.Error(), "дефект") {
		t.Fatalf("запечатывание пропустило дефект: %v", err)
	}
}

func singleReviewQuestion(t *testing.T) (reviewStore, reviewAssignment, string) {
	t.Helper()
	plan := reviewWorkPlan{Owner: "editor", Author: "author", Goals: []reviewGoal{{
		ID: "page-size", Question: "Как передаётся размер страницы от настройки до выдачи списка?",
		Read: []string{"code.go"}, Verification: []string{"Проследить размер до потребителя списка"},
		ReturnIf: []string{"Неясно, кто задаёт верхнюю границу"},
		Checks:   []reviewCheck{{Rule: "TEST-001"}},
	}}}
	s, _, base := reviewWorkFixtureWithPlan(t, &plan)
	return s, startReviewJob(t, s, "page-size", "helper", ""), base
}

func TestReviewWorkReportsFindingsAndGapsFromReadOnlyAnswer(t *testing.T) {
	s, job, _ := singleReviewQuestion(t)
	result := reviewResult(job, 0, "pass")
	answer := map[string]any{
		"attempt":    job.Review.Attempt,
		"assessment": "Значение по умолчанию объявлено, верхняя граница в вызывающем коде не проверена.",
		"results":    []reviewFinding{result},
		"findings": []map[string]any{{
			"finding":  "Операция объявляет значение по умолчанию как константу.",
			"evidence": result.Evidence,
		}},
		"gaps": []string{"Проверить, где вызывающий код ограничивает размер."},
	}
	resultPath := job.Assignment.Write[0]
	if err := writeReviewJSON(resultPath, answer); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(job, "получен ответ из сессии с доступом на чтение"); err != nil {
		t.Fatal(err)
	}
	jobPath := s.jobPath(job.Review.Attempt)
	if _, err := cmdReviewWork([]string{"accept", jobPath, "--owner", "editor"}, s.tree); err != nil {
		t.Fatal(err)
	}

	body, err := cmdReviewWork([]string{"resume", s.id, "--owner", "editor"}, s.tree)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"common-architecture:ARCH-001", "Операция объявляет значение",
		"Проверить, где вызывающий код ограничивает размер.", job.Review.Scope.HeadSHA} {
		if !strings.Contains(body, want) {
			t.Fatalf("resume не содержит %q: %s", want, body)
		}
	}
	if strings.Contains(body, "common-tests:TEST-001") {
		t.Fatalf("порученное по уникальному короткому ключу правило попало в остаток: %s", body)
	}
	reply, err := os.ReadFile(filepath.Join(s.dir, job.Review.Attempt+".collected.json"))
	if err != nil || !strings.Contains(string(reply), "Значение по умолчанию объявлено") {
		t.Fatalf("ответ на вопрос потерян: %s %v", reply, err)
	}
	progress, err := s.resume("editor")
	if err != nil || len(progress.Goals[0].Accepted) != 1 || len(progress.Goals[0].Open) != 0 {
		t.Fatalf("формальная проверка должна сохраниться: %+v %v", progress, err)
	}
	if err := reviewaudit.CheckDelegatedReview(s.tree, s.id, job.Review.Scope); err == nil ||
		!strings.Contains(err.Error(), "остались находки или вопросы") {
		t.Fatalf("неразобранные находки должны удерживать итог: %v", err)
	}
	resolve := func(owner, item, source, reason string) error {
		_, err := cmdReviewWork([]string{"resolve", jobPath, "--owner", owner,
			"--item", item, "--source", source, "--reason", reason}, s.tree)
		return err
	}
	if err := resolve("helper", "1", "code.go:3", "Подтверждено объявление константы"); err == nil {
		t.Fatal("помощник не должен закрывать разбор ведущего")
	}
	if _, err := cmdReviewWork([]string{"resolve", jobPath, "--owner", "editor", "--reason", "ок"}, s.tree); err == nil {
		t.Fatal("требуются отдельный пункт и свидетельство")
	}
	if err := resolve("editor", "1", "code.go:40", "Подтверждено объявление константы"); err == nil {
		t.Fatal("несуществующий источник не подтверждает решение")
	}
	if err := resolve("editor", "1", "code.go:1", "ок"); err == nil ||
		!strings.Contains(err.Error(), "evidence общего аудита") {
		t.Fatalf("пункт закрыт по имеющейся строке без разбора в аудите: %v", err)
	}
	var audit reviewaudit.Report
	if err := readReviewJSON(s.audit, &audit); err != nil {
		t.Fatal(err)
	}
	const firstReason = "Подтверждено объявление константы"
	const secondReason = "Объявление константы ограничивает значение"
	recordResolution := func(number int, question, reason string) {
		t.Helper()
		for i, rule := range audit.Rules {
			if rule.ID == "common-architecture:ARCH-001" {
				audit.Rules[i].Applicability = "applicable"
				audit.Rules[i].Evidence = append(rule.Evidence, reviewaudit.Evidence{
					Object: question, Location: "code.go:3", Observation: reason, Result: "checked",
					FollowUps: []reviewaudit.FollowUpReference{{Attempt: job.Review.Attempt, Item: number, Question: question}},
				})
				if err := writeReviewJSON(s.audit, audit); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("в аудите нет правила ARCH-001")
	}
	recordResolution(1, "Операция объявляет значение по умолчанию как константу.", firstReason)
	if err := resolve("editor", "1", "code.go:3", "ок"); err == nil {
		t.Fatal("записанный вывод заменён произвольной репликой")
	}
	if err := resolve("editor", "1", "code.go:3", firstReason); err != nil {
		t.Fatal(err)
	}
	if err := reviewaudit.CheckDelegatedReview(s.tree, s.id, job.Review.Scope); err == nil ||
		!strings.Contains(err.Error(), "пункт 2") {
		t.Fatalf("закрытие находки скрыло открытый вопрос: %v", err)
	}
	if err := resolve("editor", "2", "code.go:3", firstReason); err == nil {
		t.Fatal("свидетельство одного пункта закрыло другой пункт")
	}
	recordResolution(2, "Проверить, где вызывающий код ограничивает размер.", secondReason)
	if err := resolve("editor", "2", "code.go:3", secondReason); err != nil {
		t.Fatal(err)
	}
	if err := reviewaudit.CheckDelegatedReview(s.tree, s.id, job.Review.Scope); err != nil {
		t.Fatalf("разбор закрыт без повторной проверки принятого результата: %v", err)
	}
}

func TestReviewWorkKeepsRemainingAfterAllFormalResults(t *testing.T) {
	s, job, _ := singleReviewQuestion(t)
	replyReviewJob(t, s, job, reviewReply{
		Results:   []reviewFinding{reviewResult(job, 0, "pass")},
		Remaining: "Не сверены верхняя граница и вызывающий код.",
	})
	if _, err := s.accept(job, "editor", ""); err != nil {
		t.Fatal(err)
	}
	if err := reviewaudit.CheckDelegatedReview(s.tree, s.id, job.Review.Scope); err == nil ||
		!strings.Contains(err.Error(), "остались находки или вопросы") {
		t.Fatalf("полный список results скрыл открытый остаток: %v", err)
	}
	if _, err := s.assign("page-size", "editor", "helper", ""); err == nil ||
		!strings.Contains(err.Error(), "нет подходящих подпроверок") {
		t.Fatalf("уже доказанная подпроверка назначена повторно: %v", err)
	}
}

func TestReviewWorkRejectsDuplicateAliasesBeforeIssuingOrAccepting(t *testing.T) {
	s, job, _ := singleReviewQuestion(t)
	const duplicateGoal = "same-test"
	state, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	duplicate := state.Plan.Goals[0]
	duplicate.ID = duplicateGoal
	duplicate.Checks = []reviewCheck{{Rule: "common-tests:TEST-001"}}
	state.Plan.Goals = append(state.Plan.Goals, duplicate)
	if err := s.register(&state); err == nil || !strings.Contains(err.Error(), "повторяется") {
		t.Fatalf("новый план разрешил раздать одно правило дважды: %v", err)
	}

	var report reviewaudit.Report
	if err := readReviewJSON(s.audit, &report); err != nil {
		t.Fatal(err)
	}
	report.Delegation.Goals = append(report.Delegation.Goals, reviewaudit.DelegationGoal{
		ID: duplicateGoal, Checks: duplicate.Checks,
	})
	if err := writeReviewJSON(s.audit, report); err != nil {
		t.Fatal(err)
	}
	if err := writeReviewJSON(s.statePath(), state); err != nil {
		t.Fatal(err)
	}
	if _, err := s.assign(duplicateGoal, "editor", "second", ""); err == nil || !strings.Contains(err.Error(), "refresh с --plan") {
		t.Fatalf("старый план повторно выдал действующее поручение: %v", err)
	}
	replyReviewJob(t, s, job, reviewReply{Results: []reviewFinding{reviewResult(job, 0, "pass")}})
	if _, err := s.accept(job, "editor", ""); err == nil || !strings.Contains(err.Error(), "повторяется") {
		t.Fatalf("старый противоречивый план принял ответ: %v", err)
	}
	if err := reviewaudit.CheckDelegatedReview(s.tree, s.id, job.Review.Scope); err == nil ||
		!strings.Contains(err.Error(), "повторяется") {
		t.Fatalf("ворота не распознали повтор в старом плане: %v", err)
	}

	receipt, err := reviewaudit.RefreshAudit(s.tree, s.audit, s.id, job.Review.Scope.BaseSHA, "")
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncat <<'RECEIPT'\n" + string(body) + "\nRECEIPT\n"
	if err := os.WriteFile(filepath.Join(bin, "taskctl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	corrected := state.Plan
	corrected.Goals = corrected.Goals[:1]
	if _, err := s.refresh("editor", job.Review.Scope.BaseSHA, &corrected); err != nil {
		t.Fatalf("не удаётся снять повтор на прежнем SHA: %v", err)
	}
	if _, err := s.assign(job.Review.Goal, "editor", "second", ""); err != nil {
		t.Fatalf("исправленный план на прежнем SHA не выдаёт поручение: %v", err)
	}
}

func TestReviewWorkRefreshRequiresEquivalentFollowUpInputs(t *testing.T) {
	for _, tc := range []struct {
		name, kind                                                           string
		changedInput, contract, replan, noDependencies, metadataOnly, retain bool
	}{
		{name: "original finding source changed", kind: "finding", changedInput: true},
		{name: "known inputs unchanged", kind: "finding", retain: true},
		{name: "source of declared contract changed", kind: "gap", contract: true, changedInput: true},
		{name: "plan contract changed", kind: "gap", contract: true, replan: true},
		{name: "no dependency boundary for new code", kind: "gap", noDependencies: true},
		{name: "same code without dependency declaration", kind: "gap", noDependencies: true, metadataOnly: true, retain: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, job, base := singleReviewQuestion(t)
			writeFile(t, s.tree, "limits.go", "package sample\n\nconst limit = 10\n")
			reviewGit(t, s.tree, "add", "limits.go")
			reviewGit(t, s.tree, "commit", "-qm", "limits")
			previous, err := s.scope(base)
			if err != nil {
				t.Fatal(err)
			}
			old, err := s.load()
			if err != nil {
				t.Fatal(err)
			}
			old.Scope = previous
			if tc.contract {
				old.Plan.Goals[0].Contracts = []assignmentInput{{
					Source: "limits.go:3", Version: previous.HeadSHA, Observation: "Предел 10.",
				}}
			}
			question := "Проверить, что размер по умолчанию входит в диапазон."
			reason := "Размер 1 допустим при пределе 10."
			var audit reviewaudit.Report
			if err := readReviewJSON(s.audit, &audit); err != nil {
				t.Fatal(err)
			}
			var dependencies []string
			if !tc.noDependencies {
				dependencies = []string{"code.go"}
			}
			for i, rule := range audit.Rules {
				if rule.ID == "common-architecture:ARCH-001" {
					audit.Rules[i].Applicability = "applicable"
					audit.Rules[i].Evidence = []reviewaudit.Evidence{{
						Object: "размер страницы", Location: "code.go:3", Observation: reason, Result: "checked",
						FollowUps:    []reviewaudit.FollowUpReference{{Attempt: job.Review.Attempt, Item: 1, Question: question}},
						Dependencies: dependencies,
					}}
				}
			}
			item := reviewaudit.DelegationFollowUpItem{Kind: tc.kind, Text: question, Dependencies: dependencies,
				Resolution: []reviewaudit.DelegationEvidence{{Source: "code.go:3", Version: previous.HeadSHA, Observation: reason}},
			}
			if tc.kind == "finding" {
				item.Evidence = []reviewaudit.DelegationEvidence{{Source: "limits.go:3", Version: previous.HeadSHA, Observation: "Предел 10."}}
			}
			switch {
			case tc.changedInput:
				writeFile(t, s.tree, "limits.go", "package sample\n\nconst limit = 0\n")
				reviewGit(t, s.tree, "commit", "-qam", "change limit")
			case tc.metadataOnly:
				reviewGit(t, s.tree, "commit", "--allow-empty", "-qm", "record unchanged code")
			default:
				writeFile(t, s.tree, "unrelated.go", "package sample\n")
				reviewGit(t, s.tree, "add", "unrelated.go")
				reviewGit(t, s.tree, "commit", "-qm", "unrelated file")
			}
			current, err := s.scope(base)
			if err != nil {
				t.Fatal(err)
			}
			audit.HeadSHA, audit.CodeHash = current.HeadSHA, current.CodeHash
			if err := writeReviewJSON(s.audit, audit); err != nil {
				t.Fatal(err)
			}
			plan := old.Plan
			if tc.replan {
				plan.Goals = slices.Clone(old.Plan.Goals)
				plan.Goals[0].Contracts = []assignmentInput{{
					Source: "limits.go:3", Version: current.HeadSHA, Observation: "Предел применяется после преобразования.",
				}}
			}
			next := reviewWorkState{Scope: current, Plan: plan, FollowUps: map[string]reviewFollowUp{
				job.Review.Attempt: {DelegationFollowUp: reviewaudit.DelegationFollowUp{
					Attempt: job.Review.Attempt, Goal: job.Review.Goal, HeadSHA: previous.HeadSHA,
					Items: []reviewaudit.DelegationFollowUpItem{item},
				}},
			}}
			s.refreshFollowUps(&next, old)
			found := next.FollowUps[job.Review.Attempt].Items[0]
			if found.Text != question || !slices.Equal(found.Evidence, item.Evidence) {
				t.Fatalf("пропал исходный пункт: %+v", found)
			}
			if !tc.retain && len(found.Resolution) != 0 {
				t.Fatalf("решение перенесено без эквивалентных входов: %+v", found)
			}
			if tc.retain && (len(found.Resolution) != 1 || found.Resolution[0].Version != current.HeadSHA) {
				t.Fatalf("решение открыто при неизменных входах: %+v", found)
			}
		})
	}
}

func TestReviewWorkRetriesAnInvalidCitationWithoutLosingOriginalReply(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	job := startReviewJob(t, s, "contract", "helper", "")
	draft := filepath.Join(s.dir, "draft.go")
	writeFile(t, s.dir, "draft.go", "package draft\n")
	rel, err := filepath.Rel(s.tree, draft)
	if err != nil {
		t.Fatal(err)
	}
	reply := reviewReply{Assessment: "Проверены две границы операции.",
		Results: []reviewFinding{reviewResult(job, 0, "pass"), reviewResult(job, 1, "pass")}}
	const rule = "common:RULES.architecture.md:3"
	reply.Results[0].Evidence[0] = assignmentInput{
		Source: rule, Version: reviewaudit.AssignmentEvidenceVersion(job.Review.Scope, rule), Observation: "Граница из общего правила.",
	}
	reply.Results[1].Evidence[0].Source = filepath.ToSlash(rel) + ":1"
	replyReviewJob(t, s, job, reply)
	replyPath := s.replyPath(job.Review.Attempt)
	original, err := os.ReadFile(replyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.accept(job, "editor", ""); err == nil || !strings.Contains(err.Error(), "draft.go") {
		t.Fatalf("незакоммиченный источник принят: %v", err)
	}
	progress, err := s.resume("editor")
	if err != nil {
		t.Fatal(err)
	}
	g := progress.Goals[0]
	if g.Reply != replyPath || g.Assignment == "" || g.RejectedReply == "" || !strings.Contains(g.ReplyError, "draft.go") {
		t.Fatalf("адрес исправления ответа потерян: %+v", g)
	}
	saved, err := os.ReadFile(g.RejectedReply)
	if err != nil || !bytes.Equal(saved, original) {
		t.Fatalf("архив не сохранил первоначальный ответ: %s %v", saved, err)
	}
	reply.Results[1].Evidence[0] = reviewResult(job, 1, "pass").Evidence[0]
	replyReviewJob(t, s, job, reply)
	if _, err := s.accept(job, "editor", ""); err != nil {
		t.Fatal(err)
	}
	progress, err = s.resume("editor")
	if err != nil {
		t.Fatal(err)
	}
	g = progress.Goals[0]
	if len(g.Accepted) != 2 || g.Accepted[0].Evidence[0].Source != rule ||
		g.Accepted[0].Evidence[0].RuleLineHash == "" || g.Accepted[1].Evidence[0].Source != "code.go:3" {
		t.Fatalf("повторная подача потеряла корректные свидетельства: %+v", g)
	}
	var collected reviewReply
	if err := readReviewJSON(g.Accepted[0].Source, &collected); err != nil || collected.Assessment != reply.Assessment {
		t.Fatalf("потерян ответ на общий вопрос: %+v %v", collected, err)
	}
}

func TestReviewWorkKeepsUnknownDependencyAfterFormalRetry(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	first := startReviewJob(t, s, "contract", "first", "")
	const condition = "Уточнить, откуда подключается обработчик ошибки."
	replyReviewJob(t, s, first, reviewReply{
		Results:             []reviewFinding{reviewResult(first, 0, "pass"), reviewResult(first, 1, "pass")},
		UnknownDependencies: []string{condition},
	})
	if _, err := s.accept(first, "editor", ""); err != nil {
		t.Fatal(err)
	}
	legacy, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	legacy.FollowUps = nil
	if err := writeReviewJSON(s.statePath(), legacy); err != nil {
		t.Fatal(err)
	}
	retry := startReviewJob(t, s, "contract", "second", "")
	replyReviewJob(t, s, retry, reviewReply{
		Results: []reviewFinding{reviewResult(retry, 0, "pass"), reviewResult(retry, 1, "pass")},
	})
	if _, err := s.accept(retry, "editor", ""); err != nil {
		t.Fatal(err)
	}
	progress, err := s.resume("editor")
	if err != nil {
		t.Fatal(err)
	}
	if len(progress.Goals[0].Accepted) != 2 || len(progress.FollowUps) != 1 || len(progress.FollowUps[0].Items) != 1 ||
		progress.FollowUps[0].Items[0].Text != condition || len(progress.FollowUps[0].Items[0].Resolution) != 0 {
		t.Fatalf("формальный повтор потерял условие ответа и результаты: %+v", progress)
	}
	if _, err := s.assign("consumer", "editor", "third", ""); err == nil || !strings.Contains(err.Error(), "зависимости contract") {
		t.Fatalf("потребитель назначен при открытой неизвестной зависимости: %v", err)
	}
	if err := reviewaudit.CheckDelegatedReview(s.tree, s.id, first.Review.Scope); err == nil ||
		!strings.Contains(err.Error(), "остались находки или вопросы") {
		t.Fatalf("неизвестная зависимость пропущена воротами: %v", err)
	}

	const reason = "Обработчик вызывается в подтверждённом модуле."
	var audit reviewaudit.Report
	if err := readReviewJSON(s.audit, &audit); err != nil {
		t.Fatal(err)
	}
	for i, rule := range audit.Rules {
		if rule.ID == "common-architecture:ARCH-001" {
			audit.Rules[i].Applicability = "applicable"
			audit.Rules[i].Evidence = []reviewaudit.Evidence{{
				Object: "обработчик", Location: "code.go:3", Observation: reason, Result: "checked",
				FollowUps:    []reviewaudit.FollowUpReference{{Attempt: first.Review.Attempt, Item: 1, Question: condition}},
				Dependencies: []string{"code.go"},
			}}
		}
	}
	if err := writeReviewJSON(s.audit, audit); err != nil {
		t.Fatal(err)
	}
	if err := s.resolve(first, "editor", 1, []string{"code.go:3"}, reason); err != nil {
		t.Fatal(err)
	}
	if _, err := s.assign("consumer", "editor", "third", ""); err != nil {
		t.Fatalf("проверенная зависимость продолжает удерживать поручение: %v", err)
	}
}

func TestReviewWorkDoesNotAssignAmbiguousLegacyShortRule(t *testing.T) {
	s, _, base := reviewWorkFixture(t)
	writeFile(t, s.tree, "docs/STYLEGUIDE.md", "# Стиль\n\n- **TEST-001.** Местное правило.\n")
	reviewGit(t, s.tree, "add", "docs/STYLEGUIDE.md")
	reviewGit(t, s.tree, "commit", "-qm", "ambiguous rule")
	state, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	state.Scope, err = s.scope(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reviewaudit.Create(s.tree, s.audit, s.id, base, true); err != nil {
		t.Fatal(err)
	}
	var audit reviewaudit.Report
	if err := readReviewJSON(s.audit, &audit); err != nil {
		t.Fatal(err)
	}
	audit.Delegation = &reviewaudit.DelegationRecord{Round: state.Round, Goals: state.Plan.delegationGoals()}
	if err := writeReviewJSON(s.audit, audit); err != nil {
		t.Fatal(err)
	}
	if err := writeReviewJSON(s.statePath(), state); err != nil {
		t.Fatal(err)
	}
	if _, err := s.assign("test", "editor", "new", ""); err == nil || !strings.Contains(err.Error(), "неоднозначное правило TEST-001") {
		t.Fatalf("выдано поручение с неоднозначным именем: %v", err)
	}
}

func TestReviewWorkMissingLegacyDependencyReplyRequiresNewRound(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	job := startReviewJob(t, s, "contract", "helper", "")
	const condition = "Нужно найти обработчик отказа."
	replyReviewJob(t, s, job, reviewReply{UnknownDependencies: []string{condition}})
	if _, err := s.accept(job, "editor", ""); err != nil {
		t.Fatal(err)
	}
	legacy, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	legacy.FollowUps = nil
	if err := writeReviewJSON(s.statePath(), legacy); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dir, job.Review.Attempt+".collected.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.resume("editor"); err == nil || !strings.Contains(err.Error(), condition) ||
		!strings.Contains(err.Error(), "review-work init") {
		t.Fatalf("неизвестная зависимость пропала вместе с архивом: %v", err)
	}
	if _, err := s.assign("contract", "editor", "second", ""); err == nil ||
		!strings.Contains(err.Error(), "не удалось восстановить связь") {
		t.Fatalf("разрешено продолжить без источника старого условия: %v", err)
	}
}
