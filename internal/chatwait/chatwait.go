// Package chatwait хранит таймеры обычных разговоров между ходами клиента.
package chatwait

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/chat"
)

const Env = "DEVKIT_APP_CHAT_WAIT"

var (
	chatID    = regexp.MustCompile(`^as[a-zA-Z0-9_-]{2,118}$`)
	hexID     = regexp.MustCompile(`^[a-f0-9]{32}$`)
	ErrNoWait = errors.New("это ожидание уже снято или билет неизвестен")
)

// Local доступен инструментам процесса Codex. Ключ меняется при подъёме
// клиента и разрешает менять ожидание только текущего хода своего чата.
type Local struct {
	Root string `json:"root"`
	Chat string `json:"chat"`
	Key  string `json:"key"`
}

type owner struct {
	Key    string
	Thread string
	Turn   string
}

// Mark содержит только данные доставки. Вывод операции и реплики идут по
// своим каналам. Ticket содержит хеш секрета, а не пригодный для вызова билет.
type Mark struct {
	Thread     string
	Turn       string
	Client     string
	Generation string
	Confirmed  bool
	Ticket     string
	Process    string
	Due        time.Time
	Signal     string
	ExitCode   *int
	RetryAt    time.Time
	Attempts   int
}

func nonce() string {
	var raw [16]byte
	rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func hash(s string) string {
	raw := sha256.Sum256([]byte(s))
	return hex.EncodeToString(raw[:])
}

func Root(home string) string {
	return filepath.Join(home, ".devkit", "chats", "app-wait")
}

func New(root, sid string) Local {
	return Local{Root: root, Chat: sid, Key: nonce()}
}

func (l Local) Value() string {
	data, _ := json.Marshal(l)
	return string(data)
}

func Parse(value string) (Local, error) {
	var l Local
	if json.Unmarshal([]byte(value), &l) != nil || !filepath.IsAbs(l.Root) || filepath.Clean(l.Root) != l.Root ||
		!strings.HasSuffix(l.Root, string(filepath.Separator)+filepath.Join(".devkit", "chats", "app-wait")) ||
		!chatID.MatchString(l.Chat) || !hexID.MatchString(l.Key) {
		return Local{}, errors.New("чат не подключён к машинному таймеру")
	}
	return l, nil
}

func ownerPath(root, sid string) string { return filepath.Join(root, "owners", sid+".json") }
func markPath(root, sid string) string  { return filepath.Join(root, "pending", sid+".json") }

func lock(root, sid string) (*os.File, error) {
	if !chatID.MatchString(sid) {
		return nil, errors.New("неизвестный адрес ожидания")
	}
	for _, dir := range []string{root, filepath.Join(root, "owners"), filepath.Join(root, "pending")} {
		fi, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			return nil, errors.New("для ожиданий нужен закрытый каталог")
		}
	}
	return chat.Lock(filepath.Join(root, "owners", sid+".lock"))
}

func read[T any](path string) (T, error) {
	var out T
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	return out, err
}

func remove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (l Local) prepare() error {
	for _, name := range []string{"owners", "pending"} {
		if err := os.MkdirAll(filepath.Join(l.Root, name), 0o700); err != nil {
			return err
		}
	}
	return nil
}

func (l Local) Open(thread, turn string, parents ...string) error {
	if err := l.prepare(); err != nil {
		return err
	}
	guard, err := lock(l.Root, l.Chat)
	if err != nil {
		return err
	}
	defer guard.Close()
	if len(parents) > 0 && parents[0] != "" {
		path := markPath(l.Root, l.Chat)
		mark, err := read[Mark](path)
		if err != nil {
			return err
		}
		if mark.Thread == thread && mark.Turn == parents[0] && !mark.Confirmed {
			mark.Turn = turn
			if err := chat.WriteJSON(path, mark); err != nil {
				return err
			}
		}
	}
	return chat.WriteJSON(ownerPath(l.Root, l.Chat), owner{Key: hash(l.Key), Thread: thread, Turn: turn})
}

// Finish применяется дашбордом после сверки завершённого хода. Без
// подтверждения операции таймер этого хода снимается.
func (l Local) Finish(thread, turn, interrupted string, waiting bool, due time.Time) error {
	if err := l.prepare(); err != nil {
		return err
	}
	guard, err := lock(l.Root, l.Chat)
	if err != nil {
		return err
	}
	defer guard.Close()
	ownerFile := ownerPath(l.Root, l.Chat)
	current, err := read[owner](ownerFile)
	if err != nil {
		return err
	}
	path := markPath(l.Root, l.Chat)
	mark, err := read[Mark](path)
	if err != nil {
		return err
	}
	owned := current.Thread == thread && current.Turn == turn
	same := mark.Thread == thread && (mark.Turn == turn || interrupted != "" && mark.Turn == interrupted && !mark.Confirmed ||
		mark.Turn == "" && (owned && mark.Client == current.Key || mark.Client == hash(l.Key)))
	switch {
	case waiting:
		if !same {
			mark = Mark{Thread: thread, Client: hash(l.Key), Generation: nonce(), Due: due}
		}
		mark.Turn, mark.Confirmed = turn, true
		err = chat.WriteJSON(path, mark)
	case same:
		err = remove(path)
	}
	if err == nil && owned {
		err = remove(ownerFile)
	}
	return err
}

func (l Local) current(thread string) (owner, error) {
	current, err := read[owner](ownerPath(l.Root, l.Chat))
	if err == nil && (thread == "" || current.Thread != thread || current.Key != hash(l.Key) || current.Turn == "") {
		err = errors.New("машинный таймер доступен только в текущем ходе своего чата")
	}
	return current, err
}

