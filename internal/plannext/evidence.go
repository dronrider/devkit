package plannext

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/rehearsal"
	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/trace"
)

func (s *task) step(step plans.Stage) outcome {
	if !trace.Known(step.Trace) {
		return transition(Stopped, "unknown_trace", "Нет проверяющего следа "+step.Trace+".", "Исправить trace в плане задачи.")
	}
	if step.By == "субагент" && step.Trace == trace.WordWord {
		return transition(Stopped, "proof_unavailable", "Для субагента нужен проверяемый след.", "Указать способ проверки этапа в сохранённом плане.")
	}
	if step.By == "человек" {
		return transition(Question, "human_acceptance", "Этап «"+step.Title+"» ждёт человека.", "Получить решение в разговоре задачи.")
	}
	if step.Trace == trace.WordPush {
		return s.publication()
	}
	if step.Trace == trace.WordVerify {
		if result, found := s.publishedRelease(false); found && !result.passed {
			return result
		}
	}
	if op, ok := s.operation(step); ok && operationTrace(step.Trace) && step.Trace != trace.WordDeploy {
		return op
	}
	proof := s.evidence(step)
	if !proof.passed && proof.state == Ready {
		if wait := s.workerWait(step); wait.state != "" {
			return wait
		}
	}
	if proof.passed || proof.state != Ready {
		return proof
	}
	if step.Confirm != plans.ConfirmAuto && step.Confirm != plans.ConfirmManual {
		return transition(Stopped, "invalid_confirm", "Неизвестное правило подтверждения этапа.", "Уточнить confirm в плане задачи.")
	}
	if step.Confirm == plans.ConfirmManual && !s.autonomous {
		if op, ok := s.operation(step); !ok || op.state != Ready {
			return transition(Question, "manual_confirmation", "Для этапа «"+step.Title+"» нужно подтверждение запуска.", "Получить и записать ответ человека.")
		}
	}
	if s.subject != "" && proof.subject == nil {
		proof.subject = &Subject{Kind: "tree", Ref: s.subject}
	}
	return proof
}

func (s *task) workerWait(step plans.Stage) outcome {
	kind, _ := strings.CutPrefix(step.Trace, "stage:")
	switch step.Trace {
	case trace.WordReview:
		kind = stage.Review
	case trace.WordVerify:
		kind = stage.Verify
	}
	if !stage.IsWork(kind) {
		return outcome{}
	}
	rec, err := stage.Load(stage.Path(stage.Home(), s.root, s.id))
	if err != nil {
		return outcome{}
	}
	active, ok := rec.Live()
	if !ok || active.Kind != kind || active.Work == "" {
		return outcome{}
	}
	resume := "Дождаться результата исполнителя и сверить проверяемый след."
	if h := s.handoff; h != nil && h.Kind == kind && active.Work == h.Work && rec.Round(kind) == h.Round {
		if h.Cancelled || h.Returned != nil {
			return outcome{}
		}
		if taskhead.Alive(h.WorkerPID) {
			return transition(Waiting, "worker_running", "Исполнитель этапа «"+step.Title+"» ещё работает.", resume)
		}
	}
	if time.Since(active.Start) < 90*time.Second {
		return transition(Waiting, "worker_unverified", "Этап «"+step.Title+"» открыт, ожидается подтверждение исполнителя.", resume)
	}
	return outcome{}
}

func (s *task) operation(step plans.Stage) (outcome, bool) {
	op, ok := s.facts.Operations[step.Key]
	if !ok || op.Track != s.track() {
		return outcome{}, false
	}
	if (!operationTrace(step.Trace) || s.scope != "" && op.State != Question && op.State != Stopped && op.State != Waiting) && op.Tree != s.subject {
		return outcome{}, false
	}
	if op.State == Done || op.State == "skipped" {
		code := op.Code
		if op.State == "skipped" {
			code = "skip_" + code
		}
		return pass(code, op.Message), true
	}
	r := transition(op.State, op.Code, op.Message, op.Resume)
	r.request, r.subject = op.Request, op.Subject
	return r, true
}

