package main

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"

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
				s.appTaskFind("", p.Path, state.Task) != nil {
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