func parts(ticket string) (string, string, bool) {
	sid, secret, ok := strings.Cut(ticket, ".")
	return sid, secret, ok && chatID.MatchString(sid) && hexID.MatchString(secret)
}

func (l Local) Arm(thread, process, ticket string, now time.Time, span time.Duration) (string, error) {
	if span < time.Second || span > 2*time.Hour {
		return "", errors.New("назначь проверку через 1s или другой срок до 2h")
	}
	if ticket == "" {
		ticket = l.Chat + "." + nonce()
	}
	sid, secret, ok := parts(ticket)
	if !ok || sid != l.Chat {
		return "", errors.New("повторно взвести можно только билет своего чата")
	}
	guard, err := lock(l.Root, l.Chat)
	if err != nil {
		return "", err
	}
	defer guard.Close()
	current, err := l.current(thread)
	if err != nil {
		return "", err
	}
	path := markPath(l.Root, l.Chat)
	old, err := read[Mark](path)
	if err != nil {
		return "", err
	}
	next := Mark{Thread: current.Thread, Turn: current.Turn, Client: current.Key, Generation: nonce(),
		Ticket: hash(secret), Process: process, Due: now.Add(span)}
	if old.Ticket == next.Ticket && old.Thread == next.Thread &&
		(old.Signal == "neighbor" || old.Process == next.Process) {
		next.Signal, next.ExitCode = old.Signal, old.ExitCode
	}
	return ticket, chat.WriteJSON(path, next)
}

func (l Local) Clear(thread string) error {
	guard, err := lock(l.Root, l.Chat)
	if err != nil {
		return err
	}
	defer guard.Close()
	if _, err := l.current(thread); err != nil {
		return err
	}
	return remove(markPath(l.Root, l.Chat))
}

func Cancel(root, sid string) error {
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	guard, err := lock(root, sid)
	if err != nil {
		return err
	}
	defer guard.Close()
	return errors.Join(remove(ownerPath(root, sid)), remove(markPath(root, sid)))
}

func Signal(root, ticket string) error {
	sid, secret, ok := parts(ticket)
	if !ok {
		return errors.New("неверный формат билета ожидания")
	}
	return updateSignal(root, sid, "neighbor", nil, func(mark Mark) bool {
		return subtle.ConstantTimeCompare([]byte(mark.Ticket), []byte(hash(secret))) == 1
	})
}

// ProcessDone принимает окончание процесса исходной нити. Процесс может
// пережить несколько ходов, а его ID остаётся прежним.
func (l Local) ProcessDone(thread, process string, exitCode *int) error {
	if process == "" {
		return nil
	}
	err := updateSignal(l.Root, l.Chat, "process", exitCode, func(mark Mark) bool {
		return mark.Thread == thread && mark.Client == hash(l.Key) && mark.Process == process
	})
	if errors.Is(err, ErrNoWait) {
		return nil
	}
	return err
}

func updateSignal(root, sid, signal string, exitCode *int, match func(Mark) bool) error {
	path := markPath(root, sid)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return ErrNoWait
	}
	guard, err := lock(root, sid)
	if err != nil {
		return err
	}
	defer guard.Close()
	mark, err := read[Mark](path)
	if err != nil {
		return err
	}
	if !match(mark) {
		return ErrNoWait
	}
	if mark.Signal != "" {
		return nil
	}
	mark.Signal, mark.ExitCode = signal, exitCode
	return chat.WriteJSON(path, mark)
}

func Pending(root string) ([]string, error) {
	files, err := os.ReadDir(filepath.Join(root, "pending"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, file := range files {
		if sid, ok := strings.CutSuffix(file.Name(), ".json"); ok && chatID.MatchString(sid) && file.Type().IsRegular() {
			ids = append(ids, sid)
		}
	}
	return ids, nil
}

func Read(root, sid string) (Mark, error) {
	if !chatID.MatchString(sid) {
		return Mark{}, fmt.Errorf("неизвестный адрес ожидания")
	}
	return read[Mark](markPath(root, sid))
}

func (m Mark) Ready(now time.Time) bool {
	return m.Generation != "" && !now.Before(m.RetryAt) && (m.Signal != "" || !now.Before(m.Due))
}

// Confirm сохраняет билет и сигнал при сверке ранее записанного поколения
// с итогом в истории Codex.
func Confirm(root, sid string, mark Mark, turn string) (bool, error) {
	guard, err := lock(root, sid)
	if err != nil {
		return false, err
	}
	defer guard.Close()
	path := markPath(root, sid)
	current, err := read[Mark](path)
	if err != nil || current.Generation != mark.Generation {
		return false, err
	}
	if current.Confirmed && current.Turn == turn {
		return true, nil
	}
	current.Turn, current.Confirmed = turn, true
	return true, chat.WriteJSON(path, current)
}

// Attempt сохраняет срок повтора прежде, чем уйдёт запрос в Codex.
// После обрыва следующая попытка сперва сверит доставку по истории нити.
func Attempt(root, sid string, mark Mark, retryAt time.Time) (bool, error) {
	guard, err := lock(root, sid)
	if err != nil {
		return false, err
	}
	defer guard.Close()
	path := markPath(root, sid)
	current, err := read[Mark](path)
	if err != nil || current.Generation != mark.Generation {
		return false, err
	}
	current.RetryAt, current.Attempts = retryAt, current.Attempts+1
	return true, chat.WriteJSON(path, current)
}

// Consume снимает только отправленную проверку. Если модель успела повторно
// взвести таймер, новое назначение остаётся.
func Consume(root, sid string, mark Mark) error {
	guard, err := lock(root, sid)
	if err != nil {
		return err
	}
	defer guard.Close()
	path := markPath(root, sid)
	current, err := read[Mark](path)
	if err == nil && current.Generation == mark.Generation {
		return remove(path)
	}
	return err
}
