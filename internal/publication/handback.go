package publication

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/dronrider/devkit/internal/tasklink"
)

func checkWriter(root string, tasks []Task) error {
	for _, t := range tasks {
		if err := tasklink.RequireActive(root, t.ID); err != nil {
			return err
		}
	}
	return nil
}

// ReturnQuestion holds both repository locks until the single change of
// executor. A staged destination cannot send while the source owns the run.
func ReturnQuestion(l tasklink.Link) error {
	a, b := l.Chat.Root, l.Clone.Root
	roots := []string{a, b}
	slices.Sort(roots)
	for _, root := range roots {
		_, unlock, err := lock(root)
		if err != nil {
			return err
		}
		defer unlock()
	}
	pending, err := CurrentRequest(b)
	if err != nil {
		return err
	}
	if pending != nil && slices.ContainsFunc(pending.Tasks, func(t Task) bool { return t.ID == l.ID }) {
		if len(pending.Tasks) != 1 || pending.Tasks[0].MergeSHA == "" || !slices.Contains(pending.Commits, pending.Tasks[0].MergeSHA) {
			return fmt.Errorf("сверьте состав вопроса %s. Возврат требует отдельного состава для %s", pending.ID, l.ID)
		}
		if err := transferRequest(a, b, *pending); err != nil {
			return err
		}
	}
	l.Returned = true
	return l.Save()
}

func transferRequest(a, b string, q Request) error {
	old, err := CurrentRequest(a)
	if err != nil {
		return err
	}
	if old != nil && old.ID != q.ID {
		return fmt.Errorf("в исходном проекте уже есть другой запрос %s. Сверьте его до возврата", old.ID)
	}
	for _, root := range []string{a, b} {
		dir, err := stateDir(root)
		if err != nil {
			return err
		}
		list, err := records(dir)
		if err != nil {
			return err
		}
		for _, record := range list {
			if record.State == "attempting" && record.Ref == q.Ref {
				return fmt.Errorf("сверьте исход отправки %s до возврата ветки", record.ID)
			}
		}
	}
	local, err := projectKey(a)
	if err != nil {
		return err
	}
	if !q.Matches(b) {
		q.Invalidated = true
	}
	q.ProjectKey = local
	if !q.Matches(a) {
		q.Invalidated = true
		q.Answer, q.MessageID = "", ""
	} else {
		q.Text = questionText(a, q.Snapshot)
	}
	if old != nil {
		if !reflect.DeepEqual(*old, q) {
			return fmt.Errorf("после прерывания изменились вопрос %s, ответ или назначение. Сверьте записи в обеих копиях", q.ID)
		}
		return nil
	}
	dir, err := stateDir(a)
	if err != nil {
		return err
	}
	return write(dir, requestName, q)
}
