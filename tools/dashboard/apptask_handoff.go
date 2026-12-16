package main

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"

	"github.com/dronrider/devkit/internal/mainchat"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/taskstate"
)

func (s *server) guardAppTaskHandoff(p *Project, st chatStore) error {
	ok, err := s.appTaskRecoveryEligible(p, st)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("строка %s ждёт события или ответа человека либо вышла из работы", st.Task)
	}
	return nil
}

func (s *server) appTaskHandoffTick(stop <-chan struct{}) error {
	home := realHomeFn()
	pending, err := taskstate.PendingAppHandoffs(home)
	if err != nil || len(pending) == 0 {
		return err
	}
	projects, _ := s.projects()
	for _, p := range projects {
		root, err := filepath.EvalSymlinks(p.Path)
		if err != nil {
			continue
		}
		for _, state := range pending {
			select {
			case <-stop:
				return nil
			default:
			}
			if state.Root != root || taskhead.Working(taskhead.LockPath(home, state.Task)) ||
				s.appTaskFind("", p.Path, state.Task) != nil ||
				state.Handoff.Returned == nil && taskhead.Alive(state.Handoff.WorkerPID) {
				continue
			}
			if run := state.Run; run != nil && (run.AppRecoveryTerminal ||
				run.AppRecovery && (run.Handoff != state.Handoff.Work ||
					appTaskRecoveryRunAlive(home, state.Task, run))) {
				continue
			}
			if err := s.startAppTaskHandoff(&p, state); err != nil {
				s.logf("передача %s для %s в %s ждёт: %v", state.Handoff.Work, state.Task, p.Name, err)
			}
		}
	}
	return nil
}

func appTaskHandoffChatID(state taskstate.State) string {
	key := sha256.Sum256([]byte(state.Root + "\n" + state.Task + "\n" + state.Handoff.Work))
	return fmt.Sprintf("as%x", key[:16])
}

func (s *server) startAppTaskHandoff(p *Project, state taskstate.State) error {
	handoff := state.Handoff
	sid := appTaskHandoffChatID(state)
	current, err := s.appTaskRecoveryStore(sid)
	if err != nil {
		return err
	}
	if current.Thread != "" {
		return nil
	}
	st := chatStore{Task: state.Task, Project: p.Name, Harness: handoff.Harness, Protocol: taskhead.CodexAppProtocol,
		TaskRun: true, Born: s.now().Unix()}
	if err := s.guardAppTaskHandoff(p, st); err != nil {
		return err
	}
	var h *Harness
	for _, candidate := range s.harnesses().Harnesses {
		if candidate.Name == handoff.Harness && candidate.Protocol == taskhead.CodexAppProtocol && candidate.HooksGap == "" {
			h = &candidate
			break
		}
	}
	if h == nil {
		return fmt.Errorf("подписка %s для рабочего чата недоступна", handoff.Harness)
	}
	if err := appTaskRecoveryQuota(p.Path, h.Name); err != nil {
		return err
	}
	tier, _ := s.pickTier(p.Path, state.Task, "")
	st.Model = h.tierModel(tier)
	if st.Model == "" {
		return fmt.Errorf("ярус %s недоступен в подписке %s", tier, h.Name)
	}
	return s.raiseAppTask(nil, p, sid, st, h, tier, runPrompt("in-progress", state.Task),
		appTaskStartOptions{handoff: handoff.Work, retryRun: handoff.Run}, appTaskMessage{})
}

func (s *server) assignAppTaskHandoff(p *Project, id, sid string, onlyUnassigned bool) error {
	bind := mainchat.Bind{Record: id, Chat: sid, Project: p.Name, Source: mainchat.ByWork}
	if !onlyUnassigned {
		return mainchat.Put(s.cfg.Home, bind)
	}
	data, err := s.readMainChatData()
	if err != nil {
		return err
	}
	if cur, exists := mainchat.Parse(data)[id]; exists {
		if cur.Chat == sid && cur.Project == p.Name && cur.Source == mainchat.ByWork {
			return nil
		}
		return errAppTaskRecoveryOwner
	}
	ok, err := mainchat.PutIfUnassigned(s.cfg.Home, bind)
	if err == nil && !ok {
		return errAppTaskRecoveryOwner
	}
	return err
}

func (s *server) restoreAppTaskHandoffOwner(p *Project, sid string, st chatStore, state taskstate.State) error {
	h, run := state.Handoff, state.Run
	if h == nil || !h.App || h.Cancelled || h.Run == "" || h.Returned == nil || run == nil ||
		run.ID != h.Run || run.Handoff != h.Work || !run.AppRecovery || run.AppRecoveryTerminal ||
		run.AppChat != sid || st.TaskRunID != run.ID || st.TaskRunPID != run.PID ||
		st.TaskRunRoot != state.Root || st.TaskRunSession != sid || st.Thread == "" ||
		appTaskHandoffChatID(state) != sid || appTaskRecoveryRunAlive(realHomeFn(), st.Task, run) {
		return errAppTaskRecoveryOwner
	}
	ok, err := s.appTaskRecoveryEligible(p, st)
	if err != nil {
		return err
	}
	if !ok {
		return errAppTaskRecoveryOwner
	}
	return s.assignAppTaskHandoff(p, st.Task, sid, true)
}
