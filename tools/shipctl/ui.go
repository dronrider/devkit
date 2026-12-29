package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/freshtree"
	"github.com/dronrider/devkit/internal/uigate"
)

func readUIAdmission(boardRoot, boardRef, codeRoot, codeRef, id string, continuing bool) (uigate.Admission, error) {
	admission := uigate.LoadWorkAdmissionFromRef(boardRoot, boardRef, codeRoot, codeRef, id)
	if !admission.Enforced {
		return admission, nil
	}
	if err := admission.Result.Refusal(); err != nil {
		return admission, err
	}
	if continuing && admission.NeedsImplementationReceipt() {
		return admission, admission.Require()
	}
	return admission, nil
}

func changedUIAdmission(id string, err error) error {
	return uigate.SnapshotChanged(id, err).Refusal()
}

func confirmUIAdmissions(root string, admissions ...uigate.Admission) error {
	enforced := false
	for _, admission := range admissions {
		enforced = enforced || admission.Enforced
	}
	if !enforced {
		return nil
	}
	lock, err := drafttx.AcquireRead(root)
	if err != nil {
		return err
	}
	for _, admission := range admissions {
		if err := admission.Confirm(); err != nil {
			return errors.Join(err, lock.Close())
		}
	}
	return lock.Close()
}

func shipUIAdmissions(root, ref string, ids []string) ([]uigate.Admission, error) {
	admissions := make([]uigate.Admission, 0, len(ids))
	for _, id := range ids {
		admission, err := readUIAdmission(root, ref, root, ref, id, true)
		if err != nil {
			return nil, err
		}
		admissions = append(admissions, admission)
	}
	return admissions, nil
}

// releaseAdmissions checks the tasks a publication or installation can release.
func releaseAdmissions(root, ref string, b *board, ids []string) ([]uigate.Admission, error) {
	admissions, err := shipUIAdmissions(root, ref, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err := failureGate(b, id); err != nil {
			return nil, fmt.Errorf("состав поезда (%s) заблокирован: %w", strings.Join(ids, ", "), err)
		}
		if err := taskMoveGate(root, id); err != nil {
			return nil, fmt.Errorf("состав поезда (%s) не проходит ворота перевода в Check, выкат не запускался:\n%v",
				strings.Join(ids, ", "), err)
		}
	}
	return admissions, nil
}

type uiMergeCandidate struct {
	root, boardRef, source, before, main string
	admission                            uigate.Admission
	tree                                 string
	cleanup                              func()
}

func (c *uiMergeCandidate) rebase(sha string) (string, error) {
	if c.tree == "" {
		tree, _, cleanup, err := freshtree.Make(c.root, sha, freshtree.MergePrefix)
		if err != nil {
			return "", err
		}
		c.tree, c.cleanup = tree, cleanup
	}
	if out, err := git(c.tree, "rebase", c.main); err != nil {
		return "", fmt.Errorf("%w: ребейз на %s не прошёл:\n%s", errRebaseConflict, c.main, cmdoutFrame(c.tree, "git-rebase", out))
	}
	return c.tree, nil
}

func (c *uiMergeCandidate) confirm(base, sha string) error {
	id := c.admission.Result.Task
	current, err := readUIAdmission(c.root, c.boardRef, c.source, "", id, true)
	if err != nil {
		return err
	}
	if !current.Enforced || !reflect.DeepEqual(current.Result, c.admission.Result) || current.Section != "in-progress" {
		return changedUIAdmission(id, errors.New("действующий допуск или статус задачи изменились"))
	}
	candidate, err := readUIAdmission(c.root, sha, c.source, sha, id, true)
	if err != nil {
		return err
	}
	if !candidate.Enforced || candidate.Section != current.Section || !reflect.DeepEqual(candidate.Result, current.Result) {
		return changedUIAdmission(id, errors.New("в сливаемом коммите изменён допуск или его предпосылка"))
	}
	path := "docs/tasks/" + id + ".md"
	changes, err := git(c.root, "diff", "--name-only", base, sha, "--", path)
	if err != nil {
		return err
	}
	if changes != "" {
		doc, err := git(c.root, "show", sha+":"+path)
		if err != nil {
			return fmt.Errorf("в сливаемом коммите не прочитан файл задачи %s: %w", path, err)
		}
		if err := current.ConfirmIncoming(doc); err != nil {
			return err
		}
	}
	return confirmUIAdmissions(c.root, current, candidate)
}

func (c *uiMergeCandidate) merge(sha string, fromPrimary bool) (preSha, mergedSHA string, catchUps int, err error) {
	for {
		preSha, err = git(c.root, "rev-parse", c.main)
		if err != nil {
			return "", "", catchUps, err
		}
		if _, err = git(c.root, "merge-base", "--is-ancestor", preSha, sha); err == nil {
			break
		}
		if catchUps == catchUpLimit {
			return "", "", catchUps, fmt.Errorf("fast-forward не прошёл, доборов ребейза сделано %d: повторить merge", catchUps)
		}
		base, err := git(c.root, "merge-base", preSha, sha)
		if err != nil {
			return "", "", catchUps, err
		}
		board, err := rangeBoardOnly(c.root, base, preSha)
		if err != nil {
			return "", "", catchUps, err
		}
		if !board {
			return "", "", catchUps, fmt.Errorf("fast-forward не прошёл: %s изменился после прогона тестов", c.main)
		}
		tree, err := c.rebase(sha)
		if err != nil {
			return "", "", catchUps, err
		}
		if err = reviewAuditGate(tree, c.admission.Result.Task, true, ""); err != nil {
			return "", "", catchUps, err
		}
		sha, err = git(tree, "rev-parse", "HEAD")
		if err != nil {
			return "", "", catchUps, err
		}
		catchUps++
	}
	head, err := git(c.source, "rev-parse", "HEAD")
	if err != nil {
		return "", "", catchUps, fmt.Errorf("вершина ветки задачи не прочитана: %w", err)
	}
	if head != c.before {
		return "", "", catchUps, changedUIAdmission(c.admission.Result.Task, errors.New("ветка задачи изменилась во время проверки"))
	}
	if err = c.confirm(preSha, sha); err != nil {
		return "", "", catchUps, err
	}
	if _, err = mergeRecordPreflight(c.root, preSha, sha, c.admission.Result.Task); err != nil {
		return "", "", catchUps, err
	}
	if fromPrimary {
		if _, err = git(c.root, "checkout", c.main); err != nil {
			return "", "", catchUps, err
		}
	}
	if out, err := mergeFastForward(c.root, sha, c.admission.Result.Task, c.before); err != nil {
		return "", "", catchUps, fmt.Errorf("fast-forward не прошёл:\n%s", cmdoutFrame(c.root, "git-merge", strings.TrimSpace(out+"\n"+err.Error())))
	}
	return preSha, sha, catchUps, nil
}

func (c *uiMergeCandidate) prepareCleanup(branch, wt, sha string) error {
	if sha == c.before {
		return nil
	}
	if wt == "" {
		_, err := git(c.root, "update-ref", "refs/heads/"+branch, sha, c.before)
		return err
	}
	head, err := git(wt, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != c.before {
		return fmt.Errorf("ветка %s изменилась во время слияния", branch)
	}
	_, err = git(wt, "reset", "--keep", sha)
	return err
}
