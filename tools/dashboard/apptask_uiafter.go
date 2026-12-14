package main

import (
	"errors"
	"net/http"

	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/uigate"
)

func appUIApprovedSnapshotID(root, task string) string {
	admission := uigate.LoadProject(root).LoadWorkAdmission(root, task)
	switch admission.Result.Code {
	case "design-approved", "waiver-approved":
		if admission.Enforced && admission.Require() == nil {
			return admission.Result.Snapshot
		}
	}
	return ""
}

func (s *server) appUIAfterRow(p *Project, task string) (boardRow, error) {
	raw, err := boardJSON(s.cfg.Home, p.Path)
	if err != nil {
		return boardRow{}, err
	}
	rows, err := parseBoardRows(raw)
	if err != nil {
		return boardRow{}, err
	}
	return rows[task], nil
}

func (s *server) markAppUIAfter(p *Project, a *appTask) error {
	row, err := s.appUIAfterRow(p, a.task)
	if err != nil {
		return err
	}
	if row.Sect != "backlog" || len(row.HeldBy) == 0 {
		return nil
	}
	snapshot := appUIApprovedSnapshotID(p.Path, a.task)
	if snapshot == "" {
		return nil
	}
	state, err := taskstate.Acquire(a.home, a.root, a.task)
	if err != nil {
		return err
	}
	defer state.Close()
	run := state.State.Run
	if state.State.Stopped || state.State.UIOrder == "" || state.State.UIDelivery != nil ||
		run == nil || run.AppChat != a.sid || run.PID != a.pid {
		return nil
	}
	run.UIAfter = &taskstate.UIAfterWait{Snapshot: snapshot, Tasks: row.HeldBy}
	return state.Save()
}

func (s *server) appUIAfterReady(p *Project, sid, task, snapshot string) (bool, error) {
	if err := s.appTaskRecoveryOwner(p, sid, task); err != nil {
		if errors.Is(err, errAppTaskRecoveryOwner) {
			return false, nil
		}
		return false, err
	}
	row, err := s.appUIAfterRow(p, task)
	if err != nil {
		return false, err
	}
	if (row.Sect != "backlog" && row.Sect != "in-progress") || len(row.HeldBy) != 0 {
		return false, nil
	}
	if snapshot == "" || appUIApprovedSnapshotID(p.Path, task) != snapshot {
		return false, nil
	}
	ready, err := s.appTaskWaitsClear(p, task)
	if err != nil || !ready {
		return ready, err
	}
	_, status, err := s.taskctlDo(p.Path, "move", task, "in-progress", "--dry-run")
	if status == http.StatusBadGateway {
		return false, err
	}
	return err == nil, nil
}

func (s *server) guardAppUIAfter(p *Project, sid, task, snapshot string) error {
	ready, err := s.appUIAfterReady(p, sid, task, snapshot)
	if err != nil {
		return err
	}
	if !ready {
		return errors.New("согласованный снимок или условия старта изменились")
	}
	return nil
}

// resumeAppUIAfter вызывается внутри замка запуска исходного чата.
func (s *server) resumeAppUIAfter(p *Project, sid string, st chatStore, state taskstate.State) error {
	run := state.Run
	wait := run.UIAfter
	if state.Stopped || run.AppRecoveryTerminal || state.UIOrder == "" || len(wait.Tasks) == 0 ||
		appTaskRecoveryRunAlive(realHomeFn(), st.Task, run) ||
		st.TaskRunRoot != state.Root || st.TaskRunSession != sid || st.Thread == "" {
		return nil
	}
	if delivery := state.UIDelivery; delivery != nil && (delivery.Chat != sid || delivery.Thread != st.Thread) {
		return nil
	}
	ready, err := s.appUIAfterReady(p, sid, st.Task, wait.Snapshot)
	if err != nil || !ready {
		return err
	}
	if run.AppRecoveryAttempts >= appTaskRecoveryLimit {
		s.appTaskRecoveryFailure(sid, p.Path, st.Task, run.PID, errors.New("исчерпаны попытки передать сохранённый заказ UI"))
		return nil
	}
	h, err := s.appTaskRecoveryHarness(st)
	if err != nil {
		s.appTaskRecoveryNote(sid, err.Error(), true, "ui-after-harness-"+run.ID)
		return nil
	}
	if err = appTaskRecoveryQuota(p.Path, h.Name); err != nil {
		s.appTaskRecoveryNote(sid, err.Error(), true, "ui-after-quota-"+run.ID)
		return nil
	}
	st.TaskRunID = run.ID
	err = s.raiseAppTask(nil, p, sid, st, h, "", state.UIOrder, appTaskStartOptions{uiAfterSnapshot: wait.Snapshot}, appTaskMessage{})
	if err != nil {
		s.appTaskRecoveryFailure(sid, p.Path, st.Task, 0, err)
	}
	return err
}
