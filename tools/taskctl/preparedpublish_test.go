package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/drafttx"
)

func concurrentPublicationFixture(t *testing.T, title string) (string, string, preparedView, preparedChatAnswer, []byte) {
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
	return root, remote, view, a, input
}

func applyPublicationFixture(t *testing.T, title string) (string, string, preparedView, preparedChatAnswer, []byte) {
	t.Helper()
	root, remote, view, a, input := concurrentPublicationFixture(t, title)
	if _, err := cmdPreparedChatAnswer(root, a.Snapshots[0].Source, input, CommitOpts{}); err != nil {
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
	remoteBefore := gitOut(t, remote, "rev-parse", "main")
	if receipt, err := cmdPreparedChatAnswer(root, source, input, CommitOpts{}); err != nil || !strings.Contains(receipt, `"repeated":true`) ||
		gitOut(t, root, "rev-parse", "HEAD") != initial || gitOut(t, remote, "rev-parse", "main") != remoteBefore {
		t.Fatalf("read-only replay: %s, %v", receipt, err)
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
	writeHook(t, root, "post-index-change", "#!/bin/sh\ncase \"$GIT_INDEX_FILE\" in */merged) test -f .git/index.lock && touch synchronized;; esac\n")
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

func TestCommitRepeatedAnswerInterruptWorker(t *testing.T) {
	root := os.Getenv("DK1843_PROBE_ROOT")
	if root == "" {
		return
	}
	board, err := drafttx.Read(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	board.Data = append(board.Data, []byte("\ninterrupt probe\n")...)
	if _, err := commitRepeatedAnswer(root, "probe", "main", []drafttx.Change{{Path: boardPath(""), After: board}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestCommitRepeatedAnswerInterruptReleasesLock(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sig     syscall.Signal
		prepare string
	}{
		{"interrupt", syscall.SIGINT, ""}, {"terminate", syscall.SIGTERM, ""},
		{"prepare", syscall.SIGTERM, "hash-object"}, {"sync", syscall.SIGINT, "read-tree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sig := tc.sig
			root := setup(t)
			gitSetup(t, root)
			marker := filepath.Join(root, ".git", "probe-ready")
			writeHook(t, root, "pre-commit", "#!/bin/sh\ntouch .git/probe-ready\nwhile test -f .git/probe-ready; do sleep 1; done\n")
			cmd := exec.Command(os.Args[0], "-test.run=^TestCommitRepeatedAnswerInterruptWorker$")
			cmd.Env = append(os.Environ(), "DK1843_PROBE_ROOT="+root, "DEVKIT_GIT_TIMEOUT=15s")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			scratch := t.TempDir()
			cmd.Env = append(cmd.Env, "TMPDIR="+scratch)
			if tc.prepare != "" {
				realGit, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				bin := t.TempDir()
				script := fmt.Sprintf(`#!/bin/sh
if [ "$3" = %q ] && { [ "$3" = hash-object ] || [ "$4" = -i ]; }; then
    if [ "$3" = read-tree ]; then %q "$@" || exit 1; fi
    touch %q
    while test -f %q; do sleep 1; done
    touch %q
    exit 1
fi
exec %q "$@"
`, tc.prepare, realGit, marker, marker, marker+".continued", realGit)
				if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
				cmd.Env = append(cmd.Env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(marker); err == nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("hook did not start", err)
			}
			if err := syscall.Kill(cmd.Process.Pid, sig); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(marker + ".continued"); !os.IsNotExist(err) {
				t.Fatal("preparation continued after cancellation")
			}
			if dirs, err := filepath.Glob(filepath.Join(scratch, "taskctl-publication-*")); err != nil || len(dirs) != 0 {
				t.Fatalf("temporary index left: %v, %v", dirs, err)
			}
			if _, err := os.Stat(filepath.Join(root, ".git", "index.lock")); !os.IsNotExist(err) {
				t.Fatalf("lock remains: %v", err)
			}
			gitOut(t, root, "add", "docs/TASKS.md")
		})
	}
}

func TestCommitRepeatedAnswerCleanupFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root может снимать блокировки в каталоге без права на запись")
	}
	root := setup(t)
	gitSetup(t, root)
	gitdir := filepath.Join(root, ".git")
	defer os.Chmod(gitdir, 0755)
	writeHook(t, root, "pre-commit", "#!/bin/sh\nchmod u-w .git\nexit 1\n")
	board, err := drafttx.Read(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	board.Data = append(board.Data, []byte("\nprobe\n")...)
	_, err = commitRepeatedAnswer(root, "probe", "main", []drafttx.Change{{Path: boardPath(""), After: board}})
	if err == nil || !strings.Contains(err.Error(), "не удалось снять блокировку индекса") {
		t.Fatalf("missing cleanup error: %v", err)
	}
}

func TestPreparedAnswerPostCommitRecovery(t *testing.T) {
	for _, mode := range []string{"timeout", "log", "cancel", "unavailable", "log-timeout"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "cancel" && (len(os.Args) != 5 || os.Args[3] != "--" || os.Args[4] != fmt.Sprintf("dk1843-worker-%d", os.Getppid())) {
				worker := fmt.Sprintf("dk1843-worker-%d", os.Getpid())
				cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestPreparedAnswerPostCommitRecovery$/^cancel$", "--", worker)
				if out, err := cmd.CombinedOutput(); err != nil || !bytes.Contains(out, []byte("--- PASS: TestPreparedAnswerPostCommitRecovery/cancel ")) {
					t.Fatalf("cancellation worker: %v %s", err, out)
				}
				return
			}
			root, remote, _, answer, input := applyPublicationFixture(t, "исходник")
			before := gitOut(t, root, "rev-parse", "HEAD")
			other := filepath.Join(root, "unrelated.txt")
			if err := os.WriteFile(other, []byte("unrelated\n"), 0644); err != nil {
				t.Fatal(err)
			}
			gitOut(t, root, "add", "unrelated.txt")
			originalPath := os.Getenv("PATH")
			if mode == "timeout" {
				writeHook(t, root, "post-commit", "#!/bin/sh\nwhile :; do sleep 1; done\n")
				t.Setenv("DEVKIT_GIT_TIMEOUT", "1s")
			} else {
				gitPath, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				bindir := t.TempDir()
				marker := filepath.Join(bindir, "failed")
				script := "#!/bin/sh\nif [ \"$1\" = -C ] && [ \"$3\" = log ] && [ \"$4\" = -1 ] && [ \"$5\" = '--format=%H %T %P' ] && [ \"$6\" = refs/heads/main ] && [ ! -e '" + marker + "' ]; then touch '" + marker + "'; echo transient-log-failure >&2; exit 1; fi\nexec '" + gitPath + "' \"$@\"\n"
				if mode == "log-timeout" {
					script = strings.Replace(script, "echo transient-log-failure >&2; exit 1;", "while :; do sleep 1; done;", 1)
					t.Setenv("DEVKIT_GIT_TIMEOUT", "1s")
				}
				if mode == "cancel" {
					script = strings.Replace(script, "echo transient-log-failure >&2; exit 1;", fmt.Sprintf("kill -INT %d;", os.Getpid()), 1)
				}
				if mode == "unavailable" {
					script = strings.Replace(script, "exec '", "if test -e '"+marker+"' && test \"$3\" = rev-parse; then echo unavailable >&2; exit 1; fi\nexec '", 1)
				}
				if err := os.WriteFile(filepath.Join(bindir, "git"), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bindir+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			opts := CommitOpts{Msg: "docs(tasks): XR-008 retry", Push: true}
			_, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, opts)
			t.Setenv("PATH", originalPath)
			if gitOut(t, remote, "rev-parse", "main") != before {
				t.Fatal("unexpected push after interrupted commit")
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation after commit: %v", err)
			}
			if mode == "unavailable" {
				if err == nil || !strings.Contains(err.Error(), "неизвестно") || !strings.Contains(err.Error(), "transient-log-failure") || !strings.Contains(err.Error(), "unavailable") {
					t.Fatalf("missing verification failure: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "индекс обновлён") || (strings.Contains(err.Error(), "Руками:") && (mode != "log-timeout" || !strings.Contains(err.Error(), " log -1 ") || strings.Contains(err.Error(), " commit -m "))) {
				t.Fatalf("unexpected first error: %v", err)
			}
			head := gitOut(t, root, "rev-parse", "HEAD")
			if head == before {
				t.Fatal("commit missing")
			}
			if got := gitOut(t, root, "diff", "--cached", "--name-only"); got != "unrelated.txt" {
				t.Fatalf("index changed: %q", got)
			}
			if _, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, opts); err != nil {
				t.Fatal(err)
			}
			if gitOut(t, root, "rev-parse", "HEAD") != head || gitOut(t, remote, "rev-parse", "main") != head {
				t.Fatal("retry failed to push same commit")
			}
			if got := gitOut(t, root, "diff", "--cached", "--name-only"); got != "unrelated.txt" {
				t.Fatalf("foreign index changed: %q", got)
			}
		})
	}
}

func TestCommitRepeatedAnswerDoesNotRemoveReplacedLock(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	writeHook(t, root, "pre-commit", "#!/bin/sh\nrm .git/index.lock\nprintf foreign > .git/index.lock\nexit 1\n")
	board, err := drafttx.Read(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	board.Data = append(board.Data, []byte("\nprobe\n")...)
	_, err = commitRepeatedAnswer(root, "probe", "main", []drafttx.Change{{Path: boardPath(""), After: board}})
	if err == nil || !strings.Contains(err.Error(), "файл блокировки заменён") {
		t.Fatalf("missing lock replacement error: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, ".git", "index.lock"))
	if err != nil || string(got) != "foreign" {
		t.Fatalf("foreign lock lost: %q %v", got, err)
	}
}

func TestPreparedAnswerConcurrentConfirmationPublishes(t *testing.T) {
	root, remote, view, answer, input := concurrentPublicationFixture(t, "исходник")
	initial := gitOut(t, root, "rev-parse", "HEAD")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	wait := filepath.Join(dir, "waiting")
	release := filepath.Join(dir, "release")
	guard := filepath.Join(dir, "guard")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$3\" = rev-parse ] && [ \"$4\" = --path-format=absolute ] && [ \"$5\" = --git-common-dir ]; then\nif mkdir %q 2>/dev/null; then touch %q; while [ ! -e %q ]; do sleep 0.02; done; fi\nfi\nexec %q \"$@\"\n", guard, wait, release, realGit)
	if err = os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	type output struct {
		out string
		err error
	}
	done := make(chan output, 1)
	go func() {
		out, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, CommitOpts{Msg: "docs(tasks): XR-008 concurrent", Push: true})
		done <- output{out, err}
	}()
	defer os.WriteFile(release, []byte("release"), 0600)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(wait); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(wait); err != nil {
		t.Fatal("stage hook did not start", err)
	}
	request, _ := json.Marshal(draftproposal.ConfirmRequest{Snapshots: answer.Snapshots, Decisions: answer.Decisions})
	if _, err := cmdDraftPreparedConfirm(root, request, CommitOpts{}); err != nil {
		t.Fatal("concurrent apply", err)
	}
	if err = os.WriteFile(release, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || !strings.Contains(got.out, `"repeated":true`) {
			t.Fatalf("unexpected output %q %v", got.out, got.err)
		}
		head := gitOut(t, root, "rev-parse", "HEAD")
		if head == initial || gitOut(t, remote, "rev-parse", "main") != head {
			t.Fatal("concurrent confirmation was not published")
		}
		first, second := view.Assigned["first"], view.Assigned["second"]
		for _, id := range []string{first, second} {
			gitOut(t, remote, "cat-file", "-e", "main:"+taskFilePath("", id))
		}
		board := gitOut(t, remote, "show", "main:"+boardPath(""))
		if !strings.Contains(board, "| "+first+" |") || !strings.Contains(board, "| "+second+" | Вторая [после "+first+"]") {
			t.Fatalf("missing dependency %s after %s in origin", second, first)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("answer did not return")
	}
}

func TestPreparedAnswerOriginalDraftReportsReceiptError(t *testing.T) {
	root, _, _, answer, input := applyPublicationFixture(t, "исходник")
	prepared := draftproposal.PreparedPath(root, answer.Snapshots[0].Source)
	if err := os.WriteFile(prepared, []byte("\x00 invalid prepared\n"), 0644); err != nil {
		t.Fatal(err)
	}
	req := draftproposal.ConfirmRequest{Snapshots: answer.Snapshots, Decisions: answer.Decisions}
	_, cause := preparedChatRepeated(root, req)
	if cause == nil {
		t.Fatal("expected receipt error")
	}
	_, err := cmdPreparedChatAnswer(root, answer.Snapshots[0].Source, input, CommitOpts{Msg: "retry", originalDraftPath: "original.md"})
	if err == nil || !strings.Contains(err.Error(), cause.Error()) || strings.Contains(err.Error(), "допустим только при повторе") {
		t.Fatalf("receipt error %v lost: %v", cause, err)
	}
}

func TestRecoverPreparedAnswerDistinguishesPublicationFailure(t *testing.T) {
	root, _, _, answer, _ := applyPublicationFixture(t, "исходник")
	request := draftproposal.ConfirmRequest{Snapshots: answer.Snapshots, Decisions: answer.Decisions}
	initial := gitOut(t, root, "rev-parse", "HEAD")
	_, found, err := recoverPreparedAnswer(root, "XR-001", request, CommitOpts{Msg: "docs(tasks): XR-008 чужой адрес"})
	if !found || err == nil || !strings.Contains(err.Error(), "адрес вопроса") || gitOut(t, root, "rev-parse", "HEAD") != initial {
		t.Fatalf("a known receipt must not fall back to applying an answer: %v %v", found, err)
	}
}

func TestCommitRepeatedAnswerTemporaryCleanupFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root может удалять файлы без права на запись")
	}
	for _, phase := range []string{"pre-commit", "post-commit"} {
		t.Run(phase, func(t *testing.T) {
			root := setup(t)
			gitSetup(t, root)
			scratch := t.TempDir()
			t.Setenv("TMPDIR", scratch)
			defer os.Chmod(scratch, 0700)
			writeHook(t, root, phase, fmt.Sprintf("#!/bin/sh\nchmod u-w %q || exit 2\necho probe-error >&2\nexit 1\n", scratch))
			board, err := drafttx.Read(boardPath(root))
			if err != nil {
				t.Fatal(err)
			}
			board.Data = append(board.Data, []byte("\nprobe\n")...)
			revision, err := commitRepeatedAnswer(root, "probe", "main", []drafttx.Change{{Path: boardPath(""), After: board}})
			if err == nil || !strings.Contains(err.Error(), "не удалось удалить временный индекс") || !strings.Contains(err.Error(), scratch) {
				t.Fatalf("missing cleanup error: %v", err)
			}
			if phase == "pre-commit" && !strings.Contains(err.Error(), "probe-error") {
				t.Fatalf("lost commit error: %v", err)
			}
			if phase == "post-commit" && (revision == "" || !strings.Contains(err.Error(), revision)) {
				t.Fatalf("missing committed revision: %q %v", revision, err)
			}
		})
	}
}

func TestPreparedAnswerStageInterrupted(t *testing.T) {
	if root := os.Getenv("DK1843_STAGE_ROOT"); root != "" {
		_, err := cmdPreparedChatAnswer(root, os.Getenv("DK1843_SOURCE"), []byte(os.Getenv("DK1843_INPUT")), CommitOpts{Msg: "probe"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation: %v", err)
		}
		return
	}
	root, _, _, answer, input := applyPublicationFixture(t, "исходник")
	head := gitOut(t, root, "rev-parse", "HEAD")
	scratch, bin := t.TempDir(), t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
if [ "$3" = status ] && [ "$4" = --porcelain ] && [ "$5" = --untracked-files=all ]; then
    kill -TERM "$PPID"
    exit 1
fi
exec %q "$@"
`, realGit)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPreparedAnswerStageInterrupted$")
	cmd.Env = append(os.Environ(), "DK1843_STAGE_ROOT="+root, "DK1843_SOURCE="+answer.Snapshots[0].Source, "DK1843_INPUT="+string(input), "TMPDIR="+scratch, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("stage interrupted: %v %s", err, out)
	}
	if dirs, err := filepath.Glob(filepath.Join(scratch, "devkit-draft-stage-*")); err != nil || len(dirs) > 0 {
		t.Fatalf("stage remains: %v %v", dirs, err)
	}
	if gitOut(t, root, "rev-parse", "HEAD") != head {
		t.Fatal("committed after cancellation")
	}
}

func TestConfirmationLockError(t *testing.T) {
	operation, closeErr := errors.New("prepare"), errors.New("unlock")
	for _, prior := range []error{nil, operation} {
		if got := confirmationLockError(prior, nil); got != prior {
			t.Fatalf("operation changed: %v", got)
		}
		got := confirmationLockError(prior, closeErr)
		if !errors.Is(got, errConfirmationLockClose) || !errors.Is(got, closeErr) || (prior != nil && !errors.Is(got, prior)) || !strings.Contains(got.Error(), "замок разбора") {
			t.Fatalf("lost cause: %v", got)
		}
	}
}

func TestPreparedAnswerRejectsMissingReceiptBeforeStaging(t *testing.T) {
	root, _, _, answer, _ := concurrentPublicationFixture(t, "исходник")
	request, err := json.Marshal(draftproposal.ConfirmRequest{Snapshots: answer.Snapshots, Decisions: answer.Decisions})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
	if _, err := cmdDraftPreparedConfirm(root, request, CommitOpts{requireRepeated: true}); err == nil || !strings.Contains(err.Error(), "разбор изменился до публикации") {
		t.Fatalf("expected rejection before staging: %v", err)
	}
}

func prepareConfirmation(root string, request draftproposal.ConfirmRequest) (confirmationPlan, error) {
	return projectConfirmation(root, root, request, false)
}

func TestDiscardPartialStage(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "partial")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("copy failed")
	if os.Geteuid() != 0 {
		if err := os.Chmod(parent, 0500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(parent, 0700)
		err := discardPartialStage(dir, cause)
		if !errors.Is(err, cause) || !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), dir) {
			t.Fatalf("lost cause or cleanup error: %v", err)
		}
		if err := os.Chmod(parent, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := discardPartialStage(dir, cause); err != cause {
		t.Fatalf("changed cause: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("partial stage remains: %v", err)
	}
}
