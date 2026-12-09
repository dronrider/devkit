package uigate

import (
	"fmt"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
)

type Project struct {
	Enforced bool

	root, ref string
	git       gitSnapshot
	policy    Policy
	disk      diskSnapshot
	code      string
	err       error
}

// LoadProject samples the policy once for a pass through the board.
func LoadProject(boardRoot string) Project {
	return loadProject(boardRoot, "")
}

func loadProject(root, ref string) Project {
	p := Project{root: root, ref: ref, disk: diskSnapshot{root: root, images: make(map[string]drafttx.Image)}}
	var policyText string
	var present bool
	var diskErr error
	if ref == "" {
		policyText, present, diskErr = p.disk.read(PolicyPath)
	}
	g, gitErr := captureGit(root, ref)
	p.git = g
	if diskErr != nil {
		return p.fail("policy-unavailable", diskErr)
	}
	if gitErr != nil {
		if present || ref != "" {
			return p.fail("policy-unavailable", gitErr)
		}
		return p
	}
	committed, tracked, err := g.read(PolicyPath)
	if err != nil {
		return p.fail("policy-unavailable", err)
	}
	if ref == "" {
		if err := checkBoardBranch(g, tracked); err != nil {
			return p.fail("policy-checkout", err)
		}
	}
	if ref == "" && (present != tracked || policyText != committed) {
		return p.fail("policy-uncommitted", fmt.Errorf("файл политики допуска UI отличается от Git-редакции"))
	}
	history, err := g.run("log", "--first-parent", "--diff-filter=A", "--format=%H", g.commit, "--", PolicyPath)
	if err != nil {
		return p.fail("policy-unavailable", err)
	}
	introductions := strings.Fields(history)
	if !tracked {
		if len(introductions) > 0 {
			return p.fail("policy-unavailable", fmt.Errorf("файл действующей политики допуска UI удалён"))
		}
		return p
	}
	p.Enforced = true
	p.policy, err = verifyPolicy(committed)
	if err != nil {
		return p.fail("policy-invalid", err)
	}
	if len(introductions) > 0 {
		initial := g
		initial.commit = introductions[len(introductions)-1]
		original, err := requireDoc(initial.read, PolicyPath)
		if err != nil {
			return p.fail("policy-unavailable", err)
		}
		anchor, err := verifyPolicy(original)
		if err != nil || anchor.BoardCommit != p.policy.BoardCommit {
			return p.fail("policy-invalid", fmt.Errorf("исходный коммит в файле политики изменён после включения"))
		}
	}
	return p
}

// checkBoardBranch keeps an older primary checkout from disabling an active
// policy or interpreting a stale card as the current board.
func checkBoardBranch(head gitSnapshot, tracked bool) error {
	refs, err := head.run("for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/main", "refs/heads/master")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(refs, "\n") {
		ref, commit, ok := strings.Cut(line, " ")
		if !ok || (ref != "refs/heads/main" && ref != "refs/heads/master") {
			continue
		}
		if commit == head.commit {
			return nil
		}
		main := head
		main.commit = commit
		_, active, err := main.read(PolicyPath)
		if err != nil {
			return err
		}
		if tracked || active {
			return fmt.Errorf("доска не на вершине %s, перейдите на эту ветку и повторите", strings.TrimPrefix(ref, "refs/heads/"))
		}
		return nil
	}
	return nil
}

func (p Project) fail(code string, err error) Project {
	p.Enforced, p.code, p.err = true, code, err
	return p
}

func (p Project) Confirm() error {
	if err := p.disk.confirm(); err != nil {
		return err
	}
	if p.git.commit != "" {
		return p.git.confirm()
	}
	return nil
}
