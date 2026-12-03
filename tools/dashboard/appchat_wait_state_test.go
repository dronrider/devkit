package main

import (
	"os/exec"
	"testing"

	"github.com/dronrider/devkit/internal/chatwait"
)

func TestAppDropRemovesOnlySelectedChat(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	dead := make(chan struct{})
	close(dead)
	old := &appChat{sid: "current", proc: &appServer{cmd: cmd, dead: dead}}
	other := &appChat{sid: "other"}
	s := &server{appChats: map[string]*appChat{"current": old, "other": other}, logf: t.Logf}
	s.appDrop("missing", "контроль другого ключа")
	if s.appChats["current"] != old || old.retired || s.appChats["other"] != other {
		t.Fatal("контроль изменил чужую запись")
	}
	s.appDrop("current", "проверка удаления записи")
	if _, exists := s.appChats["current"]; exists || !old.retired || s.appChats["other"] != other {
		t.Fatal("не снята исходная запись или изменена соседняя")
	}
}

func appWaitFixtureEvent(turn, id string) appFeedEvent {
	return appFeedEvent{Method: "item/completed", ThreadID: "thread", TurnID: turn, Item: map[string]any{
		"id": id, "type": "agentMessage", "phase": "final_answer", "text": `{"status":"waiting_for_operation","text":"Жду результат"}`,
	}}
}

func TestAppStoredReplyKeepsOtherTurns(t *testing.T) {
	current := appWaitFixtureEvent("current", "item")
	other := appWaitFixtureEvent("other", "other-item")
	const status = "waiting_for_operation"
	c := &appChat{turn: current.TurnID, final: appChatFinalReply{status: status, reply: reply{App: &current}}}
	c.chatWaitFinalStored(other)
	if c.final.status != status || c.final.reply.App != &current {
		t.Fatal("подтверждение чужого хода очистило текущую запись")
	}
	c.chatWaitFinalStored(current)
	if c.final.status != status || c.final.reply.App != nil {
		t.Fatal("текущая запись не очищена либо потеряла статус")
	}

	c.turn = ""
	c.starting = &appTurnStart{finals: map[string]appChatFinalReply{
		"current": {status: status, reply: reply{App: &current}},
		"other":   {status: status, reply: reply{App: &other}},
	}}
	c.chatWaitFinalStored(appWaitFixtureEvent("current", "different-item"))
	if c.starting.finals["current"].reply.App != &current {
		t.Fatal("подтверждение другой записи очистило исходный ответ")
	}
	c.chatWaitFinalStored(current)
	if got := c.starting.finals["current"]; got.status != status || got.reply.App != nil || c.starting.finals["other"].reply.App != &other {
		t.Fatal("подтверждение изменило другое поколение или не очистило нужное")
	}
}

func TestAppFinalBelongsToItsTurn(t *testing.T) {
	c := &appChat{sid: "chat", thread: "thread", turn: "current", busy: true, wait: chatwait.Local{Root: t.TempDir()}}
	s := &server{appChats: map[string]*appChat{"chat": c}}
	if s.appChatWaitFinal(c, appWaitFixtureEvent("previous", "old-item"), "now") || c.final.status != "" {
		t.Fatal("финал чужого поколения попал на текущий ход")
	}
	if !s.appChatWaitFinal(c, appWaitFixtureEvent("current", "item"), "now") {
		t.Fatal("финал исходного поколения отвергнут")
	}
	if got := c.final; got.status != appChatWaitStatus || got.reply.Text != "Жду результат" || got.reply.App == nil || got.reply.App.TurnID != "current" {
		t.Fatalf("финал прочитан с другим статусом, текстом или поколением: %+v", got)
	}

	c.turn = ""
	c.starting = &appTurnStart{previous: "previous"}
	if s.appChatWaitFinal(c, appWaitFixtureEvent("previous", "old-item"), "now") || len(c.starting.finals) != 0 {
		t.Fatal("исход прежнего поколения попал в ожидание квитанции")
	}
	if !s.appChatWaitFinal(c, appWaitFixtureEvent("next", "next-item"), "now") {
		t.Fatal("финал нового хода до ответа на запрос отвергнут")
	}
	if got := c.starting.finals["next"]; got.status != appChatWaitStatus || got.reply.Text != "Жду результат" || got.reply.App == nil || got.reply.App.TurnID != "next" {
		t.Fatalf("неверный финал раннего хода: %+v", got)
	}
}
