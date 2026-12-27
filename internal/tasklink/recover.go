package tasklink

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/drafttx"
)

// origin is kept in the user's profile. A copy of the repository, including
// its local service files, cannot supply a matching checkout identity.
type origin struct {
	Copy                     Copy
	Session, RunID, Snapshot string
}

func originPath(root, id string) (string, error) {
	file, err := path(root, id)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(file), "owners", filepath.Base(file)), nil
}

// RememberOrigin pins the project and revision at the first local binding.
// Replaying bind must never certify a substituted checkout or plan.
func RememberOrigin(root, id, session, runID string) error {
	c, err := identify(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	hash, err := fingerprint(c.Root, id)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	file, err := originPath(c.Root, id)
	if err != nil {
		return err
	}
	data, err := json.Marshal(origin{c, session, runID, hash})
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(file, data)
}

func verifyOrigin(l Link) error {
	p, err := originPath(l.Clone.Root, l.ID)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return fmt.Errorf("нет записи происхождения %s. Продолжайте вручную в %s по agentctl plan next %s", l.ID, l.Clone.Root, l.ID)
	}
	if err != nil {
		return fmt.Errorf("не удалось прочитать запись происхождения %s: %w", l.ID, err)
	}
	var prior origin
	if err := json.Unmarshal(data, &prior); err != nil {
		return fmt.Errorf("повреждена запись происхождения %s: %w", l.ID, err)
	}
	if prior != (origin{l.Clone, l.Session, l.RunID, l.Snapshot}) {
		return fmt.Errorf("не совпали исходная копия, план или владелец %s. Сверьте запуск в %s через agentctl codex status %s", l.ID, l.Clone.Root, l.ID)
	}
	return nil
}

// PrepareRecovery checks the existing pair or plans a new link. The caller
// holds both task locks. The clone index fences new work
// after staging. Saving the chat index is the single activation point.
func PrepareRecovery(a, b, id, session, runID string) (link Link, staged, active bool, err error) {
	chat, err := identify(a)
	if err != nil {
		return Link{}, false, false, err
	}
	clone, err := identify(b)
	if err != nil {
		return Link{}, false, false, err
	}
	if chat == clone || session == "" || !validKey.MatchString(runID) {
		return Link{}, false, false, fmt.Errorf("сверьте разные копии и исходный запуск %s", id)
	}
	left, err := read(a, id)
	if err != nil {
		return Link{}, false, false, err
	}
	right, err := read(b, id)
	if err != nil {
		return Link{}, false, false, err
	}
	key := rand.Text()
	l := Link{ID: id, Token: key, RunID: runID, Chat: chat, Clone: clone, Session: session, Recovered: true}
	if right != nil || left != nil {
		if right == nil || !right.Recovered || right.Chat != chat || right.Clone != clone || right.Session != session || right.RunID != runID || left != nil && *left != *right {
			return Link{}, false, false, fmt.Errorf("у %s другая связь. Сверьте обе копии и владельца запуска", id)
		}
		l = *right
	} else {
		l.Snapshot, err = fingerprint(b, id)
		if err != nil {
			return Link{}, false, false, err
		}
	}
	if err = verifyOrigin(l); err != nil {
		return Link{}, false, false, err
	}
	if err = l.Match(b); err != nil {
		return Link{}, false, false, err
	}
	if _, err = fingerprint(a, id); !os.IsNotExist(err) {
		return Link{}, false, false, fmt.Errorf("в исходном проекте уже есть план %s. Сверьте оба запуска до продолжения", id)
	}
	return l, right != nil, left != nil, nil
}

func (l Link) CommitRecovery() error {
	if err := l.CheckIdentity(l.Chat.Root); err != nil {
		return err
	}
	if err := l.CheckIdentity(l.Clone.Root); err != nil {
		return err
	}
	if err := l.Match(l.Clone.Root); err != nil {
		return err
	}
	if err := save(l.Clone.Root, l); err != nil {
		return err
	}
	return l.Save()
}
