package publication

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/runsguard"
)

func TestMain(m *testing.M) { os.Exit(runsguard.Guard(m)) }

const mainRef = "refs/heads/main"

func testGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := git(root, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func testWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, root, name, text, subject string) string {
	t.Helper()
	testWrite(t, filepath.Join(root, name), text)
	testGit(t, root, "add", "--", name)
	testGit(t, root, "commit", "-m", subject)
	return testGit(t, root, "rev-parse", "HEAD")
}

func repo(t *testing.T) (root, origin, base string) {
	t.Helper()
	temp := t.TempDir()
	t.Setenv("HOME", temp)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_AUTHOR_NAME", "Fixture")
	t.Setenv("GIT_AUTHOR_EMAIL", "fixture@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Fixture")
	t.Setenv("GIT_COMMITTER_EMAIL", "fixture@example.invalid")
	root, origin = filepath.Join(temp, "local"), filepath.Join(temp, "origin.git")
	testGit(t, temp, "init", "--template=", "-b", "main", root)
	testGit(t, temp, "init", "--template=", "--bare", "-b", "main", origin)
	testGit(t, root, "remote", "add", "origin", origin)
	base = commit(t, root, "docs/TASKS.md", "Board\n", "board baseline")
	testGit(t, root, "push", "--", "origin", "HEAD:"+mainRef)
	return root, origin, base
}

func atOrigin(t *testing.T, origin string) string {
	t.Helper()
	return testGit(t, origin, "rev-parse", mainRef)
}

