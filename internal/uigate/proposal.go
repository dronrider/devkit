package uigate

import "github.com/dronrider/devkit/internal/drafttx"

// ProposedDesignApproved checks a prepared task before its row and card exist.
func ProposedDesignApproved(root, id, doc string) bool {
	disk := diskSnapshot{root: root, images: make(map[string]drafttx.Image)}
	board, err := requireDoc(disk.read, boardPath)
	if err != nil {
		return false
	}
	location, err := LocateTaskCode(root, "", id)
	if err != nil {
		return false
	}
	in, material := readInput(disk.read, board, doc, root, location.Root, location.Ref, id, false)
	return Check(in).Code == "design-approved" && disk.confirm() == nil && material.confirm() == nil
}
