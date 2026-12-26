package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/tasklink"
)

type codexInput struct {
	Event   string `json:"hook_event_name"`
	Source  string `json:"source"`
	Cwd     string `json:"cwd"`
	Session string `json:"session_id"`
	Turn    string `json:"turn_id"`
	Prompt  string `json:"prompt"`
	Last    string `json:"last_assistant_message"`
}

type codexSession struct {
	Task            string                `json:"task,omitempty"`
	Client          int                   `json:"client_pid,omitempty"`
	Turn            string                `json:"turn,omitempty"`
	Binding         *continuation.Binding `json:"binding,omitempty"`
	Question        string                `json:"question,omitempty"`
	PublicationCode string                `json:"publication_code,omitempty"`
	Shown           string                `json:"shown,omitempty"`
}

type codexOutput struct {
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Message  string `json:"systemMessage,omitempty"`
}

var codexID = regexp.MustCompile(`^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

func codexSessionPath(root, session string) (string, error) {
	if !codexID.MatchString(session) {
		return "", fmt.Errorf("нужен идентификатор корневой сессии Codex")
	}
	dir, err := drafttx.ServiceDir(plans.BoardRoot(root))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "codex", session+".json"), nil
}

// The task lock cannot serialize two different tasks competing for one chat.
// Lock a stable sibling because each save replaces the session inode.
func lockCodexSession(path string) (*os.File, error) {
	return openCodexLock(path, syscall.LOCK_EX)
}

func openCodexLock(path string, mode int) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), mode); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func readCodexSession(path string) (codexSession, error) {
	var session codexSession
	raw, err := os.ReadFile(path)
	if err != nil {
		return session, err
	}
	err = json.Unmarshal(raw, &session)
	return session, err
}

func (session codexSession) save(path string) error {
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(path, raw)
}

func codexRequest(id, op string, claim *continuation.Binding) continuation.Request {
	return continuation.Request{
		Version: 1, Op: op, Binding: claim,
		Source: continuation.Source{Adapter: "codex", Mode: "standalone", SessionID: id},
	}
}

func cmdCodex(start string, args []string, in io.Reader) (string, error) {
	if len(args) == 1 && args[0] == "hook" {
		var input codexInput
		if err := json.NewDecoder(io.LimitReader(in, 256*1024)).Decode(&input); err != nil {
			return "{}", nil
		}
		answer, err := codexHook(input)
		if err != nil {
			answer = codexOutput{Message: "Devkit: " + err.Error() + ". Сохранённый план можно продолжить из исходного чата."}
		}
		raw, err := json.Marshal(answer)
		return string(raw), err
	}
	if len(args) == 4 && args[0] == "recover" && args[2] == "--from" && args[3] != "" {
		return codexRecover(start, args[3], strings.ToUpper(args[1]), continuationEngine())
	}
	asJSON := len(args) == 3 && args[0] == "bind" && args[2] == "--json"
	if asJSON {
		args = args[:2]
	}
	if len(args) != 2 || args[0] != "check-link" && args[0] != "bind" && args[0] != "resume" && args[0] != "status" {
		return "", fmt.Errorf("ожидалось codex bind <ID> [--json], codex recover <ID> --from <копия>, codex resume|status <ID> или codex hook")
	}
	msg, err := codexAttach(start, args[0], strings.ToUpper(args[1]), asJSON, continuationEngine())
	if errors.Is(err, os.ErrPermission) {
		err = fmt.Errorf("Codex не смог записать служебное состояние Git. Если действие согласовано, разрешите именно этот вызов в Codex и повторите: %w", err)
	}
	return msg, err
}

func codexNested() bool {
	return os.Getenv("DEVKIT_RUN_DEPTH") != "" || os.Getenv("DEVKIT_TASK_HEAD_SESSION") != ""
}

func codexAttach(start, op, task string, asJSON bool, engine continuation.Engine) (string, error) {
	return attachCodexFrom(start, op, task, "", asJSON, engine)
}

func attachCodexFrom(start, op, task, from string, asJSON bool, engine continuation.Engine) (string, error) {
	root, err := findRoot(start)
	if err != nil {
		return "", err
	}
	id := os.Getenv("CODEX_THREAD_ID")
	if codexNested() {
		return "", fmt.Errorf("подключение доступно из самостоятельного корневого чата Codex")
	}
	path, err := codexSessionPath(root, id)
	if err != nil {
		return "", err
	}
	if op != "status" {
		lock, err := lockCodexSession(path)
		if err != nil {
			return "", err
		}
		defer lock.Close()
	}
	session, err := readCodexSession(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && session.Turn == "" {
		return "", fmt.Errorf("нет отметки корневого хода Codex: проверьте профиль и доверие в /hooks, отправьте новую реплику в исходном чате и выполните agentctl codex bind %s", task)
	}
	if err != nil {
		return "", err
	}
	if op != "status" && session.Client != 0 {
		client := codexClientPID(root)
		if client == 0 && (op == "bind" || op == "check-link") {
			return "", fmt.Errorf("не удалось проверить процесс Codex через ps. В исходном чате разрешите проверку клиента для agentctl codex bind %s и повторите привязку", task)
		}
		if client != 0 && client != session.Client {
			return "", fmt.Errorf("этот ход принадлежит другому клиенту Codex, вернитесь в исходный чат")
		}
	}
	// Keep the owner discoverable when saving the next session record fails.
	// If the turn record is missing, a trusted prompt must register it again.
	pending := path + ".pending"
	if op != "status" {
		raw, err := os.ReadFile(pending)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		for _, previous := range []string{session.Task, string(raw)} {
			if previous == "" || previous == task {
				continue
			}
			res, err := engine.Handle(root, previous, codexRequest(id, "status", nil))
			if err != nil {
				return "", err
			}
			if res.Outcome != "done" && res.Outcome != "stopped" && res.Outcome != "ignored" {
				return "", fmt.Errorf("у чата уже есть активная задача %s. Проверьте agentctl codex status %s и восстановите связь через agentctl codex bind %s", previous, previous, previous)
			}
		}
		if op == "check-link" || from != "" {
			ok, err := engine.Supported(root, codexRequest(id, "bind", nil).Source)
			if err != nil {
				return "", err
			}
			if !ok {
				return "", fmt.Errorf("проверьте профиль и текущий ход Codex в исходном проекте")
			}
			if from == "" {
				return session.Turn, nil
			}
			if session.Task == task && session.Binding != nil {
				existing, err := tasklink.Lookup(root, task)
				if err != nil {
					return "", err
				}
				if existing == nil || existing.RunID != session.Binding.RunID {
					return "", fmt.Errorf("сверьте прежнюю привязку %s в исходном чате", task)
				}
			}
			if err := drafttx.WriteLocal(pending, []byte(task)); err != nil {
				return "", err
			}
			if err := recoverOwner(engine, root, from, task, id); err != nil {
				return "", err
			}
		}
		if from == "" && (session.Task != task || session.Binding == nil) {
			if err := drafttx.WriteLocal(pending, []byte(task)); err != nil {
				return "", err
			}
		}
	}
	req := codexRequest(id, op, nil)
	if op == "bind" && session.Task == task {
		req.Binding = session.Binding
	}
	res, err := engine.Handle(root, task, req)
	if err != nil {
		return "", err
	}
	answer := strings.TrimSpace(strings.Join([]string{res.Stage, res.Reason, res.Resume}, " "))
	if op == "bind" && !res.CodexBound() && !(from != "" && res.Outcome == "stopped" && res.Binding != nil) {
		return "", fmt.Errorf("привязка %s не подтверждена. %s", task, answer)
	}
	if op != "status" && res.Binding != nil && res.Outcome != "ignored" &&
		(session.Task != task || session.Binding == nil || *session.Binding != *res.Binding) {
		session.Task, session.Binding, session.Question, session.Shown, session.PublicationCode = task, res.Binding, "", "", ""
		if err := session.save(path); err != nil {
			return "", fmt.Errorf("запуск %s сохранён, повторите agentctl codex bind %s в исходном чате после восстановления записи: %w", res.Binding.RunID, task, err)
		}
	}
	if op != "status" && res.Binding != nil && session.Task == task && session.Binding != nil && *res.Binding == *session.Binding {
		if err := os.Remove(pending); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if op == "bind" || op == "status" {
		saved, err := readCodexSession(path)
		if err != nil {
			return "", err
		}
		if saved.Task != task || saved.Turn != session.Turn || saved.Client != session.Client ||
			saved.Binding == nil || res.Binding == nil || *saved.Binding != *res.Binding {
			return "", fmt.Errorf("у чата нет действующей привязки к %s. %s", task, answer)
		}
		if asJSON {
			raw, err := json.Marshal(continuation.CodexReceipt{Task: task, Session: id, Turn: saved.Turn, Binding: *saved.Binding, Outcome: res.Outcome, Message: answer})
			return string(raw), err
		}
		answer = fmt.Sprintf("%s, чат %s, проект %s, запуск %s. %s", task, id, saved.Binding.ProjectID, saved.Binding.RunID, answer)
	}
	if from != "" {
		answer += " Рабочая копия " + from + "."
		if res.Outcome == "bound" && res.Delivery == nil {
			answer += " Автопродолжение подключено. Stop проверит следующий этап."
		} else {
			answer += " Автопродолжение приостановлено."
		}
	}
	if res.Assignment != nil {
		answer += "\n" + res.Assignment.Instruction
	}
	return answer, nil
}

func codexHook(input codexInput) (codexOutput, error) {
	var empty codexOutput
	if codexNested() || !codexID.MatchString(input.Session) || !filepath.IsAbs(input.Cwd) {
		return empty, nil
	}
	root, err := findRoot(input.Cwd)
	if err != nil {
		return empty, nil
	}
	path, err := codexSessionPath(root, input.Session)
	if err != nil {
		return empty, err
	}
	if input.Event != "Interrupt" {
		ok, err := continuationEngine().Supported(root, codexRequest(input.Session, "status", nil).Source)
		if err != nil || !ok {
			return empty, err
		}
	}
	prompt := input.Event == "UserPromptSubmit" && strings.TrimSpace(input.Turn) != ""
	if prompt || input.Event == "SessionStart" {
		lock, err := lockCodexSession(path)
		if err != nil {
			return empty, err
		}
		defer lock.Close()
	}
	session, err := readCodexSession(path)
	missing := errors.Is(err, os.ErrNotExist)
	if missing && input.Event != "SessionStart" && !prompt {
		return empty, nil
	}
	if err != nil && !missing {
		return empty, err
	}
	if missing {
		session.Client = codexClientPID(root)
		if input.Event == "SessionStart" {
			return empty, session.save(path)
		}
	} else if input.Event == "SessionStart" && input.Source == "resume" {
		return empty, restoreCodexSession(root, path, session, input.Session)
	} else if session.Client != 0 && codexClientPID(root) != session.Client {
		return empty, nil
	}
	if prompt && input.Turn != session.Turn {
		session.Turn = input.Turn
		if session.Binding != nil && session.Question != "" && strings.TrimSpace(input.Prompt) != "" {
			current, err := continuationEngine().Handle(root, session.Task, codexRequest(input.Session, "status", nil))
			if err != nil {
				return empty, err
			}
			deliver, repeatQuestion := codexReplyDisposition(session, current, input.Prompt)
			if repeatQuestion {
				// Stop may not have displayed the previous question.
				session.Shown = ""
			}
			if deliver {
				req := codexRequest(input.Session, "event", session.Binding)
				req.Event = &continuation.Event{
					Kind: "reply", ID: "codex-reply-" + input.Turn, MessageID: input.Turn,
					QuestionID: session.Question, Text: input.Prompt,
				}
				if _, err := continuationEngine().Handle(root, session.Task, req); err != nil {
					return empty, err
				}
			}
		}
		return empty, session.save(path)
	}
	if strings.TrimSpace(input.Turn) == "" || input.Turn != session.Turn || session.Binding == nil || session.Task == "" {
		return empty, nil
	}
	switch input.Event {
	case "Interrupt":
		_, err := continuationEngine().Handle(root, session.Task, codexRequest(input.Session, "stop", session.Binding))
		return empty, err
	case "Stop":
		return codexStop(root, path, session, input)
	}
	return empty, nil
}

// SessionStart does not expose the client PID in Codex 0.180. The host
// process is an ancestor of its command hook (which may run through a shell).
func codexClientPID(root string) int {
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < 10; depth++ {
		cmd := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "ppid=", "-o", "comm=")
		cmd.Dir = root
		data, err := cmd.Output()
		if err != nil {
			break
		}
		parent, command, ok := strings.Cut(strings.TrimSpace(string(data)), " ")
		if !ok {
			break
		}
		if filepath.Base(strings.TrimSpace(command)) == "codex" {
			return pid
		}
		pid, _ = strconv.Atoi(parent)
	}
	return 0
}

func restoreCodexSession(root, path string, session codexSession, id string) error {
	client := codexClientPID(root)
	if client == 0 || session.Client != 0 && taskhead.Alive(session.Client) {
		return nil
	}
	if session.Client != 0 && session.Binding != nil && session.Turn != "" {
		req := codexRequest(id, "event", session.Binding)
		req.Event = &continuation.Event{Kind: "codex_recover", ID: "codex-recover-" + session.Turn, TurnID: session.Turn}
		if _, err := continuationEngine().Handle(root, session.Task, req); err != nil {
			return err
		}
	}
	session.Client, session.Turn = client, ""
	return session.save(path)
}

func (session codexSession) matches(current codexSession) bool {
	return current.Client == session.Client && current.Task == session.Task && current.Turn == session.Turn &&
		current.Binding != nil && session.Binding != nil && *current.Binding == *session.Binding
}

func codexStop(root, path string, session codexSession, input codexInput) (codexOutput, error) {
	req := codexRequest(input.Session, "event", session.Binding)
	req.Event = &continuation.Event{Kind: "codex_stop", ID: "codex-stop-" + input.Turn, TurnID: input.Turn}
	liveDeadline := time.Now().Add(40 * time.Minute)
	unverifiedDeadline := time.Now().Add(90 * time.Second)
	for {
		current, err := readCodexSession(path)
		if err != nil || !session.matches(current) {
			return codexOutput{}, err
		}
		res, err := continuationEngine().Handle(root, session.Task, req)
		if err != nil {
			return codexOutput{}, err
		}
		if res.Outcome == "wait" && res.WaitID != "" && (res.ReasonCode == "worker_running" || res.ReasonCode == "step_running" || res.ReasonCode == "worker_unverified") {
			deadline := unverifiedDeadline
			if res.ReasonCode == "worker_running" {
				deadline = liveDeadline
			}
			if time.Now().Before(deadline) {
				time.Sleep(2 * time.Second)
				continue
			}
			end := codexRequest(input.Session, "event", session.Binding)
			end.Event = &continuation.Event{Kind: "turn_end", ID: "codex-wait-expired-" + input.Turn, TurnID: input.Turn}
			if res.Delivery != nil {
				end.Event.AssignmentID, end.Event.Attempt = res.Delivery.AssignmentID, res.Delivery.Attempt
			}
			if _, err := continuationEngine().Handle(root, session.Task, end); err != nil {
				return codexOutput{}, err
			}
			res.Resume += " Если клиент уже завершил ход, продолжите задачу в исходном чате."
		}
		switch res.Outcome {
		case "dispatch":
			if res.Assignment != nil {
				return codexOutput{Decision: "block", Reason: res.Assignment.Instruction}, nil
			}
		case "question":
			return showCodexQuestion(path, session, res, input.Last)
		case "wait", "stopped":
			return codexOutput{Message: strings.TrimSpace(session.Task + " " + res.Stage + ": " + res.Reason + " " + res.Resume)}, nil
		}
		return codexOutput{}, nil
	}
}

func showCodexQuestion(path string, session codexSession, res continuation.Response, last string) (codexOutput, error) {
	lock, err := lockCodexSession(path)
	if err != nil {
		return codexOutput{}, err
	}
	defer lock.Close()
	current, err := readCodexSession(path)
	if err != nil {
		return codexOutput{}, err
	}
	if !session.matches(current) {
		return codexOutput{}, nil
	}
	display, changed := codexQuestion(&current, res, last)
	if changed {
		if err := current.save(path); err != nil {
			return codexOutput{}, err
		}
	}
	return display, nil
}

func codexReplyDisposition(session codexSession, current continuation.Response, text string) (deliver, repeatQuestion bool) {
	if current.Outcome != "question" || current.Question == nil || current.Question.ID != session.Question {
		return false, false
	}
	if current.Question.Kind != "publication" {
		return true, false
	}
	_, code := publication.AddressedReply(text)
	if code == "" || code != session.PublicationCode {
		return false, true
	}
	return true, false
}

func codexQuestion(session *codexSession, res continuation.Response, last string) (codexOutput, bool) {
	key, text, id := res.Stage+"/"+res.ReasonCode, res.Reason, ""
	if res.Question != nil {
		if res.Question.ID != "" {
			id, key = res.Question.ID, res.Question.ID
		}
		if res.Question.Text != "" {
			text = res.Question.Text
		}
	}
	if res.Question != nil && res.Question.Kind == "publication" && id != "" {
		if session.Question != id || session.PublicationCode == "" {
			session.PublicationCode = rand.Text()[:12]
		} else if session.Shown == key {
			return codexOutput{}, false
		}
		session.Shown, session.Question = key, id
		code := session.PublicationCode
		return codexOutput{Message: text + "\nОтветьте «да " + code + "» или «нет " + code + "» в этом чате."}, true
	}
	if session.Shown == key {
		return codexOutput{}, false
	}
	session.Shown, session.Question, session.PublicationCode = key, id, ""
	if text != "" && strings.Contains(last, text) {
		return codexOutput{}, true
	}
	return codexOutput{Message: strings.TrimSpace(text + "\n" + res.Resume)}, true
}
