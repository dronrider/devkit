package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/mainchat"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/taskstate"
)

const (
	appTaskRecoveryOrder           = "Продолжай работу"
	appTaskRecoveryLimit           = 3
	appTaskRecoveryStateUnreadable = "Восстановление конвейера Codex ждёт: не прочитано состояние рабочего запуска"
)

var errAppTaskRecoveryOwner = errors.New("основной рабочий разговор сменился")
var errAppTaskRecoveryRead = errors.New("повтор чтения при восстановлении")

func (s *server) appTaskLaunchLock(sid string) (*os.File, error) {
	return chat.Lock(filepath.Join(chatStoreDir(s.cfg.Home), "app-task-queue", sid+".launch"))
}

func appTaskSteerUnknown(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadGateway, map[string]string{"refused": "Codex не подтвердил приём уточнения. Возможно, оно уже доставлено."})
}

func (s *server) appTaskAcceptSay(w http.ResponseWriter, sid, text, claim, effort, publicationQuestion string) {
	entry, err := s.appTaskQueueReply(sid, appTaskMessage{Claim: claim, Text: text, Effort: effort, PublicationQuestion: publicationQuestion})
	if err != nil {
		appTaskQueueError(w, err)
		return
	}
	if entry.Steering {
		appTaskSteerUnknown(w)
		return
	}
	if entry.Accepted {
		s.chatSayReceipt(sid, claim, "appserver", entry.ID)
		writeJSON(w, http.StatusOK, map[string]string{"way": "dup", "was": "appserver", "app_message_id": entry.ID})
		return
	}
	s.appTaskQueued(w, sid, entry.ID)
}

func (s *server) appTaskQueueState(sid, claim string) (appTaskMessage, bool, error) {
	var pending bool
	var entry appTaskMessage
	err := s.appTaskQueue(sid, func(entries *[]appTaskMessage) bool {
		for _, candidate := range *entries {
			if !candidate.Sent && !candidate.Accepted {
				pending = true
			}
			if candidate.Claim == claim {
				entry = candidate
			}
		}
		return false
	})
	return entry, pending, err
}

// appTaskReceipt читает квитанцию очереди по прежнему msg_id. Запрос
// восстановленной вкладки не занимает ключ отправки и не заводит ход.
func (s *server) appTaskReceipt(w http.ResponseWriter, project, sid, claim string) {
	if claim == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "нужен ключ реплики"})
		return
	}
	st := s.chatStoreRead(sid)
	if st.Protocol != "" && st.Project == project && st.appTaskRecorded() {
		entry, _, err := s.appTaskQueueState(sid, claim)
		if err != nil {
			appTaskQueueError(w, err)
			return
		}
		if entry.ID != "" {
			if entry.Steering {
				appTaskSteerUnknown(w)
				return
			}
			if entry.Accepted {
				writeJSON(w, http.StatusOK, map[string]string{"way": "dup", "was": "appserver", "app_message_id": entry.ID})
			} else {
				s.appTaskQueued(w, sid, entry.ID)
			}
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "квитанция рабочей реплики не найдена"})
}

func appTaskQueueError(w http.ResponseWriter, err error) {
	message := err.Error()
	if errors.Is(err, errAppTaskClaimConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": message, "refused": message})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": "не удалось подтвердить сохранение реплики в очереди рабочего разговора Codex: " + message})
}

func (s *server) appTaskQueued(w http.ResponseWriter, sid, messageID string) {
	writeJSON(w, http.StatusAccepted, map[string]string{"way": "queued", "session": sid, "app_message_id": messageID, "message": "реплика сохранена во входе рабочего разговора Codex"})
}

