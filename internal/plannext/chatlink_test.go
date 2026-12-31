package plannext

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestFollowChatOwner(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEVKIT_CHAT_SESSION_ID", "as-owner")
	t.Setenv("CODEX_THREAD_ID", "child")
	for _, key := range []string{"DEVKIT_PLAN_LABEL", "DEVKIT_DELEGATE_PLAN_SID", "DEVKIT_RUN_DEPTH", "DEVKIT_TASK_HEAD_SESSION"} {
		t.Setenv(key, "")
	}
	put(t, home, ".devkit/chats/as-owner.json", `{"thread":"root"}`)
	file := ChatLinkPath(home, "as-owner")
	follow := func(id string) {
		t.Helper()
		if err := FollowChat(home, id); err != nil {
			t.Fatal(err)
		}
	}
	follow("XR-001")
	t.Setenv("CODEX_THREAD_ID", "root")
	t.Setenv("DEVKIT_PLAN_LABEL", "review")
	follow("XR-002")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("субагент занял кольцо", err)
	}
	t.Setenv("DEVKIT_PLAN_LABEL", "")
	follow("xr-003")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	var link ChatLink
	if err = json.Unmarshal(b, &link); err != nil || link != (ChatLink{ProjectID(root), "XR-003", "root"}) {
		t.Fatal(link, err)
	}
}
