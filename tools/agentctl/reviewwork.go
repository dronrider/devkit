package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/reviewaudit"
)

const reviewWorkDir = reviewaudit.DelegationDir
const reviewAssignmentEnv = "DEVKIT_REVIEW_ASSIGNMENT"
const unknownDependencyReason = "неизвестные зависимости: "
const collectedReplyMention = ". Частичный ответ: "

var reviewLabel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

type reviewCheck = reviewaudit.DelegationCheck

type reviewGoal struct {
	RequireClaims bool              `json:"require_claims,omitempty"`
	ID            string            `json:"id"`
	Question      string            `json:"question"`
	Read          []string          `json:"read"`
	Depends       []string          `json:"depends,omitempty"`
	Contracts     []assignmentInput `json:"contracts,omitempty"`
	Verification  []string          `json:"verification"`
	ReturnIf      []string          `json:"return_if"`
	Checks        []reviewCheck     `json:"checks"`
}

type reviewWorkPlan struct {
	Owner  string            `json:"owner"`
	Author string            `json:"author"`
	Facts  []assignmentInput `json:"facts,omitempty"`
	Goals  []reviewGoal      `json:"goals"`
}

type reviewAssignment struct {
	Version    int                   `json:"version"`
	Assignment workAssignment        `json:"assignment"`
	Review     reviewAssignmentScope `json:"review"`
}

type reviewAssignmentScope struct {
	RequireClaims bool                        `json:"require_claims,omitempty"`
	Task          string                      `json:"task"`
	Worktree      string                      `json:"worktree"`
	Author        string                      `json:"author"`
	Attempt       string                      `json:"attempt"`
	Goal          string                      `json:"goal"`
	Scope         reviewaudit.DelegationScope `json:"scope"`
	Checks        []reviewCheck               `json:"checks"`
	Recheck       string                      `json:"recheck,omitempty"`
}

type reviewFinding struct {
	Claims []reviewClaim `json:"claims,omitempty"`
	reviewCheck
	Outcome  string            `json:"outcome"`
	Evidence []assignmentInput `json:"evidence"`
}

type reviewObservation struct {
	Claims   []reviewClaim     `json:"claims,omitempty"`
	Finding  string            `json:"finding"`
	Evidence []assignmentInput `json:"evidence"`
}

type reviewReply struct {
	Attempt             string              `json:"attempt"`
	Assessment          string              `json:"assessment,omitempty"`
	Results             []reviewFinding     `json:"results"`
	Remaining           string              `json:"remaining,omitempty"`
	UnknownDependencies []string            `json:"unknown_dependencies,omitempty"`
	Findings            []reviewObservation `json:"findings,omitempty"`
	Gaps                []string            `json:"gaps,omitempty"`
}

type reviewFollowUp struct {
	reviewaudit.DelegationFollowUp
	Assignment string `json:"assignment"`
	Reply      string `json:"reply"`
}

type acceptedCheck struct {
	reviewFinding
	Source     string `json:"source"`
	Worker     string `json:"worker"`
	Resolution string `json:"resolution,omitempty"`
}

type activeReview struct {
	Delivered     bool             `json:"delivered,omitempty"`
	Job           reviewAssignment `json:"job"`
	Started       bool             `json:"started"`
	Exited        string           `json:"exited,omitempty"`
	RejectedReply string           `json:"rejected_reply,omitempty"`
	ReplyError    string           `json:"reply_error,omitempty"`
}

type reviewWorkState struct {
	Version   int                         `json:"version"`
	Task      string                      `json:"task"`
	Scope     reviewaudit.DelegationScope `json:"scope"`
	Round     string                      `json:"round"`
	BaseRef   string                      `json:"base_ref"`
	Plan      reviewWorkPlan              `json:"plan"`
	Active    map[string]activeReview     `json:"active"`
	Accepted  map[string]acceptedCheck    `json:"accepted"`
	Open      map[string]string           `json:"open"`
	Conflicts map[string][]acceptedCheck  `json:"conflicts"`
	FollowUps map[string]reviewFollowUp   `json:"follow_ups,omitempty"`
}

type reviewStore struct {
	board, tree, id, dir, audit string
}