func (s *task) evidence(step plans.Stage) outcome {
	resume := "Выполнить этап «" + step.Title + "» и подтвердить результат."
	ready := func(code, why string) outcome { return transition(Ready, code, why, resume) }
	if a := s.facts.Assignments[step.Key]; a != nil && codexRole(step) != "" {
		return s.assignedEvidence(step, a)
	}
	if s.exempt(step) {
		return pass("skip_exception", "В карточке записано исключение с причиной.")
	}
	if step.Trace == trace.WordDeploy {
		result, _ := s.publishedRelease(true)
		return result
	}
	if reportable(step) {
		if codexRole(step) != "" && hasCodexThread() && !completedStage(s, trace.StageKind(step.Trace)) {
			resume = "В Codex выполните agentctl plan dispatch " + s.id + " " + step.Key + ". Передайте поручение отдельному исполнителю."
		} else {
			resume = "После выполнения запишите итог: agentctl plan record " + s.id + " " + step.Key +
				" --progress <отпечаток> --outcome passed --note <результат>."
		}
		r, ok := s.facts.Results[step.Key]
		if ok && r.Track == s.track() && (r.Tree == "" || r.Tree == s.subject) {
			switch r.Outcome {
			case "passed":
				return pass("reported_result", "Исполнитель явно подтвердил результат.")
			case "started":
				return transition(Waiting, "step_running", "Начата работа над этапом «"+step.Title+"».", "Дождаться результата исполнителя и записать его.")
			case "failed":
				return ready("reported_failure", "Исполнитель сообщил о неудаче: "+r.Note)
			}
		}
		return ready("result_required", "Нужен явный результат этапа «"+step.Title+"».")
	}
	switch step.Trace {
	case trace.WordRehearsal:
		return s.rehearsalEvidence()
	case trace.WordTests, trace.WordRegcheck:
		return s.testEvidence(step)
	case trace.WordReview:
		if err := s.review(); err != nil {
			resume = "Запустите независимое ревью и запишите вердикт с актуальным аудитом."
			if codexRole(step) != "" && hasCodexThread() && !completedStage(s, stage.Review) {
				resume = "Выполните agentctl plan dispatch " + s.id + " " + step.Key + " для независимого ревью."
			}
			return ready("review_required", err.Error())
		}
	case trace.WordMerged:
		if !s.merged() {
			return transition(Ready, "merge_required", "Слияние ветки не подтверждено.", "Сверить ворота и продолжить через shipctl merge "+s.id+".")
		}
	case trace.WordVerify:
		if s.section != "check" {
			return transition(Waiting, "check_pending", "Проверка ждёт перевода задачи в Check.", "Сверить выпуск и состояние доски.")
		}
		if err := s.verify(); err != nil {
			return ready("verification_required", err.Error())
		}
		if s.accept == "agent" {
			return transition(Ready, "close_required", "Независимая проверка подтверждена.", "Закрыть задачу командой taskctl close "+s.id+".")
		}
	default:
		if verdict, why := trace.Check(step.Trace, s.ctx); verdict != trace.Have {
			return ready("trace_required", why)
		}
	}
	return pass("confirmed", "Результат этапа подтверждён.")
}

