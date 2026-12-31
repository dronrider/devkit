package plannext

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/accept"
	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/deployconf"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/trace"
	"github.com/dronrider/devkit/internal/uigate"
)

type task struct {
	authority, scope                   string
	root, project, id, section, accept string
	ctx                                trace.Ctx
	snapshot                           *plans.Snapshot
	autonomous, diffKnown              bool
	paths                              []string
	boardDoc, workBaseDoc              string
	hasTaskTree, failedCheck           bool
	subject, head                      string
	fatal                              outcome
	hold                               *Hold
	ask                                *Request
	handoff                            *taskstate.Handoff
	facts                              facts
}

// Decide returns a read-only decision for the saved plan of a board task.
func Decide(root, id string) (Decision, error) {
	s, err := load(root, id)
	if err != nil {
		return Decision{}, err
	}
	return s.evaluate(), nil
}

// Advice formats the same decision for tools that already have a task ID.
func Advice(root, id string) (string, bool) {
	d, err := Decide(root, id)
	if err != nil || d.Reason.Code == "backlog" {
		return "", false
	}
	return "следующий шаг: " + strings.Join(strings.Fields(d.Text()), " ") + " Команда: agentctl plan next " + id, true
}

// ProjectID names a canonical main checkout in the continuation binding.
func ProjectID(root string) string { return digest(root) }

func load(root, id string) (*task, error) {
	return loadWithBoardLock(root, id, drafttx.AcquireSnapshot)
}

func loadWithBoardLock(root, id string, lockBoard func(string) (*drafttx.Lock, error)) (*task, error) {
	id = strings.ToUpper(strings.TrimSpace(id))
	if _, err := plans.TaskPath(id); err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(plans.BoardRoot(root))
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s := &task{root: root, authority: root, id: id, project: ProjectID(root)}
	link, err := tasklink.Lookup(root, id)
	if err != nil {
		return nil, err
	}
	if link != nil {
		s.authority = link.Chat.Root
		s.root, root = link.Work(), link.Work()
		s.project = ProjectID(s.authority)
		s.scope = link.Token
	}
	if err := s.readBoard(lockBoard); err != nil {
		return nil, err
	}
	if s.section == "archive" || s.fatal.state != "" {
		return s, nil
	}
	if err := s.readFacts(); err != nil {
		s.stop("facts_invalid", err)
		return s, nil
	}
	s.readControls()
	if s.snapshot == nil || s.fatal.state != "" {
		return s, nil
	}
	config, err := deployconf.Load(root)
	if err != nil {
		s.stop("config_invalid", err)
		return s, nil
	}
	s.autonomous = config.Autonomous
	if err := s.readTree(); err != nil {
		s.stop("tree_unavailable", err)
	}
	return s, nil
}

func (s *task) stop(code string, err error) {
	s.fatal = transition(Stopped, code, err.Error(), "Устранить указанную причину и повторить agentctl plan next "+s.id+".")
}

func (s *task) readBoard(lockBoard func(string) (*drafttx.Lock, error)) error {
	lock, err := lockBoard(s.root)
	if err != nil {
		s.stop("board_unavailable", err)
		return nil
	}
	if lock != nil {
		defer lock.Close()
	}
	board, err := os.ReadFile(filepath.Join(s.root, "docs", "TASKS.md"))
	if err != nil {
		return err
	}
	section, title, link, err := uigate.TaskRow(string(board), s.id, false)
	if err != nil {
		return err
	}
	if section == "" {
		archive, err := os.ReadFile(filepath.Join(s.root, "docs", "TASKS-archive.md"))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		section, _, _, err = uigate.TaskRow(string(archive), s.id, true)
		if err != nil {
			return err
		}
		if section == "" {
			return fmt.Errorf("%s нет на доске и в архиве", s.id)
		}
	}
	s.section = section
	s.failedCheck = strings.Contains(title, "[провал: ")
	s.accept = accept.KindOf(title)
	s.ctx = trace.Ctx{ID: s.id, Root: s.root, Link: link, Accept: s.accept, Again: "этап"}
	s.snapshot, err = plans.ReadTask(s.root, s.id)
	if section == "backlog" {
		return nil
	}
	if err != nil {
		s.stop("snapshot_invalid", err)
		return nil
	}
	if section == "archive" {
		return nil
	}
	if s.snapshot == nil {
		s.fatal = transition(Stopped, "snapshot_missing", "У задачи нет сохранённого плана.",
			"Найдите снимок в истории Git. Если снимок не создавался, согласуйте шаблон и явно сохраните его: taskctl plan "+
				s.id+" --restore <причина>.")
		return nil
	}
	s.ctx.TaskType = s.snapshot.TaskType
	card := filepath.Join(s.root, "docs", "tasks", s.id+".md")
	data, err := os.ReadFile(card)
	if err != nil && !os.IsNotExist(err) {
		s.stop("card_unavailable", err)
	}
	s.boardDoc = string(data)
	s.ctx.Doc = s.boardDoc
	return nil
}