// appTaskNextOrder при восстановлении переносит реплики из входа. Реплики,
// уже принятые исходной нитью, записывает в ленту и подтверждает в очереди
// перед тем, как вернуть следующее задание.
func (s *server) appTaskNextOrder(a *appTask, p *Project, c *appChat, order string) (string, appTaskMessage, error) {
	recovering := a.recover && order == appTaskRecoveryOrder
	if a.recover {
		if err := s.appTaskQueueImport(p, a.sid, a.task); err != nil {
			return "", appTaskMessage{}, err
		}
	}
	entry, err := s.appTaskQueueNext(a.sid)
	if err != nil {
		return "", entry, err
	}
	if recovering || entry.Sent {
		thread, err := appTaskReadThread(c)
		if err != nil {
			return "", entry, err
		}
		for entry.Sent && thread.accepted(entry.ID) {
			if err := s.appTaskQueueFeed(a.sid, entry); err != nil {
				return "", entry, err
			}
			if err := s.appTaskQueueMark(a.sid, entry.ID, appTaskDelivery{sent: true, accepted: true}); err != nil {
				return "", entry, err
			}
			if a.replyOnce && entry.Claim == a.replyClaim {
				a.firstClaim = entry.Claim
			}
			entry, err = s.appTaskQueueNext(a.sid)
			if err != nil {
				return "", entry, err
			}
		}
	}
	if entry.ID != "" {
		return entry.Text, entry, nil
	}
	if a.replyOnce {
		return appTaskRecoveryOrder, entry, nil
	}
	return order, entry, nil
}

func (s *server) appTaskRecoveryKeeper(stop <-chan struct{}) {
	if err := s.appTaskRecoveryPass(stop, true); err != nil {
		s.logf("восстановление сохранённых запусков Codex: %v", err)
	}
	path := filepath.Join(realHomeFn(), ".devkit", "app-task-tick")
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	previous, lastError := "", ""
	for {
		raw, err := os.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			err = nil
		case err != nil:
			err = fmt.Errorf("не прочитан сигнал: %w", err)
		case len(raw) != 0 && string(raw) != previous:
			err = s.appTaskRecoveryTick(stop)
			if err == nil {
				previous = string(raw)
			}
		}
		if err == nil || errors.Is(err, os.ErrNotExist) {
			lastError = ""
		} else if err.Error() != lastError {
			lastError = err.Error()
			s.logf("тик восстановления Codex: %s", lastError)
		}
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}

// appTaskRecoveryStore не скрывает ошибки, чтобы тик можно было повторить.
func (s *server) appTaskRecoveryStore(sid string) (chatStore, error) {
	var st chatStore
	data, err := os.ReadFile(filepath.Join(chatStoreDir(s.cfg.Home), sid+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &st)
	}
	if err != nil {
		return chatStore{}, fmt.Errorf("не прочитан чат %s: %w", sid, err)
	}
	return st, nil
}

func (s *server) appTaskRecoveryTick(stop <-chan struct{}) error {
	return s.appTaskRecoveryPass(stop, false)
}

func (s *server) appTaskRecoveryPass(stop <-chan struct{}, plansOnly bool) error {
	dir := chatStoreDir(s.cfg.Home)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("не прочитан каталог чатов: %w", err)
	}
	var failures error
	for _, entry := range entries {
		select {
		case <-stop:
			return failures
		default:
		}
		sid, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !sessionIDRe.MatchString(sid) || strings.HasPrefix(sid, "tmux-") {
			continue
		}
		st, err := s.appTaskRecoveryStore(sid)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if st.Protocol != taskhead.CodexAppProtocol || st.TaskRunPID <= 0 || st.Thread == "" || st.Task == "" {
			continue
		}
		p, ok := s.projectByName(st.Project)
		if !ok || s.appTaskFind(sid, p.Path, st.Task) != nil {
			continue
		}
		if plansOnly {
			probe := &appTask{sid: sid, root: p.Path, task: st.Task, home: realHomeFn()}
			res, readErr := probe.continuation("status", nil, nil)
			if readErr != nil {
				failures = errors.Join(failures, readErr)
				continue
			}
			if res.Binding == nil {
				continue
			}
		}
		err = s.appTaskRecover(p, sid)
		if errors.Is(err, errAppTaskRecoveryRead) {
			failures = errors.Join(failures, err)
		} else if err != nil && !errors.Is(err, chat.ErrLocked) {
			s.logf("восстановление Codex %s: %v", sid, err)
		}
	}
	if plansOnly {
		return failures
	}
	return errors.Join(failures, s.appTaskHandoffTick(stop))
}