func openReviewStore(start, id string) (reviewStore, error) {
	if !reviewLabel.MatchString(id) {
		return reviewStore{}, fmt.Errorf("недопустимый ID задачи %q", id)
	}
	top, err := gitrun.Run(start, []string{"rev-parse", "--show-toplevel"}, gitrun.DefaultTimeout)
	if err != nil {
		return reviewStore{}, err
	}
	tree, err := filepath.EvalSymlinks(strings.TrimSpace(top))
	if err != nil {
		return reviewStore{}, err
	}
	board, err := findRoot(tree)
	if err != nil {
		return reviewStore{}, err
	}
	if err := draftmeta.GuardRecord(board, id); err != nil {
		return reviewStore{}, err
	}
	rows, err := loadRows(board)
	if err != nil {
		return reviewStore{}, err
	}
	row := rowOf(rows, id)
	if row == nil {
		return reviewStore{}, fmt.Errorf("задача %s отсутствует на действующей доске", id)
	}
	if row.Section != rowInProgress && row.Section != rowCheck {
		return reviewStore{}, fmt.Errorf("задача %s вне In progress и Check", id)
	}
	dir := filepath.Join(tree, reviewWorkDir, id)
	audit, err := reviewaudit.Path(board, id, true)
	return reviewStore{board: board, tree: tree, id: id, dir: dir, audit: audit}, err
}

func (s reviewStore) locked(fn func() error) error {
	if _, err := gitrun.Run(s.tree, []string{"check-ignore", "--quiet", "--", s.statePath()}, gitrun.DefaultTimeout); err != nil {
		return fmt.Errorf("каталог %s должен быть исключён из git; используйте devkitctl doctor --fix", reviewWorkDir)
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(s.dir, "state.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return err
	}
	return fn()
}

func readReviewJSON(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return decodeReviewJSON(f, path, dst)
}

func decodeReviewJSON(r io.Reader, path string, dst any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("после JSON есть лишние данные: %s", path)
	}
	return nil
}

func writeReviewJSON(path string, src any) error {
	return writeReviewFile(path, func(w io.Writer) error {
		writer := json.NewEncoder(w)
		writer.SetIndent("", "  ")
		return writer.Encode(src)
	})
}

func writeReviewFile(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = errors.Join(write(f), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s reviewStore) statePath() string { return filepath.Join(s.dir, "state.json") }
func (s reviewStore) jobPath(attempt string) string {
	return filepath.Join(s.dir, attempt+".assignment.json")
}
func (s reviewStore) replyPath(attempt string) string {
	return filepath.Join(s.dir, attempt+".result.json")
}

func (s reviewStore) load() (reviewWorkState, error) {
	var state reviewWorkState
	err := readReviewJSON(s.statePath(), &state)
	if err != nil {
		return state, err
	}
	if state.Version != 1 || state.Task != s.id {
		return state, fmt.Errorf("неверная версия или задача в %s", s.statePath())
	}
	err = s.restoreUnknownDependencies(&state)
	return state, err
}

func (s reviewStore) restoreUnknownDependencies(state *reviewWorkState) error {
	for _, key := range slices.Sorted(maps.Keys(state.Open)) {
		reason := state.Open[key]
		if !strings.HasPrefix(reason, unknownDependencyReason) {
			continue
		}
		split := strings.LastIndex(reason, collectedReplyMention)
		if split < 0 {
			continue
		}
		replyPath := reason[split+len(collectedReplyMention):]
		attempt, ok := strings.CutSuffix(filepath.Base(replyPath), ".collected.json")
		if !ok || !reviewLabel.MatchString(attempt) || replyPath != filepath.Join(s.dir, attempt+".collected.json") {
			return legacyDependencyRecovery(state.Task, strings.TrimPrefix(reason[:split], unknownDependencyReason))
		}
		followUp := state.FollowUps[attempt]
		if slices.ContainsFunc(followUp.Items, func(item reviewaudit.DelegationFollowUpItem) bool {
			return item.Kind == "dependency"
		}) {
			continue
		}
		var reply reviewReply
		var job reviewAssignment
		if readReviewJSON(replyPath, &reply) != nil || readReviewJSON(s.jobPath(attempt), &job) != nil ||
			reply.Attempt != attempt || len(reply.UnknownDependencies) == 0 || job.Version != 1 ||
			job.Review.Attempt != attempt || job.Review.Task != state.Task || job.Review.Worktree != s.tree ||
			job.Review.Scope.HeadSHA == "" {
			return legacyDependencyRecovery(state.Task, strings.TrimPrefix(reason[:split], unknownDependencyReason))
		}
		if _, ok := state.Plan.goal(job.Review.Goal); !ok || slices.ContainsFunc(reply.UnknownDependencies, func(dependency string) bool {
			return strings.TrimSpace(dependency) == ""
		}) {
			return legacyDependencyRecovery(state.Task, strings.TrimPrefix(reason[:split], unknownDependencyReason))
		}
		followUp.Attempt, followUp.Goal, followUp.HeadSHA = attempt, job.Review.Goal, job.Review.Scope.HeadSHA
		followUp.Assignment, followUp.Reply = s.jobPath(attempt), replyPath
		if state.FollowUps == nil {
			state.FollowUps = make(map[string]reviewFollowUp)
		}
		for _, dependency := range reply.UnknownDependencies {
			followUp.Items = append(followUp.Items, reviewaudit.DelegationFollowUpItem{Kind: "dependency", Text: dependency})
		}
		state.FollowUps[attempt] = followUp
	}
	return nil
}

func legacyDependencyRecovery(task, condition string) error {
	return fmt.Errorf("не удалось восстановить связь старого ответа с условием %q; в новом дереве задачи создайте аудит, запишите условие открытым вопросом и начните новый круг через review-work init %s", condition, task)
}

func (s reviewStore) scope(base string) (reviewaudit.DelegationScope, error) {
	return reviewaudit.AssignmentScope(s.tree, s.audit, s.id, base)
}

func (s reviewStore) checkScope(expected reviewaudit.DelegationScope, base string) error {
	current, err := s.scope(base)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, expected) {
		return fmt.Errorf("ревизия, постановка или источники ревью изменились; обновите распределение через review-work refresh")
	}
	return nil
}