func (s *task) publication() outcome {
	record, err := publication.FindForTask(s.root, s.id, s.head)
	if err != nil {
		return transition(Stopped, "publication_invalid", err.Error(), "Сверить сохранённую запись публикации.")
	}
	if record != nil {
		return pass("publication_confirmed", "Origin принял зафиксированный состав "+record.PublishedSHA+".")
	}
	r, err := publication.CurrentRequest(s.root)
	if err != nil {
		return transition(Stopped, "publication_invalid", err.Error(), "Сверить сохранённый запрос публикации.")
	}
	resume := "Подготовить или продолжить отправку командой shipctl push."
	ready := transition(Ready, "publication_required", "Для задачи ещё нет подтверждённой публикации.", resume)
	if r == nil || !slices.Contains(r.Commits, s.head) {
		return ready
	}
	if !r.Matches(s.root) {
		return ready
	}
	subject := &Subject{Kind: "publication", Ref: r.ID}
	switch r.Answer {
	case "yes":
		ready.subject = subject
		return ready
	case "no":
		return transition(Stopped, "publication_denied", "Пользователь отклонил публикацию этого состава.", "Чтобы заново запросить согласие на тот же состав, вызвать shipctl push --renew.")
	default:
		q := transition(Question, "publication_confirmation", r.Text, "Ответить новой репликой «да» или «нет» на указанный состав.")
		q.subject, q.request = subject, &Request{Kind: "publication", Ref: r.ID}
		return q
	}
}

func (s *task) rehearsalEvidence() outcome {
	if s.head == "" {
		return transition(Stopped, "rehearsal_version_missing", "Нет рабочего дерева задачи и подтверждённого коммита слияния для сверки обкатки.", "Сверить рабочее дерево и запись слияния в карточке.")
	}
	if s.hasTaskTree && !taskform.Exception(s.ctx.Doc, taskform.GateRehearsal) {
		// При возврате из Check ветка наследует карточку прошлого круга.
		if s.section != "check" && len(taskform.LatestMergedShas(s.workBaseDoc)) > 0 {
			old, _, _ := taskform.RehearsalStamp(s.workBaseDoc)
			mark, _, ok := taskform.RehearsalStamp(s.ctx.Doc)
			if ok && mark == old {
				return transition(Ready, "rehearsal_previous_round", "Отметка обкатки осталась от предыдущего слияния.", "Обкатать текущий круг задачи.")
			}
		}
		committed, err := trace.CommittedSubject(s.ctx.LogRoot, s.head)
		if err != nil {
			return transition(Stopped, "tree_unavailable", err.Error(), "Сверить коммит рабочего дерева задачи.")
		}
		if committed != s.subject {
			return transition(Ready, "rehearsal_uncommitted", "В рабочем дереве есть изменения кода после коммита.", "Сохранить правки коммитом и повторить обкатку.")
		}
	}
	head, err := s.rehearsalCommit()
	if err != nil {
		return transition(Stopped, "rehearsal_merge_unverified", err.Error(), "Сверить состав и результат слияния в карточке.")
	}
	if err := rehearsal.FreshAt(s.ctx.LogRoot, s.id, s.ctx.Doc, s.ctx.Again, head); err != nil {
		return transition(Ready, "trace_required", err.Error(), "Повторить обкатку в дереве задачи.")
	}
	return pass("confirmed", "Результат этапа подтверждён.")
}

// Для чистого слияния в отметке стоит коммит ветки задачи. Код первого
// родителя мог приехать из параллельной задачи до самого слияния.
func (s *task) rehearsalCommit() (string, error) {
	if s.hasTaskTree {
		return s.head, nil
	}
	info, err := git(s.root, "show", "-s", "--format=%T %P", s.head)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(info)
	if len(fields) <= 2 {
		return s.head, nil
	}
	shas := taskform.LatestMergedShas(s.boardDoc)
	if len(fields) != 3 || len(shas) < 2 || !strings.HasPrefix(fields[2], shas[1]) {
		return "", fmt.Errorf("запись слияния не подтверждает второго родителя коммита %.12s", s.head)
	}
	if err := checkMergeTree(s.root, fields[0], fields[1], fields[2]); err != nil {
		return "", err
	}
	return fields[2], nil
}

