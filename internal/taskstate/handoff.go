package taskstate

import (
	"fmt"
	"path/filepath"

	"github.com/dronrider/devkit/internal/stage"
)

type Handoff struct {
	Work      string         `json:"work"`
	Kind      string         `json:"kind"`
	Round     int            `json:"round"`
	Tree      string         `json:"tree,omitempty"`
	Harness   string         `json:"harness"`
	WorkerPID int            `json:"workerPid,omitempty"`
	App       bool           `json:"app,omitempty"`
	Returned  *HandoffReturn `json:"returned,omitempty"`
	Run       string         `json:"run,omitempty"`
	Cancelled bool           `json:"cancelled,omitempty"`
}

func RecordHandoffWorker(home, root, task, work string, pid int) error {
	g, err := Acquire(home, root, task)
	if err != nil {
		return err
	}
	defer g.Close()
	h := g.State.Handoff
	if h == nil || h.Work != work || h.Returned != nil || pid <= 0 {
		return fmt.Errorf("исполнитель передачи %s не подтверждён", work)
	}
	h.WorkerPID = pid
	return g.Save()
}

type HandoffReturn struct {
	Code     *int   `json:"code,omitempty"`
	Baseline string `json:"baseline,omitempty"`
}

func RegisterHandoff(home, root, task string, next Handoff) error {
	if next.Work == "" || next.Kind == "" || next.Round < 1 || next.Harness == "" ||
		next.Returned != nil || next.Run != "" || next.Cancelled {
		return fmt.Errorf("неверные данные передачи")
	}
	g, err := Acquire(home, root, task)
	if err != nil {
		return err
	}
	defer g.Close()
	if g.State.Stopped {
		return fmt.Errorf("задача остановлена пользователем")
	}
	if prior := g.State.Handoff; prior != nil && prior.Work == next.Work {
		return nil
	}
	g.State.Handoff = &next
	return g.Save()
}

func ReturnHandoff(home, root, task, work string, outcome HandoffReturn) error {
	g, err := Acquire(home, root, task)
	if err != nil {
		return err
	}
	defer g.Close()
	h := g.State.Handoff
	if h == nil || h.Work != work || h.Returned != nil {
		return nil
	}
	h.Returned = &outcome
	return g.Save()
}

func PendingAppHandoffs(home string) ([]State, error) {
	files, err := filepath.Glob(filepath.Join(home, ".devkit", "task-state", "*", "*.json"))
	if err != nil {
		return nil, err
	}
	var pending []State
	for _, file := range files {
		state, err := read(file)
		if err != nil {
			continue
		}
		h := state.Handoff
		if state.Stopped || h == nil || !h.App || h.Returned == nil && h.Kind != stage.Review || h.Cancelled {
			continue
		}
		if h.Run != "" && (state.Run == nil || state.Run.ID != h.Run || !state.Run.AppRecovery ||
			state.Run.AppRecoveryTerminal || state.Run.Handoff != h.Work) {
			continue
		}
		if expected, _, err := Path(home, state.Root, state.Task); err == nil && expected == file {
			pending = append(pending, state)
		}
	}
	return pending, nil
}