func (p reviewWorkPlan) goal(id string) (reviewGoal, bool) {
	for _, goal := range p.Goals {
		if goal.ID == id {
			return goal, true
		}
	}
	return reviewGoal{}, false
}

func (p reviewWorkPlan) validate() error {
	if !reviewLabel.MatchString(p.Owner) || !reviewLabel.MatchString(p.Author) || strings.EqualFold(p.Owner, p.Author) {
		return fmt.Errorf("плану нужны разные имена владельца ревью и автора правки")
	}
	if len(p.Goals) == 0 {
		return fmt.Errorf("в плане нет целей")
	}
	if err := validateAssignmentInputs(p.Facts); err != nil {
		return err
	}
	checks := map[string]string{}
	goals := map[string]reviewGoal{}
	for _, g := range p.Goals {
		if !reviewLabel.MatchString(g.ID) || strings.TrimSpace(g.Question) == "" ||
			len(g.Read) == 0 || len(g.Verification) == 0 || len(g.ReturnIf) == 0 || len(g.Checks) == 0 {
			return fmt.Errorf("цели %q нужны вопрос, граница чтения, проверка, условия возврата и подпроверки", g.ID)
		}
		if _, exists := goals[g.ID]; exists {
			return fmt.Errorf("цель %s повторяется", g.ID)
		}
		goals[g.ID] = g
		if err := validateAssignmentInputs(g.Contracts); err != nil {
			return fmt.Errorf("цель %s: %w", g.ID, err)
		}
		for _, check := range g.Checks {
			if strings.TrimSpace(check.Rule) == "" || strings.ContainsRune(check.Rule+check.Object+check.Check, 0) {
				return fmt.Errorf("цели %s нужна ссылка на правило каждой подпроверки", g.ID)
			}
			if prev, exists := checks[check.Key()]; exists {
				return fmt.Errorf("подпроверка %v есть и в %s, и в %s", check, prev, g.ID)
			}
			checks[check.Key()] = g.ID
		}
	}
	seen := map[string]bool{}
	var visit func(string, map[string]bool) error
	visit = func(id string, path map[string]bool) error {
		g, ok := goals[id]
		if !ok || path[id] {
			return fmt.Errorf("неизвестная или циклическая зависимость %s", id)
		}
		if seen[id] {
			return nil
		}
		path[id] = true
		defer delete(path, id)
		for _, dep := range g.Depends {
			if err := visit(dep, path); err != nil {
				return err
			}
		}
		seen[id] = true
		return nil
	}
	for _, g := range p.Goals {
		if err := visit(g.ID, map[string]bool{}); err != nil {
			return err
		}
	}
	return nil
}

func validateAssignmentInputs(inputs []assignmentInput) error {
	for _, in := range inputs {
		if strings.TrimSpace(in.Source) == "" || strings.TrimSpace(in.Version) == "" {
			return fmt.Errorf("каждому источнику нужна ссылка и версия")
		}
	}
	return nil
}

