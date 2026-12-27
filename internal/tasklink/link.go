package tasklink

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/taskform"
)

var validKey = regexp.MustCompile("^[A-Za-z0-9]{20,128}$")
var taskID = regexp.MustCompile(taskform.TaskIDPattern)

type Copy struct {
	Root          string
	Device, Inode uint64
}

type Link struct {
	ID, Token, Session, RunID, Snapshot string
	Chat, Clone                         Copy
	Returned                            bool
	Recovered                           bool
}

func (l Link) Work() string {
	if l.Returned {
		return l.Chat.Root
	}
	return l.Clone.Root
}

func (l Link) CheckWriter(root string) error {
	if root != l.Work() {
		return fmt.Errorf("запись результата доступна только в %s. Сверьте agentctl plan next %s", l.Work(), l.ID)
	}
	if session := os.Getenv("CODEX_THREAD_ID"); session != "" && session != l.Session {
		return fmt.Errorf("результат %s ожидается из исходной сессии. Сверьте владельца в %s", l.ID, l.Chat.Root)
	}
	return nil
}

func Canonical(path string) (string, error) {
	root, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

func identify(root string) (Copy, error) {
	root, err := Canonical(root)
	if err != nil {
		return Copy{}, err
	}
	info, err := os.Lstat(filepath.Join(root, ".git"))
	if err != nil {
		return Copy{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return Copy{}, fmt.Errorf("проверьте основное дерево Git в %s", root)
	}
	return Copy{root, uint64(stat.Dev), uint64(stat.Ino)}, nil
}

func path(root, id string) (string, error) {
	if !taskID.MatchString(id) || id != filepath.Base(id) {
		return "", fmt.Errorf("проверьте ID задачи %q", id)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".devkit", "task-links", fmt.Sprintf("%x", sha256.Sum256([]byte(root))), id+".json"), nil
}

func read(root, id string) (*Link, error) {
	p, err := path(root, id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l Link
	if json.Unmarshal(data, &l) != nil || l.ID != id || !validKey.MatchString(l.Token) || !validKey.MatchString(l.RunID) || l.Session == "" || l.Chat.Root == l.Clone.Root || (root != l.Chat.Root && root != l.Clone.Root) {
		return nil, fmt.Errorf("повреждена связь %s, сверьте исходный запуск и обе копии", id)
	}
	return &l, nil
}

func save(root string, l Link) error {
	p, err := path(root, l.ID)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(p, data)
}

func (l Link) Save() error { return save(l.Chat.Root, l) }

func fingerprint(root, id string) (string, error) {
	rel := filepath.Join("docs", "tasks", id+"-plan.json")
	file := filepath.Join(root, rel)
	info, err := os.Lstat(file)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("проверьте тип файла плана %s", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (l Link) Match(root string) error {
	hash, err := fingerprint(root, l.ID)
	if err != nil {
		return fmt.Errorf("сверьте снимок %s в %s: %w", l.ID, root, err)
	}
	if hash != l.Snapshot {
		return fmt.Errorf("отличается снимок плана %s в %s. Сверьте исходную редакцию в %s", l.ID, root, l.Clone.Root)
	}
	return nil
}

// Lookup trusts only the local pair recorded outside both repositories.
func Lookup(root, id string) (*Link, error) {
	key := strings.ToUpper(strings.TrimSpace(id))
	if !taskID.MatchString(key) {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil
	}
	if _, err := os.Lstat(filepath.Join(home, ".devkit", "task-links")); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	root, err = Canonical(root)
	if err != nil {
		return nil, err
	}
	l, err := read(root, key)
	if err != nil || l == nil {
		return l, err
	}
	master, err := read(l.Chat.Root, key)
	if err != nil {
		return nil, err
	}
	if master == nil && l.Recovered {
		return nil, fmt.Errorf("связь %s записана частично. Повторите agentctl codex recover %s --from %q в исходном чате", id, id, l.Clone.Root)
	}
	if master == nil || master.Recovered != l.Recovered || master.Token != l.Token || master.Chat != l.Chat || master.Clone != l.Clone {
		return nil, fmt.Errorf("передача %s не завершена. Повторите start с исходным --from %s", id, l.Chat.Root)
	}
	for _, c := range []Copy{master.Chat, master.Clone} {
		if master.Returned && root == master.Chat.Root && c == master.Clone {
			continue
		}
		current, err := identify(c.Root)
		if err != nil || current != c {
			return nil, fmt.Errorf("проект %s недоступен или подменён. Восстановите исходную копию %s", c.Root, id)
		}
	}
	if master.Snapshot == "" {
		return nil, fmt.Errorf("связь %s ожидает плана. Повторите start с --from %s", id, l.Chat.Root)
	}
	if root != master.Work() {
		rel := filepath.Join(root, "docs", "tasks", key+"-plan.json")
		if _, err := os.Lstat(rel); err == nil {
			if err = master.Match(root); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	if err := master.Match(master.Work()); err != nil {
		return nil, err
	}
	return master, nil
}

func Prepare(a, b, id, session string) (Link, error) {
	chat, err := identify(a)
	if err != nil {
		return Link{}, err
	}
	clone, err := identify(b)
	if err != nil {
		return Link{}, err
	}
	// Use the same key for the claim, retries and plan writes even when one
	// caller arrived through a symlink (e.g. /var vs /private/var on macOS).
	a, b = chat.Root, clone.Root
	if a == b || session == "" {
		return Link{}, fmt.Errorf("укажите исходный чат и отдельный клон")
	}
	key := rand.Text()
	l := Link{ID: id, Token: key, RunID: rand.Text(), Session: session, Chat: chat, Clone: clone}
	for _, root := range []string{b, a} {
		previous, err := read(root, id)
		if err != nil {
			return Link{}, err
		}
		if previous == nil {
			continue
		}
		if previous.Recovered || previous.Chat != chat || previous.Clone != clone || previous.Session != session || previous.Returned {
			return Link{}, fmt.Errorf("у %s уже есть привязка. Сверьте владельца и исходные копии", id)
		}
		if root == a && l.Token != previous.Token {
			return Link{}, fmt.Errorf("у копий разные запуски %s. Сверьте исходную связь", id)
		}
		l = *previous
	}
	if err := save(b, l); err != nil {
		return Link{}, err
	}
	return l, l.Save()
}

func (l *Link) Activate() error {
	hash, err := fingerprint(l.Clone.Root, l.ID)
	if err != nil {
		return err
	}
	if err = l.CheckStart(); err != nil {
		return err
	}
	l.Snapshot = hash
	return l.Save()
}

func (l Link) Dir() string {
	p, _ := path(l.Chat.Root, l.ID)
	return filepath.Join(filepath.Dir(p), l.Token)
}

func Acquire(root, id string) (func(), error) {
	root, err := Canonical(root)
	if err != nil {
		return nil, err
	}
	p, err := path(root, id)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func RequireActive(root, id string) error {
	l, err := Lookup(root, id)
	if err != nil || l == nil {
		return err
	}
	root, err = Canonical(root)
	if err != nil {
		return err
	}

	return l.CheckWriter(root)
}

// LockWriter locks the task while its current executor saves a result.
func LockWriter(root, id string) (func(), error) {
	// A stage journal may be closed after its checkout has gone away.
	// A missing root cannot participate in a recovery.
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return func() {}, nil
	}
	l, err := Lookup(root, id)
	if err != nil {
		return nil, err
	}
	// A recovery can claim a previously standalone run while a result is
	// being saved. Fence both the pre-link and linked write paths.
	if l == nil {
		if !taskID.MatchString(id) || root == "" {
			return func() {}, nil
		}
		release, err := Acquire(root, id)
		if err != nil {
			return nil, err
		}
		current, err := Lookup(root, id)
		if err != nil || current != nil {
			release()
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("у %s изменился владелец. Сверьте результат в исходном чате", id)
		}
		return release, nil
	}
	unlock, err := Acquire(l.Chat.Root, l.ID)
	if err != nil {
		return nil, err
	}
	if err := RequireActive(root, id); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func (l Link) Accepts(adapter, mode, session string) bool {
	return adapter == "codex" && mode == "standalone" && l.Session == session
}

func Exists(root, id string) (bool, error) {
	root, err := Canonical(root)
	if err != nil {
		return false, err
	}
	v, err := read(root, id)
	return v != nil, err
}

func (l Link) CheckIdentity(root string) error {
	current, err := identify(root)
	if err != nil || current != l.Clone && current != l.Chat {
		return fmt.Errorf("копия %s подменена или недоступна. Сверьте исходный проект", root)
	}
	return nil
}

// Expect pins the exact after-image before the task board transaction.
// A retry cannot adopt a plan from an unrelated move.
func Expect(root, id, token string, data []byte) error {
	root, err := Canonical(root)
	if err != nil {
		return err
	}
	l, err := read(root, id)
	if err != nil {
		return err
	}
	if l == nil || l.Clone.Root != root || l.Token != token || l.Snapshot != "" {
		return fmt.Errorf("сверьте запуск %s перед записью плана", id)
	}
	if err = l.CheckIdentity(root); err != nil {
		return err
	}
	if err = os.MkdirAll(l.Dir(), 0700); err != nil {
		return err
	}
	return drafttx.WriteLocal(filepath.Join(l.Dir(), "expected"), []byte(fmt.Sprintf("%x", sha256.Sum256(data))))
}

func (l Link) CheckStart() error {
	if err := l.CheckIdentity(l.Clone.Root); err != nil {
		return err
	}
	hash, err := fingerprint(l.Clone.Root, l.ID)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	expected, err := os.ReadFile(filepath.Join(l.Dir(), "expected"))
	if err != nil || hash != string(expected) {
		return fmt.Errorf("обнаружен независимый снимок %s. Сверьте исходный start в %s", l.ID, l.Clone.Root)
	}
	return nil
}

// BoardFence serializes reservation with a direct CLI move, including the
// interval where UI checks temporarily release the draft transaction. The
// checkout directory is stable across atomic board and ref replacements.
func BoardFence(root string) (func(), error) {
	return boardFence(root, syscall.LOCK_EX)
}

// TryBoardFence lets start and recovery stop when a board move already holds the
// directory and can need the task lock to finish.
func TryBoardFence(root string) (func(), error) {
	return boardFence(root, syscall.LOCK_EX|syscall.LOCK_NB)
}

func boardFence(root string, mode int) (func(), error) {
	f, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), mode); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// AdmitMove runs under the same board lock as reservation. Only the original
// move child can create a snapshot for a pending pair.
func AdmitMove(root, id, token string) error {
	key := strings.ToUpper(strings.TrimSpace(id))
	if !taskID.MatchString(key) {
		return nil
	}
	root, err := Canonical(root)
	if err != nil {
		return err
	}
	l, err := read(root, key)
	if err != nil || l == nil {
		return err
	}
	if l.Snapshot == "" {
		if root == l.Clone.Root && token != "" && token == l.Token {
			return l.CheckStart()
		}
		return fmt.Errorf("запуск %s уже зарезервирован. Повторите исходный shipctl start с --from %s", key, l.Chat.Root)
	}
	return RequireActive(root, key)
}

// OrdinaryStart is checked before worktree recovery and again under shipctl's
// repository guard. The independent move fence also covers a start already
// running when the explicit reservation takes both board locks.
func OrdinaryStart(root, id string) error {
	linked, err := Exists(root, strings.ToUpper(id))
	if err != nil {
		return err
	}
	if linked {
		return fmt.Errorf("у %s уже есть привязка. Проверьте agentctl plan next %s и исходный чат. Для возврата выполните shipctl handback с --from", id, id)
	}
	return nil
}
