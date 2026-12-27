package continuation

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/taskstate"
)

// Recover keeps the physical task in B and moves control to the same owner
// in A. The caller holds the session lock and supplies B's saved receipt.
func (e Engine) Recover(a, b, id string, source Source, proof Binding) error {
	if _, err := plans.TaskPath(id); err != nil {
		return err
	}
	if a == b || !filepath.IsAbs(a) || !filepath.IsAbs(b) || !source.valid() || source.Adapter != "codex" || source.Mode != "standalone" {
		return fmt.Errorf("укажите два разных проекта из исходного чата Codex")
	}
	roots := []string{a, b}
	slices.Sort(roots)
	for _, root := range roots {
		release, err := tasklink.Acquire(root, id)
		if err != nil {
			return err
		}
		defer release()
	}
	for _, root := range roots {
		release, err := tasklink.TryBoardFence(root)
		if err != nil {
			return fmt.Errorf("повторите восстановление после завершения записи доски %s: %w", root, err)
		}
		defer release()
	}
	guards := make(map[string]*taskstate.Guard)
	for _, root := range roots {
		g, err := taskstate.TryAcquire(e.Home, root, id)
		if err != nil {
			return fmt.Errorf("повторите восстановление после завершения записи запуска %s в %s: %w", id, root, err)
		}
		defer g.Close()
		guards[root] = g
	}
	for _, root := range roots {
		board, err := drafttx.TryAcquireSnapshot(root)
		if err != nil {
			return err
		}
		defer board.Close()
	}
	l, staged, active, err := tasklink.PrepareRecovery(a, b, id, source.SessionID, proof.RunID)
	if err != nil {
		return err
	}
	other, err := plans.ReadTask(a, id)
	if err != nil {
		return fmt.Errorf("сверьте действующий и архивный планы %s в исходной копии: %w", id, err)
	}
	if other != nil {
		return fmt.Errorf("в исходной копии найден самостоятельный план %s. Сверьте обе истории до восстановления", id)
	}
	if active {
		if _, err := tasklink.Lookup(a, id); err != nil {
			return err
		}
		path, err := location(a, id)
		if err != nil {
			return err
		}
		owner, err := read(path)
		if err != nil {
			return err
		}
		if owner.Owner != source || owner.Launch != l.RunID {
			return fmt.Errorf("сверьте владельца запуска %s в исходной копии", id)
		}
		return nil
	}

	path, err := localLocation(b, id)
	if err != nil {
		return err
	}
	r, err := read(path)
	if err != nil {
		return err
	}
	if r.Binding != proof || r.Owner != source || r.Launch != "" || r.ProjectID != plannext.ProjectID(b) {
		return fmt.Errorf("владелец и запуск %s в %s не подтверждены. Сверьте agentctl codex status в рабочей копии", id, b)
	}
	if r.Delivery != nil || r.Turn != nil || r.Retired {
		return fmt.Errorf("сверьте доставку и завершение поручения %s в прежнем запуске до восстановления", id)
	}
	state := guards[b].State
	if state.Run != nil || state.Handoff != nil || state.Review != nil {
		return fmt.Errorf("сверьте исполнителя и передачу %s в %s", id, b)
	}
	if _, err := os.Lstat(chat.AskPath(b, chat.TaskName(id))); err == nil {
		return fmt.Errorf("сверьте открытый вопрос %s с владельцем в %s", id, b)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("не удалось сверить вопрос %s в %s: %w", id, b, err)
	}
	for _, root := range roots {
		release, err := publication.LockLocal(root)
		if err != nil {
			return err
		}
		defer release()
	}
	if err := checkFree(e.Home, a, id, preserveManualStop); err != nil {
		return err
	}
	if !staged {
		if err := plannext.StageRecovery(l); err != nil {
			return err
		}
		r.Launch = l.RunID
		r.ProjectID = plannext.ProjectID(a)
		// With no outstanding assignment the first Stop can offer the current
		// step. Subsequent attempts must preserve the same delivery and progress.
		r.Progress = ""
		if state.Stopped || guards[a].State.Stopped {
			r.Active = false
		}
		if err := write(filepath.Join(l.Dir(), "owner.json"), r); err != nil {
			return err
		}
	} else if err := checkStaged(l); err != nil {
		return err
	}
	if state.Stopped && !guards[a].State.Stopped {
		guards[a].State.Stopped = true
		if err := guards[a].Save(); err != nil {
			return err
		}
	}
	if err := publication.RecoverQuestion(b, id); err != nil {
		return err
	}
	return l.CommitRecovery()
}

func checkStaged(l tasklink.Link) error {
	r, err := read(filepath.Join(l.Dir(), "owner.json"))
	if err != nil {
		return err
	}
	if r.Launch != l.RunID || r.RunID != l.RunID || !l.Accepts(r.Owner.Adapter, r.Owner.Mode, r.Owner.SessionID) || r.ProjectID != plannext.ProjectID(l.Chat.Root) {
		return fmt.Errorf("сверьте незавершённую запись запуска %s в исходном проекте", l.ID)
	}
	return nil
}
