package plannext

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureTurnStarted = `{"type":"event_msg","payload":{"type":"task_started","turn_id":"review-turn"}}`

func writeCodexFixtureJournal(t *testing.T, profile, parent, child, work string, events ...string) {
	t.Helper()
	meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"source":{"subagent":{"thread_spawn":{"parent_thread_id":%q,"agent_path":%q}}}}}`,
		child, parent, "/root/"+work)
	lines := append([]string{meta}, events...)
	put(t, profile, filepath.Join("sessions/2026/12/01", "rollout-fixture-"+child+".jsonl"), strings.Join(lines, "\n")+"\n")
}

func TestReadCodexTurn(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("CODEX_HOME", profile)
	work := &assignment{Parent: parentChat, Profile: profile, Work: "editor"}

	t.Run("completed", func(t *testing.T) {
		writeCodexFixtureJournal(t, profile, parentChat, separateChat, work.Work,
			fixtureTurnStarted,
			`{"type":"turn_context","payload":{"turn_id":"review-turn","model":"fixture-model"}}`,
			`{"type":"turn_context","payload":{"turn_id":"other-turn","model":"unrelated-model"}}`,
			`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"review-turn","last_agent_message":"Редакция проверена"}}`)
		turn, err := readTurn(separateChat, work)
		want := codexTurn{ID: "review-turn", Model: "fixture-model", Answer: "Редакция проверена"}
		if err != nil || turn != want {
			t.Fatalf("ход = %+v, ошибка %v, ожидается %+v", turn, err, want)
		}
	})

	t.Run("malformed event", func(t *testing.T) {
		writeCodexFixtureJournal(t, profile, parentChat, separateChat, work.Work, fixtureTurnStarted, `{"type":`)
		if _, err := readTurn(separateChat, work); err == nil || !strings.Contains(err.Error(), "неполное событие Codex") {
			t.Fatalf("ожидался отказ из-за неполного события, получено %v", err)
		}
	})

	t.Run("different profile", func(t *testing.T) {
		other := t.TempDir()
		t.Setenv("CODEX_HOME", other)
		writeCodexFixtureJournal(t, other, parentChat, separateChat, work.Work, fixtureTurnStarted)
		if _, err := readTurn(separateChat, work); err == nil || !strings.Contains(err.Error(), "профиль Codex изменился") {
			t.Fatalf("ожидался отказ при подмене профиля, получено %v", err)
		}
	})
}
