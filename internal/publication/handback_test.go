package publication

import (
	"path/filepath"
	"testing"

	"github.com/dronrider/devkit/internal/tasklink"
)

func TestHandbackQuestion(t *testing.T) {
	for _, change := range []string{"same", "commits", "destination"} {
		t.Run(change, func(t *testing.T) {
			a, origin, base := repo(t)
			t.Setenv("CODEX_THREAD_ID", "")
			b := filepath.Join(filepath.Dir(a), "isolated")
			testGit(t, a, "clone", "--template=", origin, b)
			id := "XR-195"
			l, err := tasklink.Prepare(a, b, id, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			for _, root := range []string{a, b} {
				testWrite(t, filepath.Join(root, "docs", "tasks", id+"-plan.json"), "same plan")
			}
			if err := tasklink.Expect(b, id, l.Token, []byte("same plan")); err != nil {
				t.Fatal(err)
			}
			if err := l.Activate(); err != nil {
				t.Fatal(err)
			}
			tip := commit(t, b, "code.go", "package version\n", "feat: XR-195 проверить состав")
			options := Options{Validate: func(s *Snapshot, _ Destination) error {
				s.Tasks = []Task{{ID: id, MergeSHA: tip}}
				return nil
			}}
			first := publish(t, b, options).Request
			if first == nil {
				t.Fatal("нет открытого вопроса перед возвратом")
			}
			testGit(t, a, "fetch", b, "main")
			testGit(t, a, "switch", "-C", "main", "FETCH_HEAD")
			options.Autonomous = true
			if r := publish(t, b, options); r.Request == nil || r.Request.ID != first.ID {
				t.Fatalf("потерян вопрос до возврата: %+v", r)
			}
			if _, err := Publish(a, mainRef, options); err == nil {
				t.Fatal("у исходной копии появилось право отправки до передачи")
			}
			if change == "same" {
				if err := transferRequest(a, b, *first); err != nil {
					t.Fatal(err)
				}
				if err := Reply(a, first.ID, "too-early", "yes"); err == nil {
					t.Fatal("ответ до передачи принят в исходном проекте")
				}
				altered := *first
				altered.Answer, altered.MessageID = "yes", "other"
				if err := transferRequest(a, b, altered); err == nil {
					t.Fatal("потерян новый ответ при повторе")
				}
				altered = *first
				altered.Invalidated = true
				if err := transferRequest(a, b, altered); err == nil {
					t.Fatal("прежний вопрос снова действует")
				}
			}
			if change == "commits" {
				tip = commit(t, a, "extra.go", "package version\n", "feat: XR-195 уточнить состав")
			}
			if change == "destination" {
				alternate := filepath.Join(filepath.Dir(a), "second.git")
				testGit(t, a, "clone", "--bare", "--template=", origin, alternate)
				testGit(t, a, "remote", "set-url", "origin", alternate)
				origin = alternate
			}
			if err := ReturnQuestion(l); err != nil {
				t.Fatal(err)
			}
			if _, err := Publish(b, mainRef, options); err == nil {
				t.Fatal("старый исполнитель получил право публикации")
			}
			if change != "same" && Reply(a, first.ID, "stale", "yes") == nil {
				t.Fatal("принят ответ по старому составу")
			}
			current := publish(t, a, options).Request
			if current == nil || (current.ID == first.ID) != (change == "same") || atOrigin(t, origin) != base {
				t.Fatalf("вопрос или состав изменились: %+v", current)
			}
			dir, err := stateDir(a)
			if err != nil {
				t.Fatal(err)
			}
			recordsBefore, err := records(dir)
			if err != nil || len(recordsBefore) != 0 {
				t.Fatalf("до ответа попыток %d: %v", len(recordsBefore), err)
			}
			if err := Reply(a, current.ID, "answer", "yes"); err != nil {
				t.Fatal(err)
			}
			sent := publish(t, a, options).Record
			if sent == nil || atOrigin(t, origin) != tip {
				t.Fatal("нет публикации подтверждённого состава")
			}
			if err := Reply(a, current.ID, "answer", "yes"); err == nil {
				publish(t, a, options)
			}
			again := publish(t, a, options).Record
			all, err := records(dir)
			if err != nil || len(all) != 1 || again == nil || again.ID != sent.ID {
				t.Fatalf("повторная отправка: %+v (%v)", all, err)
			}
			t.Logf("состав %s, до ответа 0, после ответа %d, повтор сохранил %s", change, len(all), sent.ID)
		})
	}
}
