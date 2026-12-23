package plannext

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/trace"
)

func TestPublishedReleaseEvidenceGatesVerify(t *testing.T) {
	root, _ := fixture(t, step("push", "pushed", "manual")+step("deploy", "deployed", "auto")+
		"after = [\"push\"]\n"+step("verify", "verify", "auto")+"after = [\"deploy\"]\n", false)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	bare := filepath.Join(t.TempDir(), "origin.git")
	g(t, root, "init", "--bare", "-b", "main", bare)
	g(t, root, "remote", "add", "origin", bare)
	g(t, root, "push", "origin", "main")
	put(t, root, "src.txt", "published\n")
	g(t, root, "add", ".")
	g(t, root, "commit", "-qm", "XR-005 application revision")
	sha, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "docs/tasks/"+sampleID+".md", "# Карточка\n\n## Выкат\n\n- Слито, коммиты: "+sha+"\n")
	g(t, root, "add", ".")
	g(t, root, "commit", "-qm", "XR-005 merge record")
	opts := publication.Options{Autonomous: true, Validate: func(s *publication.Snapshot, _ publication.Destination) error {
		s.Tasks = []publication.Task{{ID: sampleID, MergeSHA: sha, Apps: []string{"demo"}}}
		s.Apps = []string{"demo"}
		return nil
	}}
	pushed, err := publication.Publish(root, "refs/heads/main", opts)
	if err != nil || pushed.Record == nil {
		t.Fatalf("fixture publication: %+v %v", pushed, err)
	}
	want(t, root, Ready, "deploy")
	p := *pushed.Record
	a := release.New(p)
	a.Apps = []release.App{{Name: "demo", Mode: release.ByPush, State: release.Starting, Reason: "ожидается нужная версия"}}
	if err := release.Save(root, p, a); err != nil {
		t.Fatal(err)
	}
	d := want(t, root, Waiting, "deploy")
	if !strings.Contains(d.Reason.Message, p.PublishedSHA) {
		t.Fatalf("версия выпуска не названа: %+v", d)
	}
	a.Apps[0].State, a.Apps[0].Reason, a.Complete = release.Confirmed, "", true
	if err := release.Save(root, p, a); err != nil {
		t.Fatal(err)
	}
	want(t, root, Waiting, "verify")

	task, err := load(root, sampleID)
	if err != nil {
		t.Fatal(err)
	}
	task.section = "check"
	work := "verify-work"
	if err := stage.OpenWork(stage.Home(), task.root, sampleID, stage.Verify, "independent check", work,
		time.Now().Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	rec, err := stage.Load(stage.Path(stage.Home(), task.root, sampleID))
	if err != nil {
		t.Fatal(err)
	}
	task.handoff = &taskstate.Handoff{Kind: stage.Verify, Work: work, Round: rec.Round(stage.Verify), WorkerPID: os.Getpid()}
	verifying := task.step(plans.Stage{Key: "verify", Title: "проверка", Trace: trace.WordVerify, Confirm: plans.ConfirmAuto})
	if verifying.state != Waiting || verifying.reason.Code != "worker_running" {
		t.Fatalf("подтверждённый выпуск обошёл живого исполнителя: %+v", verifying)
	}
}