// Повторяем слияние в голом репозитории. Из рабочего репозитория читаются
// только объекты, поэтому его конфигурация и шаблоны не запускают обработчики.
func checkMergeTree(root, tree, main, branch string) error {
	objects, err := git(root, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return fmt.Errorf("не удалось найти каталог объектов для сверки слияния: %w", err)
	}
	format, err := git(root, "rev-parse", "--show-object-format")
	if err != nil {
		return fmt.Errorf("не удалось определить формат объектов для сверки слияния: %w", err)
	}
	dir, err := os.MkdirTemp("", "rehearsal-merge-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), gitrun.DefaultTimeout)
	defer cancel()
	// Список окружения задан явно. В частности, GIT_CONFIG_PARAMETERS,
	// GIT_DIR и GIT_TEMPLATE_DIR из вызывающего процесса сюда не попадают.
	env := []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_CONFIG_HOME=" + dir,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file", "GIT_NO_LAZY_FETCH=1",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + strconv.Quote(objects),
	}
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env = dir, env
		return cmd.Output()
	}
	if _, err := run("init", "--bare", "--template=", "--object-format="+format); err != nil {
		return fmt.Errorf("не удалось создать временный репозиторий для сверки слияния: %w", err)
	}
	result, err := run("merge-tree", "--write-tree", main, branch)
	if err != nil {
		return fmt.Errorf("не удалось подтвердить чистое слияние %.12s и %.12s: %w", main, branch, err)
	}
	if strings.TrimSpace(string(result)) != tree {
		return fmt.Errorf("дерево слияния отличается от результата автоматического слияния %.12s и %.12s", main, branch)
	}
	return nil
}

func (s *task) testEvidence(step plans.Stage) outcome {
	if s.ctx.DocsBranch {
		return pass("skip_docs_only", "Изменения затрагивают только тексты.")
	}
	if s.subject == "" {
		return transition(Waiting, "task_tree_required", "Нет рабочего дерева проверяемой задачи.", "Подключить дерево задачи и прогнать проверки там.")
	}
	scope := s.testScope(step)
	run, err := trace.ReadScopedRunResult(s.authority, step.Trace, scope, s.subject)
	if err != nil {
		return transition(Stopped, "run_result_invalid", err.Error(), "Повторить прогон и сверить запись результата.")
	}
	if run == trace.RunPassed {
		if step.Trace == trace.WordTests && s.hasTaskTree {
			if verdict, why := trace.Check(step.Trace, s.ctx); verdict != trace.Have {
				return transition(Ready, "test_files_required", why, "Подготовить тест для правки.")
			}
		}
		return pass("test_passed", "Прогон на текущей версии зелёный.")
	}
	if !s.hasTaskTree {
		return transition(Stopped, "merged_evidence_missing", "Нет доказанного прогона для зафиксированной версии слияния.", "Сверить сохранённые результаты и состав слияния.")
	}
	if run == trace.RunFailed {
		return transition(Ready, "test_failed", "Прогон на текущей версии завершился ошибкой.", "Исправить результат и повторить прогон.")
	}
	resume := "Запустить тесты командой agentctl plan test " + s.id + " " + step.Key + " -- <команда теста>."
	if step.Trace == trace.WordRegcheck {
		if scope == "" {
			resume = "Прогнать regcheck в рабочем дереве этой задачи."
		} else {
			resume = "Прогнать agentctl plan test " + s.id + " " + step.Key + " -- regcheck -- <команда теста>."
		}
	}
	return transition(Ready, "test_result_missing", "Нет успешного прогона на текущей версии.", resume)
}

func completedStage(s *task, kind string) bool {
	item, ok := s.latestStage(kind)
	return ok && item.Ended() && item.Work != ""
}

