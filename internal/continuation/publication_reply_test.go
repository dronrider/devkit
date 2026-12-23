package continuation

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/publication"
)

func releaseGit(t *testing.T, project string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=" + os.DevNull,
		"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	cmd.Dir = project
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func TestPublicationConversationReply(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	engine, root := fixture(t, step("push", "pushed", "manual"))
	origin := filepath.Join(t.TempDir(), "origin.git")
	releaseGit(t, root, "init", "--bare", "-b", "main", origin)
	releaseGit(t, root, "remote", "add", "origin", origin)
	releaseGit(t, root, "push", "origin", "main")
	base := releaseGit(t, origin, "rev-parse", "main")

	commit := func(name, text string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		releaseGit(t, root, "add", "--", name)
		releaseGit(t, root, "commit", "-m", "test: XR-005 "+name)
		return releaseGit(t, root, "rev-parse", "HEAD")
	}
	merge := commit("version.txt", "change\n")
	card := "docs/tasks/XR-005.md"
	tip := commit(card, "# Task\n\n## Выкат\n\n- слито: "+merge+"\n")
	binding := call(t, engine, root, opencode, "bind", nil, nil).Binding
	publish := func(autonomous bool) publication.Result {
		t.Helper()
		result, err := publication.Publish(root, "refs/heads/main", publication.Options{Autonomous: autonomous})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	request := publish(false).Request
	if request == nil || request.PublishedSHA != tip || request.BaseSHA != base {
		t.Fatalf("publication request missing actual range: %+v", request)
	}
	show := func(turn string) Response {
		return call(t, engine, root, opencode, "event", binding, &Event{
			Kind: "result", ID: "result-" + turn, ResultID: turn,
			TurnID: turn, MessageID: turn,
		})
	}
	question := show("opening")
	if question.Question == nil || question.Question.ID != request.ID ||
		!strings.Contains(question.Question.Text, merge) || !strings.Contains(question.Question.Text, tip) {
		t.Fatalf("plan did not surface original request range: %+v", question)
	}
	reply := func(requestID, messageID, text string) *Event {
		return &Event{Kind: "reply", ID: "event-" + messageID, MessageID: messageID, QuestionID: requestID, Text: text}
	}
	other := Source{"opencode", "standalone", "foreign-session"}
	for _, pair := range []struct {
		source Source
		event  *Event
	}{
		{other, reply(request.ID, "foreign", "yes")},
		{opencode, reply(request.ID, "opening", "yes")},
	} {
		if got := call(t, engine, root, pair.source, "event", binding, pair.event); got.Outcome != "ignored" {
			t.Fatalf("unauthorized reply: %+v", got)
		}
	}
	unclear := reply(request.ID, "unclear", "да, наверное")
	if got := call(t, engine, root, opencode, "event", binding, unclear); got.Outcome != "question" {
		t.Fatalf("uncertain answer changed the question: %+v", got)
	}
	if got := publish(true).Request; got == nil || got.ID != request.ID || got.Answer != "" {
		t.Fatalf("autonomous switch dropped an open question: %+v", got)
	}
	tip = commit("version.txt", "different scope\n")
	current := publish(true).Request
	if current == nil || current.ID == request.ID || current.PublishedSHA != tip {
		t.Fatalf("changed range did not get a new question: %+v", current)
	}
	if got := call(t, engine, root, opencode, "event", binding, reply(request.ID, "late", "да")); got.Outcome != "ignored" {
		t.Fatalf("stale reply accepted: %+v", got)
	}
	if got := show("new-opening"); got.Question == nil || got.Question.ID != current.ID {
		t.Fatalf("new question not addressed: %+v", got)
	}
	handoff := call(t, engine, root, codex, "resume", nil, nil)
	if handoff.Question == nil || handoff.Question.ID != current.ID || handoff.Binding == nil || *handoff.Binding == *binding {
		t.Fatalf("publication question lost on handoff: %+v", handoff)
	}
	yes := reply(current.ID, "new-human", "да ABCDEF234567")
	if got := call(t, engine, root, opencode, "event", binding, yes); got.Outcome != "ignored" {
		t.Fatalf("old owner applied a reply after handoff: %+v", got)
	}
	if got := call(t, engine, root, codex, "event", handoff.Binding, yes); got.Outcome != "bound" {
		t.Fatalf("explicit answer did not reopen the plan: %+v", got)
	}
	if got := call(t, engine, root, codex, "event", handoff.Binding, yes); got.Outcome != "ignored" {
		t.Fatalf("duplicate reply was applied: %+v", got)
	}
	saved, err := publication.CurrentRequest(root)
	if err != nil || saved.Answer != "yes" || saved.MessageID != yes.MessageID ||
		releaseGit(t, origin, "rev-parse", "main") != base {
		t.Fatalf("answer did not persist safely: %+v %v", saved, err)
	}
	if got := publish(false).Record; got == nil || got.PublishedSHA != tip {
		t.Fatalf("approved publish did not send the exact revision: %+v", got)
	}
	if got := publish(false).Message; !strings.Contains(got, "пушить нечего") {
		t.Fatalf("retry offered an extra push: %s", got)
	}
}