func (s *server) appTaskRecoveryWaiting(p *Project, sid string, st chatStore) (bool, error) {
	state, err := taskstate.Acquire(realHomeFn(), p.Path, st.Task)
	if err != nil {
		return false, err
	}
	run := state.State.Run
	protected := run != nil && run.AppChat == sid && (run.AppRecovery || run.AppRecoveryTerminal)
	waiting := protected && !state.State.Stopped && !run.AppRecoveryTerminal
	state.Close()
	if protected {
		if err := s.appTaskRecoveryOwner(p, sid, st.Task); err != nil {
			return false, err
		}
	}
	if !waiting {
		return false, nil
	}
	return s.appTaskRecoveryEligible(p, st)
}

func (s *server) appTaskRecover(p *Project, sid string) error {
	lock, err := s.appTaskLaunchLock(sid)
	if err != nil {
		return err
	}
	defer lock.Close()
	st, err := s.appTaskRecoveryStore(sid)
	if err != nil {
		return fmt.Errorf("%w: %w", errAppTaskRecoveryRead, err)
	}
	if st.Task == "" || s.appTaskFind(sid, p.Path, st.Task) != nil {
		return nil
	}
	home := realHomeFn()
	state, err := taskstate.Acquire(home, p.Path, st.Task)
	if err != nil {
		if st.TaskRunSession == sid && st.TaskRunID != "" && s.appTaskRecoveryOwner(p, sid, st.Task) == nil {
			s.appTaskRecoveryNote(sid, appTaskRecoveryStateUnreadable, true, "state-"+st.TaskRunID)
		}
		return fmt.Errorf("%w: %w", errAppTaskRecoveryRead, err)
	}
	run := state.State.Run
	if state.State.Stopped || run == nil || run.Model != st.Model || run.Harness != st.Harness {
		state.Close()
		return nil
	}
	legacyOwner := run.AppChat == "" && run.ID == st.TaskRunID && run.PID == st.TaskRunPID &&
		state.State.Root == st.TaskRunRoot && st.TaskRunSession == sid
	if !legacyOwner && run.AppChat != sid {
		state.Close()
		return nil
	}
	ownerErr := s.appTaskRecoveryOwner(p, sid, st.Task)
	if errors.Is(ownerErr, errAppTaskRecoveryOwner) {
		ownerErr = s.restoreAppTaskHandoffOwner(p, sid, st, state.State)
	}
	if ownerErr != nil && !errors.Is(ownerErr, errAppTaskRecoveryOwner) {
		state.Close()
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex ждёт: "+ownerErr.Error(), true, "owner-read-"+run.ID)
		return fmt.Errorf("%w: %w", errAppTaskRecoveryRead, ownerErr)
	}
	legacy := taskhead.LegacyAppPassNone
	if ownerErr == nil && legacyOwner {
		if st.TaskRun {
			legacy = taskhead.LegacyAppPassActive
		} else {
			legacy, err = s.appTaskInterruptedLegacy(home, st.Task, run.Started)
			if err != nil {
				state.Close()
				s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex ждёт: "+err.Error(), true, "legacy-read-"+run.ID)
				return fmt.Errorf("%w: %w", errAppTaskRecoveryRead, err)
			}
		}
	}
	if legacy == taskhead.LegacyAppPassAmbiguous {
		state.Close()
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex ждёт: журнал не определяет поколение запуска; нужен разбор", true, "legacy-"+run.ID)
		return nil
	}
	if legacy == taskhead.LegacyAppPassActive {
		stopped, err := s.appTaskLegacyStopped(home, state.State.Root, st.Task, run.Started)
		if err != nil {
			state.Close()
			s.appTaskRecoveryNote(sid, appTaskRecoveryStateUnreadable, true, "legacy-state-"+run.ID)
			return fmt.Errorf("%w: %w", errAppTaskRecoveryRead, err)
		}
		if stopped {
			state.State.Stopped = true
			err = state.Save()
			state.Close()
			return err
		}
		run.AppChat, run.AppRecovery = sid, true
		if err := state.Save(); err != nil {
			state.Close()
			return err
		}
	}
	canonical := state.State.Root
	state.Close()
	if run.AppChat != sid || !run.AppRecovery || st.TaskRunRoot != canonical || st.TaskRunSession != sid {
		return nil
	}
	if ownerErr != nil {
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex невозможно: "+errAppTaskRecoveryOwner.Error(), true, "owner-"+run.ID)
		return errAppTaskRecoveryOwner
	}
	if run.AppRecoveryTerminal {
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex завершилось отказом: "+run.AppRecoveryWhy, true, "terminal-"+run.ID)
		return nil
	}
	if appTaskRecoveryRunAlive(home, st.Task, run) {
		return nil
	}
	st.TaskRunID, st.TaskRunPID, st.TaskRunRoot, st.TaskRunSession = run.ID, run.PID, canonical, sid
	eligible, err := s.appTaskRecoveryEligible(p, st)
	if err != nil {
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex ждёт: "+err.Error(), true, "board-"+run.ID)
		return err
	}
	if !eligible {
		return nil
	}
	if run.AppRecoveryAttempts >= appTaskRecoveryLimit {
		state, err := s.appTaskLockRecoveryRun(home, p, sid, st)
		if err != nil || state == nil {
			return err
		}
		if state.State.Run.AppRecoveryAttempts >= appTaskRecoveryLimit {
			defer state.Close()
			return s.appTaskRecordExhaustion(state, sid)
		}
		state.Close()
	}
	if err := s.appTaskQueueImport(p, sid, st.Task); err != nil {
		if !errors.Is(err, chat.ErrLocked) {
			err = fmt.Errorf("не перенесены ожидающие реплики: %w", err)
			s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex ждёт: "+err.Error(), true, "queue-"+run.ID)
		}
		return err
	}
	h, err := s.appTaskRecoveryHarness(st)
	if err != nil {
		s.appTaskRecoveryFailure(sid, p.Path, st.Task, run.PID, err)
		return err
	}
	if err := appTaskRecoveryQuota(p.Path, h.Name); err != nil {
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex ждёт: "+err.Error(), true, "quota-"+run.ID)
		return err
	}
	budget := strings.TrimSpace(os.Getenv("DEVKIT_RECOVERY_LOG"))
	if budget == "" {
		budget = filepath.Join(home, ".devkit", "recovery.jsonl")
	}
	machine, err := chat.Lock(budget + ".lock")
	if err != nil {
		return err
	}
	defer machine.Close()
	state, err = s.appTaskLockRecoveryRun(home, p, sid, st)
	if err != nil || state == nil {
		return err
	}
	current := state.State.Run
	if current.AppRecoveryAttempts >= appTaskRecoveryLimit {
		err := s.appTaskRecordExhaustion(state, sid)
		state.Close()
		return err
	}
	incident := fmt.Sprintf("%s-%s-%d", taskhead.CodexAppProtocol, current.ID, current.AppRecoveryAttempts+1)
	mark, err := s.appTaskBudgetCommand(home, "app-reserve", canonical, st.Task, incident)
	if err != nil {
		state.Close()
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex ждёт: "+err.Error(), true, "budget-"+run.ID)
		return err
	}
	current.AppRecoveryAttempts++
	if err := state.Save(); err != nil {
		state.Close()
		return err
	}
	state.Close()
	outcome := "confirmed"
	if err = s.raiseAppTask(nil, p, sid, st, h, "", appTaskRecoveryOrder, appTaskStartOptions{recover: true}, appTaskMessage{}); err != nil {
		outcome = "launch-failed"
		s.appTaskRecoveryFailure(sid, p.Path, st.Task, 0, err)
	}
	_, finishErr := s.appTaskBudgetCommand(home, "app-finish", mark, outcome)
	return errors.Join(err, finishErr)
}

