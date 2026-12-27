package publication

import (
	"fmt"
	"slices"
)

// RecoverQuestion runs under both publication locks. A decision to send
// belongs to the old authority. A refusal or an unanswered question survives.
func RecoverQuestion(root, id string) error {
	dir, err := stateDir(root)
	if err != nil {
		return err
	}
	history, err := records(dir)
	if err != nil {
		return err
	}
	for _, r := range history {
		if r.State == "attempting" {
			return fmt.Errorf("сверьте исход отправки %s перед восстановлением", r.ID)
		}
	}
	q, err := CurrentRequest(root)
	if err != nil || q == nil || q.Invalidated {
		return err
	}
	// A range without an owner index cannot enforce the originating session
	// on Reply or Publish. Preserve it for reconciliation before the transfer.
	if len(q.Tasks) == 0 {
		return fmt.Errorf("сверьте состав запроса %s и его задачи в %s. До подтверждения владельца %s продолжайте вручную", q.ID, root, id)
	}
	if !slices.ContainsFunc(q.Tasks, func(t Task) bool { return t.ID == id }) {
		return nil
	}
	if len(q.Tasks) != 1 {
		return fmt.Errorf("сверьте общий запрос публикации %s до восстановления %s", q.ID, id)
	}
	if q.Answer != "yes" {
		return nil
	}
	q.ID, err = newID()
	if err != nil {
		return err
	}
	q.MessageID, q.Answer = "", ""
	return write(dir, requestName, q)
}