func (s reviewWorkState) requireOwner(owner string) error {
	if owner == "" || s.Plan.Owner != owner {
		return fmt.Errorf("операцию выполняет ответственный за ревью %s (--owner)", s.Plan.Owner)
	}
	return nil
}

func (s *reviewWorkState) done(goal reviewGoal) bool {
	for _, followUp := range s.FollowUps {
		if followUp.Goal != goal.ID {
			continue
		}
		for _, item := range followUp.Items {
			if item.Kind == "dependency" && len(item.Resolution) == 0 {
				return false
			}
		}
	}
	for _, check := range goal.Checks {
		e, exists := s.Accepted[check.Key()]
		if !exists || e.Outcome == "defect" {
			return false
		}
	}
	return true
}

func (s *reviewWorkState) invalidateDependants(id, reason string) {
	invalidated := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		changed := queue[0]
		queue = queue[1:]
		for _, g := range s.Plan.Goals {
			if invalidated[g.ID] || !slices.Contains(g.Depends, changed) {
				continue
			}
			invalidated[g.ID] = true
			queue = append(queue, g.ID)
			delete(s.Active, g.ID)
			for _, check := range g.Checks {
				delete(s.Accepted, check.Key())
				s.Open[check.Key()] = reason
			}
		}
	}
}

func (s reviewStore) init(p reviewWorkPlan, base, owner string) error {
	if base == "" {
		return fmt.Errorf("укажите --base <база всей правки>")
	}
	if err := p.validate(); err != nil {
		return err
	}
	return s.locked(func() error {
		if _, err := os.Stat(s.statePath()); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return fmt.Errorf("распределение %s уже создано", s.id)
			}
			return err
		}
		state := reviewWorkState{
			Version: 1, Task: s.id, Plan: p, BaseRef: base, Active: map[string]activeReview{},
			Accepted: map[string]acceptedCheck{}, Open: map[string]string{}, Conflicts: map[string][]acceptedCheck{},
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		scope, err := s.scope(base)
		if err != nil {
			return err
		}
		state.Scope = scope
		if err := s.register(&state); err != nil {
			return err
		}
		return writeReviewJSON(s.statePath(), state)
	})
}

func (s reviewStore) register(state *reviewWorkState) error {
	round, err := newSessionID()
	if err != nil {
		return err
	}
	if err := reviewaudit.SetDelegation(s.audit, s.id, state.Scope, round, state.Plan.delegationGoals()); err != nil {
		return err
	}
	state.Round = round
	return nil
}

func (p reviewWorkPlan) delegationGoals() []reviewaudit.DelegationGoal {
	goals := make([]reviewaudit.DelegationGoal, 0, len(p.Goals))
	for _, g := range p.Goals {
		goals = append(goals, reviewaudit.DelegationGoal{ID: g.ID, Checks: g.Checks})
	}
	return goals
}