func appTaskRecoveryRunAlive(home, task string, run *taskstate.Run) bool {
	return taskhead.Alive(run.PID) || run.Group > 0 && !errors.Is(syscall.Kill(-run.Group, 0), syscall.ESRCH) ||
		taskhead.Alive(taskhead.Owner(taskhead.LockPath(home, task)))
}

func (s *server) appTaskLockRecoveryRun(home string, p *Project, sid string, st chatStore) (*taskstate.Guard, error) {
	state, err := taskstate.Acquire(home, p.Path, st.Task)
	if err != nil {
		if s.appTaskRecoveryOwner(p, sid, st.Task) == nil {
			s.appTaskRecoveryNote(sid, appTaskRecoveryStateUnreadable, true, "state-"+st.TaskRunID)
		}
		return nil, fmt.Errorf("%w: %w", errAppTaskRecoveryRead, err)
	}
	run := state.State.Run
	if state.State.Stopped || run == nil || run.ID != st.TaskRunID || run.AppChat != sid ||
		run.AppRecoveryTerminal || !run.AppRecovery || appTaskRecoveryRunAlive(home, st.Task, run) {
		state.Close()
		return nil, nil
	}
	return state, nil
}

func (s *server) appTaskRecordExhaustion(state *taskstate.Guard, sid string) error {
	run := state.State.Run
	run.AppRecoveryTerminal = true
	run.AppRecoveryWhy = "исчерпаны попытки восстановления: " + run.AppRecoveryWhy
	if err := state.Save(); err != nil {
		return fmt.Errorf("%w: не записан исход восстановления Codex: %w", errAppTaskRecoveryRead, err)
	}
	s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex завершилось отказом: "+run.AppRecoveryWhy, true, "terminal-"+run.ID)
	return nil
}

