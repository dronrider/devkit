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
	if project.Enforced {
		code, err := uigate.TaskCodeRoot(codeRoot, id)
		if err != nil {
			return nil, fmt.Errorf("%s (error, material-unavailable): рабочее дерево не прочитано: %w", id, err)
		}
		codeRoot = code
	}
	a := project.LoadWorkAdmission(codeRoot, id)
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
	return workAdmission(q.Root, q.Root, q.ID)
}
