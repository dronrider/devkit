package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/drafttx"
)

func applyPublicationFixture(t *testing.T, title string) (string, string, preparedView, preparedChatAnswer, []byte) {
	t.Helper()
	root := setup(t)
	gitSetup(t, root)
	kit, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVKIT_HOME", kit)
	remote := t.TempDir()
	gitOut(t, remote, "init", "--bare", "-b", "main")
	gitOut(t, root, "remote", "add", "origin", remote)
	gitOut(t, root, "push", "-u", "origin", "main")
	if _, err = cmdDraft(root, title, "mid", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	const source = "XR-008"
	raw, err := cmdDraftPrepared(root, source)
	if err != nil {
		t.Fatal(err)
	}
	var view preparedView
	if err = json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	card := draftproposal.Proposal{ID: "first", Revision: 1, Outcome: "add", Title: "Первая", Text: fixtureTaskBody, BoardType: "task", Rank: "0+1+1+0+1", Size: "M", Accept: "agent"}
	second := card
	second.ID, second.Title, second.After = "second", "Вторая", []string{"first"}
	payload, err := json.Marshal(map[string]any{"complete": true, "proposals": []draftproposal.Proposal{card, second}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err = cmdDraftPreparedSave(root, source, view.Snapshot, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	a := preparedChatAnswer{Tree: root, Snapshots: []draftproposal.Snapshot{{Source: source, Digest: view.Basis, Revision: view.State.PackRevision}}}
	for _, p := range view.State.Proposals {
		a.Decisions = append(a.Decisions, draftproposal.Decision{Source: source, Proposal: p.ID, Revision: 1, Action: "accept"})
	}
	request, err := json.Marshal(draftproposal.ConfirmRequest{Snapshots: a.Snapshots, Decisions: a.Decisions})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cmdDraftPreparedConfirm(root, request, CommitOpts{requireRepeated: true}); err == nil || !strings.Contains(err.Error(), "разбор изменился до публикации") {
		t.Fatalf("expected retry to reject an unapplied decision: %v", err)
	}
	input, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cmdPreparedChatAsk(root, source, nil, askDeps{Main: root}, func(string) string { return "" }); err != nil {
		t.Fatal(err)
	}
	if _, err = cmdPreparedChatAnswer(root, source, input, CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	return root, remote, view, a, input
}

func TestPreparedAnswerPublishesAppliedTasks(t *testing.T) {
	root, remote, view, a, input := applyPublicationFixture(t, "исходник")
	source := a.Snapshots[0].Source
	var err error
	if err = os.WriteFile(filepath.Join(root, "other"), []byte("unrelated"), 0644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "other")
	opts := CommitOpts{Msg: "docs(tasks): XR-008 повтор", Push: true}
	initial := gitOut(t, root, "rev-parse", "HEAD")
	if _, err = cmdPreparedChatAnswer(root, source, input, CommitOpts{}); err != nil || gitOut(t, root, "rev-parse", "HEAD") != initial {
		t.Fatalf("read-only: %v", err)
	}
	for _, name := range []string{boardPath(root), taskFilePath(root, view.Assigned["first"]), draftPath(root, source), draftproposal.PreparedPath(root, source)} {
		original, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(name, append(original, []byte("другая работа\n")...), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = cmdPreparedChatAnswer(root, source, input, opts); err == nil || gitOut(t, root, "rev-parse", "HEAD") != initial {
			t.Fatalf("published unrelated changes: %s", name)
		}
		if err = os.WriteFile(name, original, 0644); err != nil {
			t.Fatal(err)
		}
	}
	a.Snapshots[0].Digest += "stale"
	stale, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cmdPreparedChatAnswer(root, source, stale, opts); err == nil {
		t.Fatal("stale answer")
	}
	// Local commit succeeds, but origin rejects the first push.
	reject := filepath.Join(remote, "hooks", "pre-receive")
	gitOut(t, root, "push", "origin", "HEAD:refs/heads/parallel")
	writeHook(t, root, "post-commit", "#!/bin/sh\ngit branch parallel HEAD && git symbolic-ref HEAD refs/heads/parallel\n")
	if err = os.WriteFile(reject, []byte("#!/bin/sh\ncat > received\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err = cmdPreparedChatAnswer(root, source, input, opts); err == nil {
		t.Fatal("missing push failure")
	}
	received, err := os.ReadFile(filepath.Join(remote, "received"))
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(received)), " refs/heads/main") || headBranch(root) != "parallel" {
		t.Fatalf("push destination after checkout: %q %v", received, err)
	}
	gitOut(t, root, "switch", "main")
	saved := gitOut(t, root, "rev-parse", "HEAD")
	if saved == initial || gitOut(t, remote, "rev-parse", "main") != initial {
		t.Fatal("expected one local commit")
	}
	if err = os.WriteFile(reject, []byte("#!/bin/sh\n"+boardLockProbe(t, root)+"exit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	// An unrelated upstream already has the commit, origin still does not.
	alternate := t.TempDir()
	gitOut(t, alternate, "init", "--bare", "-b", "main")
	gitOut(t, root, "remote", "add", "alternate", alternate)
	gitOut(t, root, "push", "-u", "alternate", "main")
	out, err := cmdPreparedChatAnswer(root, source, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	head := gitOut(t, root, "rev-parse", "HEAD")
	if head != saved || gitOut(t, remote, "rev-parse", "main") != head || !strings.Contains(out, `"repeated":true`) || !strings.Contains(out, "запушено в origin/main") {
		t.Fatalf("publication missing: %s", out)
	}
	for _, name := range []string{draftRel(source), draftproposal.PreparedRel(source), boardPath(""), taskFilePath("", view.Assigned["first"]), taskFilePath("", view.Assigned["second"])} {
		gitOut(t, remote, "cat-file", "-e", "main:"+name)
	}
	if !strings.Contains(gitOut(t, remote, "show", "main:"+boardPath("")), "[после "+view.Assigned["first"]+"]") {
		t.Fatal("dependency missing")
	}
	if gitOut(t, root, "diff", "--cached", "--name-only") != "other" {
		t.Fatal("changed index")
	}
	if _, err = cmdPreparedChatAnswer(root, source, input, opts); err != nil || gitOut(t, root, "rev-parse", "HEAD") != head {
		t.Fatalf("duplicate: %v", err)
	}

	// The tracking ref for a non-default branch survived a change of remote.
	gitOut(t, root, "switch", "-c", "queue")
	gitOut(t, root, "push", "-u", "origin", "queue")
	empty := t.TempDir()
	gitOut(t, empty, "init", "--bare", "-b", "main")
	gitOut(t, root, "remote", "set-url", "origin", empty)
	if _, err = cmdPreparedChatAnswer(root, source, input, opts); err == nil {
		t.Fatal("stale origin/queue accepted")
	}
}

func TestPreparedAnswerOriginalDraftCLI(t *testing.T) {
	root, _, _, answer, input := applyPublicationFixture(t, "диапазон 1\u20132, площадь 2\u00d73")
	source := answer.Snapshots[0].Source
	req := draftproposal.ConfirmRequest{}
	req.Snapshots = append(req.Snapshots, answer.Snapshots[0], answer.Snapshots[0])
	_, _, flagErr := prepareConfirmationPublicationRetry(root, req, confirmationPlan{}, CommitOpts{originalDraftPath: "original.md"}, "main")
	if flagErr == nil || !strings.Contains(flagErr.Error(), "--original-draft") {
		t.Fatalf("expected single-source diagnostic: %v", flagErr)
	}
	path := draftPath(root, source)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	originalPath := filepath.Join(t.TempDir(), "original.md")
	if err = os.WriteFile(originalPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	normalized := strings.NewReplacer("\u2013", "-", "\u00d7", "*").Replace(string(raw))
	initial := gitOut(t, root, "rev-parse", "HEAD")
	for _, revision := range []string{normalized + "чужой текст", normalized} {
		if err = os.WriteFile(path, []byte(revision), 0644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", ".", "-C", root, "draft", "prepared", "answer", source, "--original-draft", originalPath, "-m", "docs(tasks): XR-008 повтор с исходником")
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.CombinedOutput()
		if revision != normalized {
			if err == nil || gitOut(t, root, "rev-parse", "HEAD") != initial {
				t.Fatalf("accepted different draft: %s", out)
			}
		} else if err != nil || gitOut(t, root, "show", "HEAD:"+draftRel(source)) != strings.TrimSpace(normalized) {
			t.Fatalf("expected normalized draft: %s %v", out, err)
		}
	}
}

func TestRestoreAcceptedSourceTypography(t *testing.T) {
	root := t.TempDir()
	const source = "XR-008"
	const original = "1\u20132\n2\u00d73\n"
	const normalized = "1-2\n2*3\n"
	path := draftPath(root, source)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	originalPath := filepath.Join(root, "original.md")
	if err := os.WriteFile(originalPath, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	for _, current := range []string{"1-2\n2*4\n", "1-2\n2*3", normalized} {
		if err := os.WriteFile(path, []byte(current), 0600); err != nil {
			t.Fatal(err)
		}
		err := restoreAcceptedSource(root, source, "key", originalPath, draftproposal.State{Version: 1})
		want := current
		if current == normalized {
			if err != nil {
				t.Fatal(err)
			}
			want = original
		} else if err == nil {
			t.Fatalf("accepted changed source %q", current)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("source after %q: got %q, want %q, err %v", current, got, want, err)
		}
	}
}

func TestPreparedAnswerPinsContentsBeforeCommit(t *testing.T) {
	root, remote, _, answer, input := applyPublicationFixture(t, "исходник")
	board, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	writeHook(t, root, "post-index-change", "#!/bin/sh\nif test ! -e edited && git ls-files --error-unmatch docs/tasks/XR-009.md >/dev/null 2>&1; then touch edited; echo external >> docs/TASKS.md; fi\n")
	opts := CommitOpts{Msg: "docs(tasks): XR-008 сохранить подтверждённые файлы", Push: true}
	if _, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, opts); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, remote, "show", "main:docs/TASKS.md"); got != strings.TrimSpace(string(board)) {
		t.Fatal("published external edit")
	}
	current, err := os.ReadFile(boardPath(root))
	if err != nil || !bytes.Equal(current, append(board, []byte("external\n")...)) {
		t.Fatalf("external edit was lost: %v", err)
	}
}

func TestPreparedAnswerRejectedCommitPreservesIndex(t *testing.T) {
	root, _, _, answer, input := applyPublicationFixture(t, "исходник")
	gitOut(t, root, "add", "docs/TASKS.md")
	before := gitOut(t, root, "write-tree")
	head := gitOut(t, root, "rev-parse", "HEAD")
	writeHook(t, root, "pre-commit", "#!/bin/sh\necho denied >&2\nexit 1\n")
	opts := CommitOpts{Msg: "docs(tasks): XR-008 отказ при коммите"}
	_, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, opts)
	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("expected pre-commit rejection: %v", err)
	}
	if gitOut(t, root, "write-tree") != before || gitOut(t, root, "rev-parse", "HEAD") != head {
		t.Fatal("rejected publication changed index or HEAD")
	}
}

func TestCommitRepeatedAnswerDeletionAndMode(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	path := draftRel("XR-009")
	if err := os.MkdirAll(draftsDir(root), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, path), []byte("duplicate"), 0644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", path)
	gitOut(t, root, "commit", "-m", "docs(tasks): XR-009 duplicate")
	if err := os.Remove(filepath.Join(root, path)); err != nil {
		t.Fatal(err)
	}
	board, err := drafttx.Read(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	board.Mode = 0755
	changes := []drafttx.Change{{Path: path}, {Path: boardPath(""), After: board}}
	revision, err := commitRepeatedAnswer(root, "docs(tasks): XR-009 drop", "main", changes)
	if err != nil {
		t.Fatal(err)
	}
	if gitOut(t, root, "ls-tree", revision, "--", path) != "" || !strings.HasPrefix(gitOut(t, root, "ls-tree", revision, "--", boardPath("")), "100755 ") {
		t.Fatal("expected deletion and executable mode in commit")
	}
	if gitOut(t, root, "diff", "--cached", "--name-only") != "" {
		t.Fatal("index differs from commit")
	}
}

func TestPreparedConfirmPublishesDrop(t *testing.T) {
	root, view := conclusionFixture(t)
	if _, err := cmdDraft(root, "Дубликат", "mid", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	gitSetup(t, root)
	remote := t.TempDir()
	gitOut(t, remote, "init", "--bare", "-b", "main")
	gitOut(t, root, "remote", "add", "origin", remote)
	gitOut(t, root, "push", "-u", "origin", "main")
	const target = "XR-009"
	if gitOut(t, remote, "ls-tree", "main", "--", draftRel(target)) == "" {
		t.Fatal("missing target in origin")
	}
	drop := draftproposal.Proposal{ID: "duplicate", Revision: 1, Outcome: "drop", Target: target, Reason: "Дубликат"}
	payload, err := json.Marshal(map[string]any{"complete": true, "proposals": []draftproposal.Proposal{drop}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cmdDraftPreparedSave(root, view.ID, view.Snapshot, payload); err != nil {
		t.Fatal(err)
	}
	data := conclusionRequest(conclusionView(t, root))
	if _, err = cmdDraftPreparedConfirm(root, data, CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	opts := CommitOpts{Msg: "docs(tasks): XR-008 убрать дубликат", Push: true}
	if _, err = cmdDraftPreparedConfirm(root, data, opts); err != nil {
		t.Fatal(err)
	}
	if gitOut(t, remote, "ls-tree", "main", "--", draftRel(target)) != "" {
		t.Fatal("dropped draft still exists in origin")
	}
}

func TestPreparedAnswerRefusesPushAfterPreCommitSwitch(t *testing.T) {
	root, remote, _, answer, input := applyPublicationFixture(t, "исходник")
	initial := gitOut(t, remote, "rev-parse", "main")
	gitOut(t, root, "branch", "parallel")
	writeHook(t, root, "pre-commit", "#!/bin/sh\ngit symbolic-ref HEAD refs/heads/parallel\n")
	opts := CommitOpts{Msg: "docs(tasks): XR-008 смена ветки", Push: true}
	if _, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, opts); err == nil {
		t.Fatal("expected refusal after unexpected ref change")
	}
	if gitOut(t, remote, "rev-parse", "main") != initial {
		t.Fatal("pushed another branch to origin/main")
	}
}

func TestPreparedAnswerBlocksConcurrentSwitch(t *testing.T) {
	for _, push := range []bool{false, true} {
		t.Run(map[bool]string{false: "local", true: "push"}[push], func(t *testing.T) {
			root, remote, _, answer, input := applyPublicationFixture(t, "исходник")
			initial := gitOut(t, root, "rev-parse", "HEAD")
			gitOut(t, root, "branch", "parallel")
			writeHook(t, root, "pre-commit", "#!/bin/sh\nunset GIT_INDEX_FILE\ngit switch parallel > switch.log 2>&1\nexit 0\n")
			opts := CommitOpts{Msg: "docs(tasks): XR-008 параллельное переключение", Push: push}
			if _, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, opts); err != nil {
				t.Fatal(err)
			}
			log, err := os.ReadFile(filepath.Join(root, "switch.log"))
			if err != nil || !bytes.Contains(log, []byte("index.lock")) {
				t.Fatalf("expected switch to encounter index lock: %s %v", log, err)
			}
			if gitOut(t, root, "rev-parse", "parallel") != initial || gitOut(t, root, "rev-parse", "main") == initial || (gitOut(t, remote, "rev-parse", "main") != initial) != push {
				t.Fatal("publication did not update only the destination")
			}
			gitOut(t, root, "switch", "parallel")
		})
	}
}

func TestPreparedAnswerLocksIndexThroughSynchronization(t *testing.T) {
	root, _, _, answer, input := applyPublicationFixture(t, "исходник")
	writeHook(t, root, "post-index-change", "#!/bin/sh\ncase \"$GIT_INDEX_FILE\" in */index.lock) test -f .git/index.lock && touch synchronized;; esac\n")
	opts := CommitOpts{Msg: "docs(tasks): XR-008 синхронизация индекса"}
	if _, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "synchronized")); err != nil {
		t.Fatal("index synchronization was not protected by the worktree lock")
	}
	if gitOut(t, root, "status", "--porcelain", "--", "docs") != "" {
		t.Fatal("index differs from committed files")
	}
}

func TestPreparedAnswerRepeatOnlyRejectsPublication(t *testing.T) {
	root, _, _, answer, input := applyPublicationFixture(t, "исходник")
	head := gitOut(t, root, "rev-parse", "HEAD")
	for _, flags := range [][]string{{"-m", "docs(tasks): XR-008"}, {"--push"}, {"--original-draft", "original.md"}} {
		args := []string{"run", ".", "-C", root, "draft", "prepared", "answer", answer.Snapshots[0].Source, "--repeat-only"}
		cmd := exec.Command("go", append(args, flags...)...)
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err == nil || !bytes.Contains(out, []byte("--repeat-only несовместим")) || gitOut(t, root, "rev-parse", "HEAD") != head {
			t.Fatalf("expected incompatible flags %v: %s %v", flags, out, err)
		}
	}
}