func (s *server) appTaskBudgetCommand(home string, args ...string) (string, error) {
	runner := taskRunPath(s.cfg.Roots)
	if runner == "" {
		return "", errors.New(taskRunMissing)
	}
	root := strings.TrimSuffix(runner, string(filepath.Separator)+filepath.FromSlash(taskhead.TaskRunRel))
	script := filepath.Join(root, "tools", "devkitctl", "recovery.py")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", append([]string{script}, args...)...)
	cmd.Dir = root
	cmd.Env = homeEnvAt(home, false)
	raw, err := cmd.CombinedOutput()
	line := strings.TrimSpace(string(raw))
	if err != nil {
		if deadlineErr := ctx.Err(); deadlineErr != nil {
			return "", fmt.Errorf("истекло время команды бюджета восстановления: %s (%w, %w)", line, deadlineErr, err)
		}
		return "", fmt.Errorf("журнал бюджета восстановления: %s (%w)", line, err)
	}
	return line, nil
}

func (s *server) appTaskStopOrphan(w http.ResponseWriter, root, sid string, st chatStore) bool {
	state, err := taskstate.Acquire(realHomeFn(), root, st.Task)
	if err == nil {
		defer state.Close()
		run := state.State.Run
		if run != nil && (run.AppChat == sid || run.AppChat == "" && run.ID == st.TaskRunID && run.PID == st.TaskRunPID) {
			state.State.Stopped = true
			err = state.Save()
		}
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "состояние ручной остановки не сохранено: " + err.Error()})
		return false
	}
	return true
}

// Старый дашборд мог сохранить стоп в каталоге конфигурации.
func (s *server) appTaskLegacyStopped(home, root, task, started string) (bool, error) {
	if s.cfg.Home == home {
		return false, nil
	}
	since, err := time.Parse(time.RFC3339Nano, started)
	if err != nil {
		return false, err
	}
	path, _, err := taskstate.Path(s.cfg.Home, root, task)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || info.ModTime().Before(since) {
		return false, err
	}
	machinePath, _, err := taskstate.Path(home, root, task)
	if err != nil {
		return false, err
	}
	machineInfo, err := os.Stat(machinePath)
	if err != nil || os.SameFile(info, machineInfo) {
		return false, err
	}
	previous, err := taskstate.Acquire(s.cfg.Home, root, task)
	if err != nil {
		return false, err
	}
	defer previous.Close()
	return previous.State.Stopped, nil
}