func (s reviewStore) assign(goalID, owner, worker, recheck string) (string, error) {
	var path string
	err := s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		if !reviewLabel.MatchString(worker) || strings.EqualFold(worker, state.Plan.Author) {
			return fmt.Errorf("назовите помощника, независимого от автора правки")
		}
		if _, active := state.Active[goalID]; active {
			return fmt.Errorf("цель %s уже назначена", goalID)
		}
		goal, ok := state.Plan.goal(goalID)
		if !ok {
			return fmt.Errorf("цель %s отсутствует в плане", goalID)
		}
		if err := s.checkScope(state.Scope, state.BaseRef); err != nil {
			return err
		}
		if err := reviewaudit.CheckDelegationOpen(s.audit, s.id, state.Round); err != nil {
			return err
		}
		dependencies := slices.Clone(goal.Contracts)
		for _, id := range goal.Depends {
			dep, _ := state.Plan.goal(id)
			if !state.done(dep) || state.Active[id].Job.Review.Recheck != "" {
				return fmt.Errorf("ожидается результат зависимости %s", id)
			}
			for _, check := range dep.Checks {
				e := state.Accepted[check.Key()]
				dependencies = append(dependencies, assignmentInput{
					Source: e.Source, Version: state.Scope.HeadSHA,
					Observation: fmt.Sprintf("Принята подпроверка %v, исход %s", check, e.Outcome),
				})
			}
		}
		var pending []reviewCheck
		var remaining, accepted []string
		for _, check := range goal.Checks {
			e, done := state.Accepted[check.Key()]
			if done && recheck == "" {
				accepted = append(accepted, e.Source)
				continue
			}
			if !done && recheck != "" {
				continue
			}
			for _, conflict := range state.Conflicts[check.Key()] {
				accepted = append(accepted, conflict.Source)
			}
			if done && recheck != "" && strings.EqualFold(worker, e.Worker) {
				return fmt.Errorf("для независимой перепроверки %s нужен другой помощник", goalID)
			}
			pending = append(pending, check)
			if why := state.Open[check.Key()]; why != "" {
				remaining = append(remaining, fmt.Sprintf("%v: %s", check, why))
			}
		}
		if len(pending) == 0 {
			return fmt.Errorf("нет подходящих подпроверок в цели %s; открытые назначаются без --recheck, принятые с причиной", goalID)
		}
		attempt, err := newSessionID()
		if err != nil {
			return err
		}
		inputs := append([]assignmentInput{
			{Source: filepath.Join(s.board, "docs", "tasks", s.id+".md"), Version: state.Scope.TaskHash},
			{Source: s.tree, Version: state.Scope.HeadSHA},
		}, state.Plan.Facts...)
		for _, source := range state.Scope.Sources {
			if source.Status == "present" {
				inputs = append(inputs, assignmentInput{Source: source.Path, Version: source.Hash})
			}
		}
		job := reviewAssignment{
			Version: 1,
			Assignment: workAssignment{
				Objective: goal.Question, Owner: owner, Assignee: worker, Inputs: inputs, Read: goal.Read,
				Write: []string{s.replyPath(attempt)}, Dependencies: dependencies,
				Verification: goal.Verification, Evidence: slices.Compact(accepted), Remaining: remaining, ReturnIf: goal.ReturnIf,
			},
			Review: reviewAssignmentScope{Task: s.id, Worktree: s.tree, Author: state.Plan.Author, Attempt: attempt,
				Goal: goalID, RequireClaims: goal.RequireClaims, Scope: state.Scope, Checks: pending, Recheck: recheck},
		}
		path = s.jobPath(attempt)
		if err := writeReviewJSON(path, job); err != nil {
			return err
		}
		state.Active[goalID] = activeReview{Job: job}
		return writeReviewJSON(s.statePath(), state)
	})
	return path, err
}

func openReviewAssignment(path string) (reviewStore, reviewAssignment, error) {
	var job reviewAssignment
	if err := readReviewJSON(path, &job); err != nil {
		return reviewStore{}, job, err
	}
	if job.Version != 1 || !reviewLabel.MatchString(job.Review.Attempt) {
		return reviewStore{}, job, fmt.Errorf("неверная версия или идентификатор поручения")
	}
	s, err := openReviewStore(job.Review.Worktree, job.Review.Task)
	if err != nil {
		return s, job, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return s, job, err
	}
	if abs != s.jobPath(job.Review.Attempt) {
		return s, job, fmt.Errorf("поручение должно читаться по адресу выдачи %s", s.jobPath(job.Review.Attempt))
	}
	return s, job, nil
}

func (s reviewWorkState) active(job reviewAssignment) (activeReview, error) {
	a, ok := s.Active[job.Review.Goal]
	if !ok || !reflect.DeepEqual(a.Job, job) {
		return a, fmt.Errorf("поручение %s отсутствует в числе текущих назначений", job.Review.Attempt)
	}
	return a, nil
}

func (s reviewStore) prepare(job reviewAssignment, start bool) (string, error) {
	var prompt string
	err := s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		a, err := state.active(job)
		if err != nil {
			return err
		}
		if a.Started {
			return fmt.Errorf("поручение %s уже запущено", job.Review.Attempt)
		}
		if err := reviewaudit.CheckDelegationOpen(s.audit, s.id, state.Round); err != nil {
			return err
		}
		if err := s.checkScope(state.Scope, state.BaseRef); err != nil {
			return err
		}
		prompt, err = reviewHelperPrompt(job)
		if err != nil || !start {
			return err
		}
		a.Started = true
		state.Active[job.Review.Goal] = a
		return writeReviewJSON(s.statePath(), state)
	})
	return prompt, err
}