func (s *task) readControls() {
	home := stage.Home()
	if home != "" {
		state, err := taskstate.Read(home, s.authority, s.id)
		if err != nil {
			s.stop("run_unavailable", err)
			return
		}
		s.handoff = state.Handoff
		if state.Stopped {
			s.hold = &Hold{State: Stopped, Code: "explicit_stop", Message: "Работа остановлена пользователем.", Resume: "Явно возобновить задачу."}
			return
		}
	}
	s.hold = s.facts.Hold
	path := chat.AskPath(s.authority, chat.TaskName(s.id))
	if ask, ok := chat.ReadAsk(path); ok {
		if ask.Live(time.Now()) {
			var text []string
			for _, q := range ask.Questions {
				var lines []string
				lines = append(lines, q.Text)
				for _, option := range q.Options {
					line := "- " + option.Label
					if option.Note != "" {
						line += ": " + option.Note
					}
					lines = append(lines, line)
				}
				text = append(text, strings.Join(lines, "\n"))
			}
			s.ask = &Request{Kind: "question", Ref: s.questionID(ask), Text: strings.Join(text, "\n\n")}
		}
	} else if _, err := os.Stat(path); !os.IsNotExist(err) {
		s.stop("question_unavailable", fmt.Errorf("запись вопроса %s не прочитана", s.id))
	}
}