func publish(t *testing.T, root string, opts Options) Result {
	t.Helper()
	got, err := Publish(root, mainRef, opts)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestMixedCompositionNeedsExactConsent(t *testing.T) {
	root, origin, base := repo(t)
	first := commit(t, root, " docs/tasks/lesson.py", "print(1)\n", "XR-005 code in similar directory")
	testGit(t, root, "revert", "--no-edit", first)
	commit(t, root, "docs/tasks/XR-005.md", "Board note\n", "XR-005 board note")
	request := publish(t, root, Options{BoardSync: true}).Request
	if request == nil || request.Kind != Mixed || len(request.Commits) != 3 || atOrigin(t, origin) != base {
		t.Fatalf("expected a local question for all three commits, got %+v", request)
	}
	last := commit(t, root, "second.py", "print(2)\n", "XR-006 code")
	if err := Reply(root, request.ID, "stale", "да"); err == nil {
		t.Fatal("stale answer was accepted")
	}
	next := publish(t, root, Options{Autonomous: true}).Request
	if next == nil || next.ID == request.ID || next.PublishedSHA != last || atOrigin(t, origin) != base {
		t.Fatalf("enabling autonomy accepted the stale composition: %+v", next)
	}
	if err := Reply(root, next.ID, "yes", "да"); err != nil {
		t.Fatal(err)
	}
	if atOrigin(t, origin) != base {
		t.Fatal("answer itself pushed")
	}
	if result := publish(t, root, Options{BoardSync: true}); !result.Deferred || atOrigin(t, origin) != base {
		t.Fatalf("board sync sent an approved range instead of waiting for its operation: %+v", result)
	}
	sent := publish(t, root, Options{Autonomous: true}).Record
	if sent == nil || sent.State != "confirmed" || sent.PublishedSHA != last || atOrigin(t, origin) != last {
		t.Fatalf("expected confirmed publication of %s, got %+v", last, sent)
	}
	if again := publish(t, root, Options{Autonomous: true}).Record; again == nil || again.ID != sent.ID {
		t.Fatalf("retry changed publication identity: %+v", again)
	}
}

func TestPinPushAddressAndExcludeFollowTags(t *testing.T) {
	root, origin, base := repo(t)
	wrong := filepath.Join(filepath.Dir(origin), "other.git")
	testGit(t, root, "clone", "--template=", "--bare", origin, wrong)
	testGit(t, root, "remote", "set-url", "--push", "origin", origin)
	testGit(t, root, "config", "url."+wrong+".pushInsteadOf", origin)
	testGit(t, root, "config", "push.followTags", "true")
	tip := commit(t, root, "docs/tasks/XR-005.md", "Board note\n", "XR-005 board note")
	testGit(t, root, "tag", "-a", "unexpected", "-m", "unrelated release")
	got := publish(t, root, Options{BoardSync: true})
	if got.Record == nil || got.Record.PublishedSHA != tip || atOrigin(t, origin) != tip || atOrigin(t, wrong) != base {
		t.Fatalf("publication changed its push destination: %+v", got)
	}
	if tags := testGit(t, origin, "tag", "--list"); tags != "" {
		t.Fatalf("unexpected tags pushed: %s", tags)
	}
}

func TestPublicationRecoversAcceptedAttempt(t *testing.T) {
	root, origin, base := repo(t)
	tip := commit(t, root, "app.py", "print(1)\n", "XR-005 code")
	dir, done, err := lock(root)
	if err != nil {
		t.Fatal(err)
	}
	done()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{RemoteKey: key(origin), Ref: mainRef, BaseSHA: base, PublishedSHA: tip,
		Commits: []string{tip}, Kind: Mixed}
	attempt := Record{Version: 1, ID: id, Snapshot: snapshot, State: "attempting"}
	if err := write(dir, id+".json", attempt); err != nil {
		t.Fatal(err)
	}
	conn, err := makeEndpoint(root, origin)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.push(root, attempt); err != nil {
		t.Fatal(err)
	}
	commit(t, root, "app.py", "print(2)\n", "XR-006 local code")
	recovered := publish(t, root, Options{}).Request
	if recovered == nil || recovered.ID == id || atOrigin(t, origin) != tip {
		t.Fatalf("unexpected send during reconciliation: %+v", recovered)
	}
	record, err := Read(root, id)
	if err != nil || record == nil || record.State != "confirmed" || record.ObservedSHA != tip ||
		record.PublishedSHA != tip || strings.Join(record.Commits, "") != tip {
		t.Fatalf("original attempt did not survive reconciliation: %+v %v", record, err)
	}
}

func TestRenewDeniedCompositionAndScopeReceipt(t *testing.T) {
	root, origin, base := repo(t)
	tip := commit(t, root, "app.py", "print(1)\n", "XR-005 code")
	first := publish(t, root, Options{}).Request
	if first == nil {
		t.Fatal("expected permission question")
	}
	if err := Reply(root, first.ID, "deny", "нет"); err != nil {
		t.Fatal(err)
	}
	still := publish(t, root, Options{Autonomous: true}).Request
	if still == nil || still.ID != first.ID || still.Answer != "no" || atOrigin(t, origin) != base {
		t.Fatalf("denied publication did not stay denied: %+v", still)
	}
	renewed := publish(t, root, Options{Renew: true, Autonomous: true}).Request
	if renewed == nil || renewed.ID == first.ID || renewed.Answer != "" || atOrigin(t, origin) != base {
		t.Fatalf("explicit renewal did not open a new question: %+v", renewed)
	}
	if err := Reply(root, first.ID, "late", "yes"); err == nil {
		t.Fatal("old rejected question accepted a second answer")
	}
	if err := Reply(root, renewed.ID, "yes", "yes"); err != nil {
		t.Fatal(err)
	}
	sent := publish(t, root, Options{}).Record
	found, err := FindForTask(root, "XR-005", tip)
	if err != nil || sent == nil || found == nil || found.ID != sent.ID {
		t.Fatalf("published merge has no matching receipt: %+v %v", found, err)
	}
	other := filepath.Join(filepath.Dir(origin), "other.git")
	testGit(t, root, "init", "--template=", "--bare", "-b", "main", other)
	testGit(t, root, "remote", "set-url", "--push", "origin", other)
	found, err = FindForTask(root, "XR-005", tip)
	if err != nil || found != nil {
		t.Fatalf("receipt belongs to the old origin: %+v %v", found, err)
	}
}

func TestPublishedReceiptRequiresExactTaskForRelease(t *testing.T) {
	for _, tc := range []struct {
		name, path, mode string
		findOther        bool
	}{
		{name: "release", path: "app.py", mode: "command"},
		{name: "legacy", path: "app.py", findOther: true},
		{name: "board only", path: "docs/tasks/XR-005.md", findOther: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, _ := repo(t)
			tip := commit(t, root, tc.path, "next\n", "XR-005 merged")
			result := publish(t, root, Options{
				Autonomous: true,
				Validate: func(s *Snapshot, _ Destination) error {
					s.ReleaseMode = tc.mode
					s.Tasks = []Task{{ID: "XR-005", MergeSHA: tip}}
					return nil
				},
			})
			if result.Record == nil {
				t.Fatal("публикация не сохранила квитанцию")
			}
			got, err := FindForTask(root, "XR-005", tip)
			if err != nil || got == nil || got.ID != result.Record.ID {
				t.Fatalf("публикация не найдена для своей задачи: %+v, %v", got, err)
			}
			got, err = FindForTask(root, "XR-006", tip)
			if err != nil || (got != nil) != tc.findOther {
				t.Fatalf("поиск по SHA без точной задачи: %+v, %v", got, err)
			}
		})
	}
}