func reviewHelperPrompt(job reviewAssignment) (string, error) {
	body, err := json.Marshal(job)
	prompt := reviewAssignmentPrompt
	if job.Review.RequireClaims {
		prompt += `
В каждом объекте results и findings обязательно добавь claims, список отдельных проверяемых выводов.
Форма элемента {"statement":"наблюдаемое следствие","when":"конкретные условия","open":[{"fact":"условие, которое должно выполняться","check":"как его опровергнуть"}]}.
Привяжи каждый вывод к evidence своего объекта. Различай, что наблюдает проверка и что требуется потребителю.
Установи, при каких разных исходных состояниях или побочных эффектах признак будет одинаков.
Отдельно проверь происхождение данных, полноту наблюдения и сохранность условий при переходах.
В open отделяй непроверенный факт от способа проверки. Укажи, что должно быть истинным, чтобы
вывод следовал из наблюдения. План прогона сам по себе не является предпосылкой. Пустой список
допустим только после проверки. Недоступные пробы без новых предпосылок перечисляй в gaps.
Если предпосылка ставит под сомнение сам результат, оставь подпроверку открытой через remaining или unknown_dependencies.
Формулируй кратко, без повтора описаний в assessment.`
	}
	return prompt + "\n" + string(body), err
}

const reviewAssignmentPrompt = `Ответь на вопрос из assignment.objective по постановке, правилам, коду и фактическим результатам проверок.
Веди первичную проверку назначенного вопроса. Ведущий отдельно оценивает весь дифф, архитектуру,
полноту тестов и ведёт общий аудит. Исследуй эти области в пределах зависимостей вопроса и назначенных
review.checks. Не проводи второй общий аудит. Не теряй попутные дефекты. Для каждой ветви укажи
в assessment условие, путь до наблюдаемого эффекта и границу проверенного. Ссылайся на первоисточники
в evidence, чтобы ведущий мог сверить их без повторного поиска. Не дублируй описания findings в assessment.
Проверь обещанное поведение на затронутых путях от входа до результата у потребителя. Сверь условия, последствия отказа
и стыки частей, от которых зависит ответ. Начни с assignment.read и открой связанные источники по необходимости.
Для каждого обещанного и запрещённого эффекта сравни фактическую область действия с проверенной.
Проверь, какие разные состояния могут давать один и тот же наблюдаемый признак успеха. Сверь
предположения о внешних вызовах с их реализацией, потребителями и аналогичными проверками проекта.
Сверь выданные факты с их источниками. Общие правила common: ищи в чекауте devkit, project: в review.worktree.
Учитывай принятые проверки из assignment.evidence и открытые вопросы из assignment.remaining.
Запиши в assessment, что установлено по вопросу и где проходит граница проверенного. После первой находки
доведи остальные независимые части вопроса. Используй уже видимые в этой сессии инструкции и постановку
той же версии. При обрезке, изменении или сомнении заново открой нужные строки первоисточника.
По доступному каналу сразу передай ведущему каждый подтверждённый блокирующий дефект, препятствие
для работы или необходимость изменить поручение. Уточнение, меняющее решение, передай сразу.
Остальные доказательства и находки собери в итоговом ответе вместе с уже переданными. Не отправляй
отчётов о ходе работы, повторных уведомлений и запросов статуса. Не жди подтверждения получения.
В review.checks перечислены ключи формальных свидетельств. В results укажи проверенные ключи rule, object и check
из этого списка, outcome (pass, defect, not-applicable) и evidence. Для каждой попутной находки вне results
добавь элемент findings с полями finding (условие и последствие) и evidence.
В evidence укажи source (путь:строка), version (полный review.scope.head_sha) и observation (проверенный факт).
Ссылку на базу начни с base: и укажи review.scope.base_sha. Для правила возьми точный путь и версию из assignment.inputs.
При ссылке на тест или сохранённый в ревизии протокол укажи строку и фактический исход.
В remaining запиши строку с причиной пропуска назначенных проверок. В gaps перечисли открытые части
вопроса за пределами этих проверок, назови недостающий факт или проверку. В unknown_dependencies перечисли
зависимости, из-за которых нужно заново оценить выданные выводы.
При доступной записи сохрани JSON только по адресу из assignment.write. Если доступ ограничен чтением,
верни один объект JSON в финальном ответе, ведущий сохранит его перед приёмом.
Форма ответа с пустыми списками и строками. Подставь review.attempt и результаты своей работы.
{"attempt":"ID поручения","assessment":"","results":[],"remaining":"","unknown_dependencies":[],"findings":[],"gaps":[]}`
