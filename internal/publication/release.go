package publication

import (
	"slices"
)

// ForBranch reads local publication facts for the current destination.
func ForBranch(root, ref string) ([]Record, error) {
	dir, err := stateDir(root)
	if err != nil {
		return nil, err
	}
	all, err := records(dir)
	if len(all) == 0 || err != nil {
		return all, err
	}
	target, err := destination(root)
	if err != nil {
		return nil, err
	}
	project, err := projectKey(root)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(r Record) bool {
		return r.ProjectKey != project || r.RemoteKey != key(target) || r.Ref != ref
	}), nil
}

// Recover observes the recorded destination. It never sends a Git ref.
func Recover(root, ref string) error {
	dir, unlock, err := lock(root)
	if err != nil {
		return err
	}
	defer unlock()
	all, err := ForBranch(root, ref)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(all, func(r Record) bool { return r.State == "attempting" }) {
		return nil
	}
	target, err := destination(root)
	if err != nil {
		return err
	}
	conn, err := makeEndpoint(root, target)
	if err != nil {
		return err
	}
	tip, err := conn.tip(root, ref)
	if err != nil {
		return err
	}
	if err := conn.fetchMissing(root, ref, tip); err != nil {
		return err
	}
	_, err = reconcile(root, dir, conn.key, ref, tip)
	return err
}