// Старый дашборд сбрасывал TaskRun при выгрузке. В этом случае нужен след
// прохода, поднятого оболочкой после записи именно этого запуска.
func (s *server) appTaskInterruptedLegacy(home, task, started string) (taskhead.LegacyAppPassStatus, error) {
	runner := taskRunPath(s.cfg.Roots)
	if runner == "" {
		return taskhead.LegacyAppPassNone, errors.New(taskRunMissing)
	}
	root := strings.TrimSuffix(runner, string(filepath.Separator)+filepath.FromSlash(taskhead.TaskRunRel))
	return taskhead.ReadLegacyAppPassStatus(root, home, task, started)
}

func (s *server) appTaskRecoveryOwner(p *Project, sid, id string) error {
	data, err := s.readMainChatData()
	if err != nil {
		return fmt.Errorf("не прочитан журнал назначений чатов: %w", err)
	}
	bind := mainchat.Parse(data)[strings.ToUpper(strings.TrimSpace(id))]
	if bind.Chat != sid || bind.Project != p.Name || bind.Source != mainchat.ByWork {
		return errAppTaskRecoveryOwner
	}
	return nil
}

func (s *server) appTaskRecoveryGuard(p *Project, sid string, st chatStore) error {
	if err := s.appTaskRecoveryOwner(p, sid, st.Task); err != nil {
		return err
	}
	ok, err := s.appTaskRecoveryEligible(p, st)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("состояние задачи изменилось перед возобновлением")
	}
	return nil
}

