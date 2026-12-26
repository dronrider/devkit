package publication

import "testing"

func TestRecoverQuestion(t *testing.T) {
	for _, scenario := range []string{"pending", "accepted", "unindexed"} {
		answered := scenario != "pending"
		root, origin, base := repo(t)
		const id = "XR-195"
		tip := commit(t, root, "code.go", "package version\n", "feat: XR-195 проверить состав")
		options := Options{Validate: func(s *Snapshot, _ Destination) error {
			if scenario != "unindexed" {
				s.Tasks = []Task{{ID: id, MergeSHA: tip}}
			}
			return nil
		}}
		pending := publish(t, root, options).Request
		if pending == nil {
			t.Fatal("нет запроса")
		}
		if answered {
			if err := Reply(root, pending.ID, "earlier", "yes"); err != nil {
				t.Fatal(err)
			}
		}
		if scenario == "unindexed" {
			if err := RecoverQuestion(root, id); err == nil {
				t.Fatal("не удалось сверить владельца запроса без списка задач")
			}
			saved, err := CurrentRequest(root)
			if err != nil || saved == nil || saved.ID != pending.ID || saved.Answer != "yes" || atOrigin(t, origin) != base {
				t.Fatal(saved, err)
			}
			continue
		}
		if err := RecoverQuestion(root, id); err != nil {
			t.Fatal(err)
		}
		current, err := CurrentRequest(root)
		if err != nil || current == nil || current.Answer != "" || current.MessageID != "" || current.Text != pending.Text || (pending.ID == current.ID) == answered {
			t.Fatal(current, err)
		}
		if answered && Reply(root, pending.ID, "replay", "yes") == nil {
			t.Fatal("принят ответ прежнего запуска")
		}
		if err := Reply(root, current.ID, "new", "yes"); err != nil {
			t.Fatal(err)
		}
		commit(t, root, "more.go", "package version\n", "feat: XR-195 уточнить состав")
		if next := publish(t, root, options); next.Request == nil || next.Request.ID == current.ID || atOrigin(t, origin) != base {
			t.Fatal(next)
		}
	}
}
