package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/trace"
)

type reviewResume struct {
	Order string `json:"order,omitempty"`
	Stop  bool   `json:"stop,omitempty"`
	Wait  bool   `json:"wait,omitempty"`
}

func cmdReviewResume(root, start, id string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return reviewResumeForOwner(root, start, id, home, os.Getppid())
}

func reviewResumeForOwner(root, start, id, home string, owner int) (string, error) {
	main := stage.MainRoot(root)
	if owner <= 0 || taskhead.Owner(taskhead.LockPath(home, id)) != owner || !taskhead.Alive(owner) {
		return "", fmt.Errorf("продолжение ревью требует замка оболочки задачи")
	}
	state, err := taskstate.Acquire(home, main, id)
	if err != nil {
		return "", err
	}
	defer state.Close()
	encode := func(result reviewResume) (string, error) {
		out, err := json.Marshal(result)
		return string(out), err
	}
	if state.State.Stopped {
		return encode(reviewResume{Wait: true, Order: "задача остановлена пользователем"})
	}
	if err := guardHandoff(main, id); err != nil {
		return encode(reviewResume{Wait: true, Order: err.Error()})
	}
	rec, err := stage.Load(stage.Path(home, main, id))
	if err != nil {
		return "", err
	}
	if len(rec.Stages) == 0 {
		if saved := readProgressRecord(main, id); saved != nil {
			rec = *saved
		}
	}
	last, open := rec.Live()
	if !open {
		last, _ = rec.LastEndedWork()
	}
	registered := last.Kind == stage.Review || last.Kind == stage.Rework && rec.Round(stage.Review) > 0
	if !registered && (last.Kind != stage.Dev || open) {
		return encode(reviewResume{})
	}
	tree, err := reviewTaskTree(main, root, id)
	if err != nil {
		return "", err
	}
	if err := guardReviewQuestion(id, main, tree); err != nil {
		return encode(reviewResume{Wait: true, Order: err.Error()})
	}
	if open {
		return encode(reviewResume{Wait: true, Order: "этап работы ещё открыт"})
	}
	if h := state.State.Handoff; h != nil && h.Returned == nil && taskhead.Alive(h.WorkerPID) {
		return encode(reviewResume{Wait: true, Order: "исполнитель этапа ещё работает"})
	}
	var attempts taskstate.ReviewRecovery
	if state.State.Review != nil {
		attempts = *state.State.Review
	}
	code := tree
	if tree == root {
		code = reviewCodeDir(tree, start)
	}
	levelSHA := ""
	if !registered {
		levelSHA, err = reviewLevelHead(tree, id)
		if err != nil || levelSHA == "" {
			return "{}", err
		}
	}
	result, err := resumeAudit(tree, code, id, levelSHA, &attempts)
	if err != nil {
		return "", err
	}
	state.State.Review = nil
	if attempts.Attempts > 0 {
		state.State.Review = &attempts
	}
	if err := state.Save(); err != nil {
		return "", err
	}
	return encode(result)
}

func guardReviewQuestion(id string, roots ...string) error {
	for _, root := range roots {
		_, err := os.Stat(chat.AskPath(root, chat.TaskName(id)))
		if err == nil {
			return fmt.Errorf("вопрос человеку ждёт ответа")
		}
		if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func reviewTaskTree(main, root, id string) (string, error) {
	if branchOfTask(headBranch(root), id) {
		return root, nil
	}
	branch, _ := trace.UnmergedTaskBranch(main, id)
	if branch != "" {
		if tree := branchWorktree(main, branch); tree != "" {
			return tree, nil
		}
		return "", fmt.Errorf("дерево ветки %s для продолжения ревью не найдено", branch)
	}
	return root, nil
}

func reviewLevelHead(tree, id string) (string, error) {
	card, err := loadReview(taskFileAbs(tree, id))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || card.levelIdx < 0 {
		return "", err
	}
	match := reviewLevelLineRe.FindStringSubmatch(strings.TrimSpace(card.lines[card.levelIdx]))
	if match == nil || match[1] == "0" {
		return "", nil
	}
	return match[2], nil
}

func resumeAudit(tree, code, id, levelSHA string, attempts *taskstate.ReviewRecovery) (reviewResume, error) {
	findings, err := trace.OpenReviewNotes(tree, id)
	if err != nil {
		return reviewResume{}, err
	}
	path, err := reviewAuditPath(tree, id)
	if err != nil {
		return reviewResume{}, err
	}
	scope, progress, auditErr := reviewaudit.ResumeCheck(code, path, id, levelSHA)
	if levelSHA != "" && scope == "" {
		return reviewResume{}, nil
	}
	if auditErr == nil && len(findings) == 0 {
		*attempts = taskstate.ReviewRecovery{}
		return reviewResume{}, nil
	}

	newScope := scope != "" && scope != attempts.Scope
	if attempts.Attempts == 0 || (scope != "" && !newScope && progress > attempts.Best) || len(findings) < attempts.OpenFindings {
		attempts.Stalled = 0
	} else if !newScope {
		attempts.Stalled = min(attempts.Stalled+1, 3)
	}
	if newScope {
		attempts.Scope, attempts.Best = scope, progress
	} else if scope != "" {
		attempts.Best = max(attempts.Best, progress)
	}
	stop := attempts.Stalled >= 3 || attempts.Attempts >= 12
	if !stop {
		attempts.Attempts++
	}
	attempts.OpenFindings = len(findings)
	var order strings.Builder
	fmt.Fprintf(&order, "Продолжение ревью %s в дереве %s.", id, tree)
	switch {
	case stop:
		fmt.Fprintf(&order, " Бюджет продолжения аудита исчерпан (попыток %d, без продвижения %d).", attempts.Attempts, attempts.Stalled)
	case attempts.Stalled > 0:
		fmt.Fprint(&order, " Аудит не продвинулся. Передай восстановление другому ревьюверу с этой диагностикой.")
	case scope != "" && len(findings) > 0:
		fmt.Fprint(&order, " Сначала передай автору подтверждённые дефекты в текущем коде. После исправления ревьювер сверяет замечания с кодом и продолжает аудит.")
	default:
		fmt.Fprint(&order, " Передай продолжение ревьюверу.")
	}
	if len(findings) > 0 {
		fmt.Fprintf(&order, "\nОткрытые замечания:\n%s\nСверь каждое замечание с текущим кодом. Автору передавай только дефекты, которые ещё воспроизводятся; исход подтверждай через review resolve.", strings.Join(findings, "\n"))
	}
	if auditErr != nil {
		fmt.Fprintf(&order, "\nДиагностика audit-check:\n%s\nЕсли снимок устарел после коммита правки, обнови его через review audit <ID> --refresh --incremental. При смене базы передай --base <база>. Проверь причины возврата открытых целей. Для полного сброса используй review audit <ID> --refresh. Перед clean выполни полный audit-check.", auditErr)
	}
	return reviewResume{Order: order.String(), Stop: stop}, nil
}
