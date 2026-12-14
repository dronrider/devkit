package taskhead

import (
	"fmt"
	"strings"

	"github.com/dronrider/devkit/internal/uigate"
)

// GuardWork applies the UI policy to a work order or to the next work pass.
func GuardWork(root, id string) error {
	return GuardWorkAt(root, root, id)
}

// GuardWorkAt keeps the board separate from the code checkout when a project
// uses a side board.
func GuardWorkAt(root, codeRoot, id string) error {
	a, err := workAdmission(root, codeRoot, id, false)
	if err != nil || a == nil {
		return err
	}
	return a.Confirm()
}

// GuardClassificationLaunchAt checks that the task still needs its first UI
// classification. This mode never grants admission to work.
func GuardClassificationLaunchAt(root, codeRoot, id string) error {
	a := uigate.LoadProject(root).LoadWorkAdmission(codeRoot, id)
	if a.NeedsClassificationForLaunch() {
		return a.Confirm()
	}
	if err := a.Require(); err != nil {
		return err
	}
	return fmt.Errorf("%s: подготовка классификации требуется только для задачи из Backlog без раздела «Проектирование UI»", id)
}

func GuardPreparationLaunchAt(root, codeRoot, id string) error {
	return uigate.LoadProject(root).LoadWorkAdmission(codeRoot, id).RequirePreparation()
}

func workAdmission(root, codeRoot, id string, allowPreparation bool) (*uigate.Admission, error) {
	project := uigate.LoadProject(root)
	a := project.LoadWorkAdmission(codeRoot, id)
	if a.Section == "check" || a.Missing {
		// Черновики, подготовленные и архивные записи тоже используют лестницу.
		return nil, nil
	}
	if allowPreparation && a.Section == "backlog" && a.Enforced && a.Result.Status == uigate.NotReady {
		return &a, a.RequirePreparation()
	}
	if err := a.Require(); err != nil {
		return nil, err
	}
	return &a, nil
}

func (q Request) admissionForWork() (*uigate.Admission, error) {
	if strings.HasPrefix(q.Order, "Разбери неизвестный отказ конвейера ") ||
		strings.HasPrefix(q.Order, ReplyOrderPrefix) ||
		(q.AppServer != nil && q.AppServer.ReplyOnce) {
		return nil, nil
	}
	board := q.BoardRoot
	if board == "" {
		board = q.Root
	}
	return workAdmission(board, q.Root, q.ID, q.AllowUIPreparation)
}