func TestRestoreShallowHistoryBeforeBoardPush(t *testing.T) {
	root, origin, _ := repo(t)
	past := commit(t, root, "docs/tasks/XR-005.md", "Board baseline\n", "board baseline")
	testGit(t, root, "push", "--", "origin", past+":"+mainRef)
	shallow := filepath.Join(filepath.Dir(root), "shallow")
	testGit(t, root, "clone", "--template=", "--depth=1", "file://"+origin, shallow)
	if testGit(t, shallow, "rev-parse", "--is-shallow-repository") != "true" {
		t.Fatal("control clone is not shallow")
	}
	tip := commit(t, shallow, "docs/tasks/XR-005.md", "Board addition\n", "board sync")
	got := publish(t, shallow, Options{BoardSync: true})
	if got.Record == nil || got.Record.BaseSHA != past || atOrigin(t, origin) != tip ||
		testGit(t, shallow, "rev-parse", "--is-shallow-repository") != "false" {
		t.Fatalf("board sync did not recover missing history: %+v", got)
	}
}

func TestHookNeedsLiveSenderForExactAttempt(t *testing.T) {
	root, origin, base := repo(t)
	tip := commit(t, root, "app.py", "print(1)\n", "XR-005 code")
	dir, done, err := lock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Version: 1, ID: id, State: "attempting", Snapshot: Snapshot{
		RemoteKey: key(origin), Ref: mainRef, BaseSHA: base, PublishedSHA: tip, Kind: Mixed,
	}}
	if err := write(dir, id+".json", record); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVKIT_PUBLICATION_ID", id)
	if err := CheckHook(root, origin, mainRef, base, tip); err == nil {
		t.Fatal("general project lock authorized an abandoned attempt")
	}
	sender, err := sendingLock(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckHook(root, origin, mainRef, base, tip); err != nil {
		sender.Close()
		t.Fatal(err)
	}
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CheckHook(root, origin, mainRef, base, tip); err == nil {
		t.Fatal("closed sender authorized a push")
	}
}

func TestRemoteTipFailureDoesNotExposeAddress(t *testing.T) {
	root, origin, _ := repo(t)
	empty := filepath.Join(filepath.Dir(origin), "private-empty.git")
	testGit(t, root, "init", "--template=", "--bare", "-b", "main", empty)
	for _, test := range []struct{ target, want string }{
		{empty, "на origin нет refs/heads/main"},
		{filepath.Join(filepath.Dir(origin), "private-absent.git"), "проверьте доступ и настройки транспорта"},
	} {
		conn, err := makeEndpoint(root, test.target)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.tip(root, mainRef)
		if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), test.target) {
			t.Fatalf("ожидалась безопасная причина %q, получено %v", test.want, err)
		}
	}
}

func TestDestinationTagReadsAnnotatedTagWithoutUpdatingLocalTag(t *testing.T) {
	root, origin, base := repo(t)
	if got, err := DestinationTag(root, "deployed"); got != "" || err != nil {
		t.Fatalf("empty remote tag: %q, %v", got, err)
	}
	testGit(t, origin, "tag", "-a", "deployed", "-m", "release", base)
	annotated := testGit(t, origin, "rev-parse", "refs/tags/deployed")
	if annotated == base {
		t.Fatal("control tag was not annotated")
	}
	if got, err := DestinationTag(root, "deployed"); got != base || err != nil {
		t.Fatalf("remote annotated tag: got %s, %v, expected %s", got, err, base)
	}
	if local := testGit(t, root, "tag", "--list", "deployed"); local != "" {
		t.Fatalf("reading the tag updated its local ref: %s", local)
	}
}