func (s *server) appTaskRecoveryEligible(p *Project, st chatStore) (bool, error) {
	raw, err := boardJSON(s.cfg.Home, p.Path)
	if err != nil {
		return false, err
	}
	rows, err := parseBoardRows(raw)
	if err != nil {
		return false, err
	}
	row, ok := rows[st.Task]
	if !ok || row.Sect != "in-progress" || len(row.HeldBy) != 0 {
		return false, nil
	}
	for _, tree := range askTrees(p.Path, st.Task) {
		data, err := os.ReadFile(chat.AskPath(tree, chat.TaskName(st.Task)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("не прочитан признак ожидания ответа человека по %s: %w", st.Task, err)
		}
		ask, ok := chat.ParseAsk(string(data))
		if !ok {
			return false, fmt.Errorf("повреждён признак ожидания ответа человека по %s", st.Task)
		}
		if ask.Live(s.now()) {
			return false, nil
		}
	}
	path := filepath.Join(realHomeFn(), ".devkit", "waits", st.Task+".json")
	if raw, err := os.ReadFile(path); err == nil {
		var wait struct {
			Task  string `json:"task"`
			Until string `json:"until"`
		}
		if err := json.Unmarshal(raw, &wait); err != nil {
			return false, fmt.Errorf("не прочитана отметка ожидания задачи: %w", err)
		}
		if wait.Task != st.Task {
			return false, errors.New("не прочитана отметка ожидания задачи")
		}
		until, err := time.ParseInLocation(chat.Stamp, wait.Until, time.Local)
		if err != nil || until.After(s.now()) {
			return false, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, nil
}

func (s *server) appTaskRecoveryHarness(st chatStore) (*Harness, error) {
	for _, h := range s.harnesses().Harnesses {
		if h.Name != st.Harness || h.Protocol != taskhead.CodexAppProtocol {
			continue
		}
		if h.HooksGap != "" {
			return nil, fmt.Errorf("исходная подписка %s недоступна автоматике %s", st.Harness, h.HooksGap)
		}
		for _, m := range h.Models {
			if m.Model == st.Model && (m.Via == "" || m.Via == h.Name) {
				return &h, nil
			}
		}
		return nil, fmt.Errorf("исходная модель %s недоступна в подписке %s", st.Model, st.Harness)
	}
	return nil, fmt.Errorf("исходная подписка %s недоступна", st.Harness)
}

func appTaskRecoveryQuota(root, harness string) error {
	raw, err := runProcQuiet(root, true, binPath(agentctlBin), "quota", "--json", "--harness", harness)
	if err != nil {
		return fmt.Errorf("не проверена квота исходной подписки %s: %w", harness, err)
	}
	var q struct {
		Schema, Harness, Reason    string
		Version                    int
		Fresh, Complete, Available bool
	}
	if err := json.Unmarshal([]byte(raw), &q); err != nil {
		return fmt.Errorf("не прочитан ответ о квоте подписки %s: %w", harness, err)
	}
	if q.Schema != "agentctl/quota" || q.Version != 1 || q.Harness != harness {
		return fmt.Errorf("неизвестное состояние квоты подписки %s", harness)
	}
	if !q.Fresh || !q.Complete || !q.Available {
		return fmt.Errorf("квота подписки %s не разрешает запуск: %s", harness, q.Reason)
	}
	return nil
}

func appTaskRecoveryPermanent(err error) bool {
	message := strings.ToLower(err.Error())
	for _, fragment := range []string{"исходная подписка", "исходная модель", "401 unauthorized", "invalid api key", "invalid_api_key", "model_not_found", "unsupported model", "model is not supported", "not logged in", "authentication failed", "subscription expired", "токен кончился", "approvalsreviewer не поддерживается"} {
		if strings.Contains(message, fragment) {
			return true
		}
	}
	return false
}

func (s *server) appTaskRecoveryFailure(sid, root, id string, pid int, cause error) {
	state, err := taskstate.Acquire(realHomeFn(), root, id)
	if err != nil {
		s.logf("исход восстановления Codex %s не записался: %v", sid, err)
		return
	}
	defer state.Close()
	run := state.State.Run
	if state.State.Stopped || run == nil || run.AppChat != sid || pid != 0 && run.PID != pid || run.AppRecoveryTerminal {
		return
	}
	run.AppRecoveryWhy = cause.Error()
	if run.AppRecovery && (run.AppRecoveryAttempts >= appTaskRecoveryLimit || appTaskRecoveryPermanent(cause)) {
		run.AppRecoveryTerminal = true
	}
	if err := state.Save(); err != nil {
		s.logf("исход восстановления Codex %s не записался: %v", sid, err)
	}
	if run.AppRecoveryTerminal {
		s.appTaskRecoveryNote(sid, "Восстановление конвейера Codex завершилось отказом: "+run.AppRecoveryWhy, true, "terminal-"+run.ID)
	} else {
		s.appTaskRecoveryNote(sid, "конвейер задачи прерван: "+cause.Error(), true, "break-"+run.ID)
	}
}

func (s *server) appTaskRecoveryProgress(sid, root, id string, pid int) {
	state, err := taskstate.Acquire(realHomeFn(), root, id)
	if err != nil {
		s.logf("подтверждение хода Codex %s не записалось: %v", sid, err)
		return
	}
	defer state.Close()
	run := state.State.Run
	if state.State.Stopped || run == nil || run.AppChat != sid || run.PID != pid || run.AppRecoveryAttempts == 0 && !run.AppRecoveryTerminal {
		return
	}
	run.AppRecoveryAttempts, run.AppRecoveryWhy, run.AppRecoveryTerminal = 0, "", false
	if err := state.Save(); err != nil {
		s.logf("подтверждение хода Codex %s не записалось: %v", sid, err)
	}
}

func (s *server) appTaskRecoveryNote(sid, text string, fail bool, key string) {
	key = fmt.Sprintf("%s-%x", key, sha256.Sum256([]byte(text)))
	it := reply{Role: "note", Text: text, Fail: fail, Time: s.now().UTC().Format(time.RFC3339),
		App: &appFeedEvent{Method: "devkit/appTaskRecovery", Item: map[string]any{"id": key}}}
	if err := s.appFeedAppend(sid, []reply{it}); err != nil {
		s.logf("исход восстановления Codex %s не записался в разговор: %v", sid, err)
	}
}
