package taskhead

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/trace"
)

// HandoffBaseline вычисляет отпечаток готовности из вершины ветки, разделов
// ревью и времени последнего зелёного regcheck. Вызывающий сохраняет его
// после отказа делегата и сравнивает при повторном подъёме.
func HandoffBaseline(root, tree, id string) (string, error) {
	if tree == "" {
		tree = root
	}
	head, err := gitrun.Run(tree, []string{"rev-parse", "--verify", "HEAD"}, gitrun.DefaultTimeout)
	if err != nil {
		return "", err
	}
	paths := []string{tree}
	if root != tree {
		paths = append(paths, root)
	}
	review := sha256.New()
	for _, dir := range paths {
		card, err := os.ReadFile(filepath.Join(dir, "docs", "tasks", id+".md"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		review.Write([]byte(strings.Join(taskform.SectionLines(string(card), taskform.Review), "\n")))
		review.Write([]byte{0})
	}
	green, _ := trace.LastGreenRegcheck(filepath.Join(tree, trace.RunLogPath))
	return fmt.Sprintf("%s %x %d", strings.TrimSpace(head), review.Sum(nil), green.Unix()), nil
}

func (q Request) prepareHandoff(h *taskstate.Handoff) error {
	root := stage.MainRoot(q.Root)
	rec, err := stage.Load(stage.Path(q.Home, root, q.ID))
	if err != nil {
		return err
	}
	if live, active := rec.Live(); active && live.Work == h.Work && live.Kind == h.Kind && rec.Round(live.Kind) == h.Round {
		if _, err = stage.CloseWork(q.Home, root, q.ID, h.Kind, h.Work, time.Now(), ""); err != nil {
			return err
		}
		if rec, err = stage.Load(stage.Path(q.Home, root, q.ID)); err != nil {
			return err
		}
	}
	last, ok := rec.LastEndedWork()
	if _, active := rec.Live(); active || !ok || last.Work != h.Work || last.Kind != h.Kind || rec.Round(last.Kind) != h.Round {
		return fmt.Errorf("передача %s ждёт закрытия исходного этапа", h.Work)
	}
	if code := h.Returned.Code; code != nil && *code != 0 {
		baseline, err := HandoffBaseline(root, h.Tree, q.ID)
		if err != nil {
			return err
		}
		if baseline == h.Returned.Baseline {
			return fmt.Errorf("работа %s вернулась с кодом %d, ждём изменения ветки, карточки ревью или зелёного regcheck", h.Work, *code)
		}
	}
	if q.HandoffGuard != nil {
		return q.HandoffGuard()
	}
	return nil
}
