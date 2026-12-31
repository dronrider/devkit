package plannext

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/tasklink"
)

// ChatLink хранит только идентификатор проекта. Путь дашборд выбирает
// из своего списка проектов, даже если разговор начат в другом проекте.
type ChatLink struct {
	Project string `json:"project"`
	Task    string `json:"task"`
	Thread  string `json:"thread"`
}

func ChatLinkPath(home, sid string) string {
	return filepath.Join(home, ".devkit", "chats", "plans", sid+".json")
}

// FollowChat вызывается после взятия задачи или записи результата.
// Просмотр карточки и plan next остаются операциями чтения.
func FollowChat(root, id string) error {
	sid, thread := os.Getenv("DEVKIT_CHAT_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if sid == "" || thread == "" || os.Getenv("DEVKIT_PLAN_LABEL") != "" || os.Getenv("DEVKIT_DELEGATE_PLAN_SID") != "" || os.Getenv("DEVKIT_RUN_DEPTH") != "" || os.Getenv("DEVKIT_TASK_HEAD_SESSION") != "" {
		return nil
	}
	home := stage.Home()
	if home == "" || !filepath.IsLocal(sid) || filepath.Base(sid) != sid || sid == "." {
		return fmt.Errorf("неверный адрес чата")
	}
	raw, err := os.ReadFile(filepath.Join(home, ".devkit", "chats", sid+".json"))
	if err != nil {
		return err
	}
	var owner struct {
		Thread string `json:"thread"`
	}
	if err = json.Unmarshal(raw, &owner); err != nil {
		return err
	}
	if owner.Thread != thread {
		return nil
	}
	id = strings.ToUpper(id)
	if _, err = plans.TaskPath(id); err != nil {
		return err
	}
	root, err = tasklink.Canonical(plans.BoardRoot(root))
	if err != nil {
		return err
	}
	path := ChatLinkPath(home, sid)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return chat.WriteJSON(path, ChatLink{ProjectID(root), id, thread})
}
