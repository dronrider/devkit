package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/plannext"
)

func TestChatRingClosedInOtherProject(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "course")
	mkProject(t, root)
	s := &server{cfg: &Config{Home: home}, now: time.Now}
	s.scan = scanEntry{ok: true, born: time.Now(), projects: []Project{{Name: "course", Path: root}}}
	const sid = "as-ring-closed"
	put := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(root, "docs", "TASKS-archive.md"), "| XR-237 | Курс | bug | P2 | 2026-12-31 | - |\n")
	put(filepath.Join(chatStoreDir(home), sid+".json"), `{"project":"devkit","thread":"owner","protocol":"codex"}`)
	panel := planPath(home, sid)
	const stale = `[{"text":"Старый план","state":"in_progress"}]`
	put(panel, stale)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(panel, past, past); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(chatStoreDir(home), "plans", sid+".json")
	bind := func(thread string) {
		put(link, fmt.Sprintf(`{"project":%q,"task":"XR-237","thread":%q}`, plannext.ProjectID(canonical), thread))
	}
	bind("other")
	if got, _ := s.appChatPlan(sid); len(got) != 1 || got[0].Text != "Старый план" {
		t.Fatalf("чужая нить: %+v", got)
	}
	bind("owner")
	deadline := time.Now().Add(3 * time.Second)
	for {
		got, _ := s.appChatPlan(sid)
		if len(got) == 1 && got[0].State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("после закрытия остался старый план: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	native := s.appPlanPath(sid)
	put(native, `{"threadId":"owner","turnId":"turn-2","plan":[]}`)
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(native, later, later); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.appChatPlan(sid); len(got) != 1 || got[0].State != "completed" {
		t.Fatalf("пустое событие нового хода: %+v", got)
	}
	put(panel, stale)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(panel, future, future); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.appChatPlan(sid); len(got) != 1 || got[0].State != "completed" {
		t.Fatalf("поздняя отметка в старом плане: %+v", got)
	}
	put(panel, fmt.Sprintf(`{"set_at":%d,"items":[{"text":"Новая работа","state":"pending"}]}`, future.UnixNano()))
	if err := os.Chtimes(panel, future, future); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.appChatPlan(sid); len(got) != 1 || got[0].Text != "Новая работа" {
		t.Fatalf("новый свободный план: %+v", got)
	}
	put(native, `{"threadId":"owner","turnId":"turn-2","plan":[{"step":"Следующая работа","status":"inProgress"}]}`)
	last := future.Add(time.Minute)
	if err := os.Chtimes(native, last, last); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.appChatPlan(sid); len(got) != 1 || got[0].Text != "Следующая работа" {
		t.Fatalf("новый план Codex: %+v", got)
	}
}