func (s *task) readTree() error {
	s.ctx.Main = trace.GitMainBranch(s.root)
	tree, branch, err := taskTree(s.root, s.id)
	if err != nil {
		return err
	}
	s.ctx.LogRoot, s.ctx.Branch = tree, branch
	s.hasTaskTree = branch != ""
	if !s.hasTaskTree {
		return s.readMergedTree()
	}
	if err := s.readWorkCard(tree, branch); err != nil {
		return err
	}
	if s.ctx.Main == "" {
		return nil
	}
	s.head, err = git(tree, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	s.subject, err = trace.TreeSubject(tree)
	if err != nil {
		return err
	}
	paths, err := git(tree, "diff", "--no-ext-diff", "--name-only", "-z", s.ctx.Main+"..."+s.ctx.Branch, "--")
	if err != nil {
		return nil
	}
	dirty, err := git(tree, "diff", "--no-ext-diff", "--name-only", "-z", "HEAD", "--")
	if err != nil {
		return nil
	}
	untracked, err := git(tree, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil
	}
	s.paths = strings.FieldsFunc(paths+dirty+untracked, func(r rune) bool { return r == 0 })
	s.diffKnown = len(s.paths) > 0
	s.ctx.DocsBranch = s.diffKnown
	for _, path := range s.paths {
		if !strings.HasPrefix(path, "docs/") {
			s.ctx.DocsBranch = false
			break
		}
	}
	return nil
}

func (s *task) readMergedTree() error {
	shas := taskform.LatestMergedShas(s.boardDoc)
	if len(shas) == 0 || !s.merged() {
		return nil
	}
	// До новой ветки после возврата в работу в карточке ещё лежит прошлый выкат.
	if s.section == "in-progress" && (s.failedCheck || taskform.SmokeCovers(s.boardDoc)) {
		return nil
	}
	head, err := git(s.root, "rev-parse", "--verify", shas[0]+"^{commit}")
	if err != nil {
		return err
	}
	s.head = head
	s.subject, err = trace.CommittedSubject(s.root, head)
	if err != nil {
		return err
	}
	s.readMergedPaths(shas)
	if s.diffKnown {
		docs, err := merged.CommitsDocsOnly(s.root, shas)
		s.ctx.DocsBranch = err == nil && docs
	}
	return nil
}

func (s *task) readWorkCard(tree, branch string) error {
	rel := "docs/tasks/" + s.id + ".md"
	data, err := os.ReadFile(filepath.Join(tree, rel))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// A stale copy from the branch point does not hide current board edits.
	base, err := git(tree, "merge-base", s.ctx.Main, branch)
	if err != nil {
		return nil
	}
	before, _ := git(tree, "show", base+":"+rel)
	s.workBaseDoc = before
	if strings.TrimSpace(string(data)) != strings.TrimSpace(before) {
		s.ctx.Doc = string(data)
	}
	return nil
}

func taskTree(root, id string) (string, string, error) {
	out, err := git(root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return root, "", nil
	}
	prefix := "refs/heads/" + strings.ToLower(id)
	var path, found, branch string
	for field := range strings.SplitSeq(out, "\x00") {
		if value, ok := strings.CutPrefix(field, "worktree "); ok {
			path = value
		}
		ref, ok := strings.CutPrefix(field, "branch ")
		if !ok || (ref != prefix && !strings.HasPrefix(ref, prefix+"-")) {
			continue
		}
		if found != "" {
			return "", "", fmt.Errorf("у %s несколько рабочих деревьев", id)
		}
		found, branch = path, strings.TrimPrefix(ref, "refs/heads/")
	}
	if found == "" {
		// Ветка может остаться без worktree. Не применять HEAD основного
		// дерева к проверкам чужой несмещённой ветки.
		if branch, _ := trace.UnmergedTaskBranch(root, id); branch != "" {
			return "", "", fmt.Errorf("у ветки %s нет рабочего дерева", branch)
		}
		return root, "", nil
	}
	return found, branch, nil
}

func git(root string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"--no-optional-locks", "-C", root}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func (s *task) questionID(ask chat.Ask) string {
	if s.scope != "" {
		// The persisted instance in the envelope survives handback and
		// distinguishes a new ask with identical wording, options and session.
		return digest(s.project, s.id, s.scope, ask.Text())
	}
	return digest(s.project, s.id, ask.Questions)
}

// AnswerLinked removes only the question that was displayed in the original
// thread. The reply itself is saved by continuation before this call.
func AnswerLinked(root, id, question, session string) error {
	s, err := load(root, id)
	if err != nil {
		return err
	}
	path := chat.AskPath(s.authority, chat.TaskName(s.id))
	q, ok := chat.ReadAsk(path)
	if !ok || s.scope == "" || q.Session != session || q.Task != id || s.questionID(q) != question {
		return fmt.Errorf("вопрос изменился. Сверьте показанный вопрос в исходном чате %s", id)
	}
	removed, err := chat.DropAskIf(s.authority, chat.TaskName(id), q)
	if err != nil {
		return err
	}
	if !removed {
		return fmt.Errorf("новый вопрос %s требует отдельного ответа", id)
	}
	return nil
}

// Сверяем результат всей сдачи, чтобы временные файлы между коммитами
// не добавляли этапы в кольцо после закрытия.
func (s *task) readMergedPaths(shas []string) {
	if len(shas) == 0 {
		return
	}
	base := shas[len(shas)-1] + "^"
	raw, err := git(s.root, "diff", "--no-ext-diff", "--name-only", "-z", base, shas[0], "--")
	if err == nil {
		s.paths = strings.FieldsFunc(raw, func(r rune) bool { return r == 0 })
		s.diffKnown = true
	}
}
