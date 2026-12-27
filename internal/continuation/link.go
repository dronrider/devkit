package continuation

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/taskstate"
)

const preserveManualStop = true

func CheckFree(home, root, id string) error {
	return checkFree(home, root, id, !preserveManualStop)
}

func checkFree(home, root, id string, allowStopped bool) error {
	path, err := location(root, id)
	if err != nil {
		return err
	}
	state, err := taskstate.Read(home, root, id)
	if err != nil {
		return err
	}
	if state.Run != nil || state.Stopped && !allowStopped || state.Handoff != nil || state.Review != nil {
		return fmt.Errorf("сверьте запуск и остановку %s в %s", id, root)
	}
	common, err := drafttx.ServiceDir(root)
	if err != nil {
		return err
	}
	ask := chat.AskPath(root, chat.TaskName(id))
	q, err := publication.CurrentRequest(root)
	if err != nil {
		return err
	}
	if q != nil && !q.Invalidated {
		for _, task := range q.Tasks {
			if task.ID == id {
				return fmt.Errorf("сверьте прежний вопрос о публикации %s в %s", q.ID, root)
			}
		}
	}
	for _, name := range []string{path, ask, stage.Path(home, root, id), filepath.Join(common, "plan-progress", id+".json")} {
		if _, err := os.Lstat(name); err == nil {
			return fmt.Errorf("у %s в %s есть собственные записи. Сверьте владельца и запуск до передачи", id, root)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("не удалось сверить запись %s: %w", name, err)
		}
	}
	return nil
}

func CheckReturn(l tasklink.Link, session string) error {
	path, err := location(l.Chat.Root, l.ID)
	if err != nil {
		return err
	}
	r, err := read(path)
	if err != nil {
		return err
	}
	if session != l.Session || !l.Accepts(r.Owner.Adapter, r.Owner.Mode, r.Owner.SessionID) || r.Launch != l.RunID {
		return fmt.Errorf("сверьте запуск %s и владельца в исходном чате", l.ID)
	}
	if r.Delivery != nil && (r.Delivery.State == "unknown" || r.Delivery.ClaimPending) {
		return fmt.Errorf("нет подтверждения доставки %s. Сверьте приём в исходном чате до возврата", r.Delivery.AssignmentID)
	}
	return nil
}