func (s *task) latestStage(kind string) (stage.Stage, bool) {
	lines, pending := s.stageSources()
	for i := len(pending) - 1; i >= 0; i-- {
		item := pending[i]
		if item.Kind == kind {
			return item, true
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		item, _, ok := stage.ParseLine(lines[i])
		if ok && item.Kind == kind {
			return item, true
		}
	}
	return stage.Stage{}, false
}

func (s *task) stageSources() ([]string, []stage.Stage) {
	lines, pending := trace.StageSources(s.root, s.id)
	return s.withWorkStageLines(lines), pending
}

func (s *task) readStageSources() ([]string, []stage.Stage, error) {
	lines, pending, err := trace.ReadStageSources(s.root, s.id)
	return s.withWorkStageLines(lines), pending, err
}

func (s *task) withWorkStageLines(lines []string) []string {
	if s.ctx.Doc != s.boardDoc {
		lines = append(lines, taskform.SectionLines(s.ctx.Doc, taskform.Stages)...)
	}
	return lines
}

func (s *task) docFor(heading string) string {
	local := taskform.SectionLines(s.ctx.Doc, heading)
	base := taskform.SectionLines(s.workBaseDoc, heading)
	if s.ctx.Doc != s.boardDoc && !slices.Equal(local, base) {
		return s.ctx.Doc
	}
	return s.boardDoc
}

func (s *task) review() error {
	return s.validateReview(true)
}

func (s *task) validateReview(requireStage bool) error {
	if s.head == "" {
		return fmt.Errorf("нужно рабочее дерево для независимого ревью")
	}
	doc := s.docFor(taskform.Review)
	if len(trace.ReviewNotesOpen(doc)) > 0 {
		return fmt.Errorf("в ревью остались замечания без исхода")
	}
	if !trace.HasReviewLevel(doc) {
		return fmt.Errorf("нужно записать уровень ревью")
	}
	if !s.reviewCurrent(doc) {
		return fmt.Errorf("нет чистого вердикта независимого ревью на текущей версии")
	}
	if requireStage && !completedStage(s, stage.Review) {
		return fmt.Errorf("нет завершённого независимого этапа ревью")
	}
	audit, err := reviewaudit.Path(s.root, s.id, true)
	if err != nil {
		return err
	}
	if !s.hasTaskTree {
		current, err := trace.TreeSubject(s.root)
		if err != nil {
			return err
		}
		if current == s.subject {
			return reviewaudit.Validate(s.root, audit, s.id)
		}
		return reviewaudit.ValidateAt(s.root, audit, s.id, s.head)
	}
	local := filepath.Join(s.ctx.LogRoot, "docs", "tasks", filepath.Base(audit))
	if _, err := os.Stat(local); err == nil {
		if err := reviewaudit.Validate(s.ctx.LogRoot, local, s.id); err == nil {
			return nil
		}
	}
	return reviewaudit.Validate(s.ctx.LogRoot, audit, s.id)
}

func (s *task) reviewCurrent(doc string) bool {
	sha := trace.CleanReviewSHA(doc)
	if sha == "" {
		return false
	}
	same, err := trace.SameCodeBetween(s.ctx.LogRoot, s.id, sha, s.head)
	return err == nil && same
}

func (s *task) merged() bool {
	if branch, _ := trace.UnmergedTaskBranch(s.root, s.id); branch != "" {
		return false
	}
	shas := taskform.LatestMergedShas(s.boardDoc)
	if len(shas) == 0 {
		return false
	}
	// В строке слияния коммиты перечислены от нового к старому.
	newer := s.ctx.Main
	for _, sha := range shas {
		if _, err := git(s.root, "merge-base", "--is-ancestor", sha, newer); err != nil {
			return false
		}
		newer = sha
	}
	return true
}

func (s *task) verify() error {
	c := s.ctx
	if !trace.HasHeading(c.Doc, "Проверка") {
		c.Doc = s.boardDoc
	}
	lines, pending := s.stageSources()
	if err := trace.VerifyWithSources(c, lines, pending); err != nil {
		return err
	}
	if s.accept == "user" {
		return nil
	}
	return stage.VerifyCurrentRound(s.id, lines, pending)
}

func (s *task) exempt(step plans.Stage) bool {
	return step.Confirm == plans.ConfirmAuto && !operationTrace(step.Trace) && (trace.PlanException(s.ctx.Doc, step.Title, step.Key, step.Trace) ||
		trace.PlanException(s.boardDoc, step.Title, step.Key, step.Trace))
}
