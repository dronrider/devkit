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
	a, err := workAdmission(root, codeRoot, id)
	if err != nil || a == nil {
		return err
	}
	return a.Confirm()
}

func workAdmission(root, codeRoot, id string) (*uigate.Admission, error) {
	project := uigate.LoadProject(root)
	a := project.LoadWorkAdmission(codeRoot, id)
	if project.Enforced && !a.Missing && a.Section != "" && a.Section != "check" {
		code, err := uigate.LocateTaskCode(root, codeRoot, id)
		if err != nil {
			return nil, fmt.Errorf("%s (error, material-unavailable): рабочее дерево не прочитано: %w", id, err)
		}
		a = project.LoadAdmissionAt(code.Root, code.Ref, id)
	}
	if a.Section == "check" || a.Missing {
		// Черновики, подготовленные и архивные записи тоже используют лестницу.
		return nil, nil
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
	return workAdmission(board, q.Root, q.ID)
}
