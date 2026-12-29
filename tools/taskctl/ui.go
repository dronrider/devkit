package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/frame"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/uigate"
)

const uiUsage = "ui set <ID> --file <путь|-> [-m ...] | ui check <ID> [--json | --work | --classify] | ui deliver <ID> --remote <имя>"

func uiBoardRoot(root string) string {
	if linkedWorktree(root) {
		return taskMainRoot(root)
	}
	return root
}

// Lock the canonical board for an operation on the task card.
func uiLockedBoardRoot(start string) string {
	board, err := findRoot(start)
	if err != nil {
		fail(err)
	}
	board = uiBoardRoot(board)
	if err := cliTakeDraftLock(board); err != nil {
		fail(err)
	}
	return board
}

func runUICommand(gdir string, args []string) (string, int, error) {
	if len(args) == 0 {
		return "", 0, fmt.Errorf("taskctl %s", uiUsage)
	}
	fs := flag.NewFlagSet("ui "+args[0], flag.ExitOnError)
	dir := fs.String("C", gdir, "стартовая директория")
	switch args[0] {
	case "set":
		file := fs.String("file", "", "классификация JSON, - читает stdin")
		var commit CommitOpts
		commitFlags(fs, &commit)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "ui set <ID> --file <путь|-> [-m ...]")
		if err := commit.validate(); err != nil {
			return "", 0, err
		}
		classification, err := readUIClassification(*file)
		if err != nil {
			return "", 0, err
		}
		msg, err := cmdUISet(uiLockedBoardRoot(*dir), pos[0], classification, commit)
		return msg, 0, err
	case "deliver":
		remote := fs.String("remote", "", "имя удалённого репозитория проекта")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "ui deliver <ID> --remote <имя>")
		if *remote == "" {
			return "", 0, fmt.Errorf("укажите имя удалённого репозитория проекта через --remote")
		}
		msg, err := cmdUIDeliver(uiLockedBoardRoot(*dir), *dir, pos[0], *remote)
		return msg, 0, err
	case "check":
		jsonOut := fs.Bool("json", false, "машинный вывод JSON")
		work := fs.Bool("work", false, "проверить допуск к началу или продолжению работы")
		classify := fs.Bool("classify", false, "проверить, можно ли запустить заказ на первую классификацию")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "ui check <ID> [--json | --work | --classify]")
		if *work && *jsonOut || *classify && (*work || *jsonOut) {
			return "", 0, fmt.Errorf("выберите только один из --work, --json, --classify")
		}
		board := root(*dir)
		if *work || *classify {
			main := uiBoardRoot(board)
			err := uiReadOutside(board, pos[0], func() error {
				code := reviewCodeDir(board, *dir)
				if *classify {
					return taskhead.GuardClassificationLaunchAt(main, code, pos[0])
				}
				return taskhead.GuardWorkAt(main, code, pos[0])
			})
			return "", 0, err
		}
		result := cmdUICheck(board, *dir, pos[0])
		msg, err := formatUIResult(result, *jsonOut)
		status := 0
		if !result.AllowsWork() {
			status = 1
			if result.Status == uigate.Error {
				status = 2
			}
		}
		return msg, status, err
	default:
		return "", 0, fmt.Errorf("taskctl %s", uiUsage)
	}
}

type uiDecisionParams struct {
	Start     string
	Requested bool
	Present   bool
	Answer    string
	Remote    string
	Verdict   string
	Source    string
	JSON      bool
}

func (p uiDecisionParams) active() bool {
	return p.Requested || p.Present || p.Answer != "" || p.Remote != "" || p.Verdict != "" || p.Source != "" || p.JSON
}

func uiTaskImage(root, id string) (string, drafttx.Image, error) {
	if !idRe.MatchString(id) {
		return "", drafttx.Image{}, fmt.Errorf("%q не похож на ID задачи", id)
	}
	board, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", drafttx.Image{}, err
	}
	if board.find(id) == nil {
		return "", drafttx.Image{}, fmt.Errorf("%s нет на активной доске", id)
	}
	rel := filepath.Join("docs", "tasks", id+".md")
	image, err := drafttx.Read(filepath.Join(root, rel))
	if err != nil {
		return "", drafttx.Image{}, err
	}
	if !image.Exists {
		return "", drafttx.Image{}, fmt.Errorf("файл задачи %s отсутствует. Создайте его командой taskctl file %s", id, id)
	}
	return rel, image, nil
}

func saveUIRecord(root, rel string, before drafttx.Image, record uigate.Record, commit CommitOpts) (string, error) {
	doc, err := uigate.DocumentWithRecord(string(before.Data), record)
	if err != nil {
		return "", err
	}
	if doc != string(before.Data) {
		if cliTx == nil {
			err = decideWrite(filepath.Join(root, rel), string(before.Data), doc)
		} else {
			after := before
			after.Data = []byte(doc)
			err = cliTx.Apply(root, []drafttx.Change{{Path: rel, Before: before, After: after}})
		}
		if err != nil {
			return "", err
		}
	}
	return commit.apply(root, []string{rel})
}

func readUIClassification(file string) (uigate.Classification, error) {
	var data []byte
	var err error
	switch file {
	case "":
		return uigate.Classification{}, fmt.Errorf("укажите --file с путём к классификации JSON или - для stdin")
	case "-":
		data, err = io.ReadAll(os.Stdin)
	default:
		data, err = os.ReadFile(file)
	}
	if err != nil {
		return uigate.Classification{}, err
	}
	classification, err := uigate.ReadClassification(data)
	if err != nil {
		return uigate.Classification{}, err
	}
	if err := classification.Validate(); err != nil {
		return uigate.Classification{}, err
	}
	return classification, nil
}

func cmdUISet(root, id string, classification uigate.Classification, commit CommitOpts) (string, error) {
	if classification.ConsentTask == id {
		return "", fmt.Errorf("consent_task не может ссылаться на ту же задачу")
	}
	rel, before, err := uiTaskImage(root, id)
	if err != nil {
		return "", err
	}
	record, err := uigate.ReadRecord(string(before.Data))
	if err != nil {
		return "", err
	}
	if record == nil {
		record = &uigate.Record{}
	} else if record.Version != 0 && record.Version != uigate.Version {
		return "", fmt.Errorf("схема допуска UI версии %d неизвестна. Используйте версию taskctl с поддержкой этой схемы", record.Version)
	}
	record.Classification = classification
	tail, err := saveUIRecord(root, rel, before, *record, commit)
	return fmt.Sprintf("Классификация %s записана в «Проектирование UI». Проверьте её командой taskctl ui check %s%s", id, id, tail), err
}

func cmdUICheck(root, start, id string) uigate.Result {
	admission, err := readUIAdmission(root, start, id, true)
	if err != nil {
		if errors.Is(err, errDraftChanged) {
			return uigate.SnapshotChanged(id, err)
		}
		return uigate.Check(uigate.Input{Task: id, RecordError: err})
	}
	if admission.Result.AllowsWork() {
		if err := admission.Confirm(); err != nil {
			var refusal uigate.RefusalError
			if errors.As(err, &refusal) {
				return refusal.Result
			}
			return uigate.SnapshotChanged(id, err)
		}
	}
	return admission.Result
}

func uiReadOutside(root, id string, read func() error) error {
	if !idRe.MatchString(id) {
		return fmt.Errorf("%q не похож на ID задачи", id)
	}
	paths := []string{filepath.Join("docs", "tasks", id+".md"), filepath.Join("docs", "TASKS.md"),
		filepath.Join("docs", "TASKS-archive.md"), uigate.PolicyPath}
	return cliReadOutsideWith(root, uiCapture(paths), read)
}

func uiCapture(paths []string) func(string) (map[string]drafttx.Image, error) {
	return func(root string) (map[string]drafttx.Image, error) {
		images := make(map[string]drafttx.Image, len(paths))
		for _, rel := range paths {
			image, err := drafttx.Read(filepath.Join(root, rel))
			if err != nil {
				return nil, err
			}
			images[rel] = image
		}
		return images, nil
	}
}

func readUIAdmission(root, start, id string, diagnostic bool) (uigate.Admission, error) {
	var admission uigate.Admission
	board := uiBoardRoot(root)
	err := uiReadOutside(root, id, func() error {
		project := uigate.LoadProject(board)
		if project.Enforced || diagnostic {
			admission = taskUIAdmission(project, board, reviewCodeDir(root, start), id)
		} else {
			admission = project.LoadWorkAdmission(root, id)
		}
		return nil
	})
	return admission, err
}

func taskUIAdmission(project uigate.Project, board, code, id string) uigate.Admission {
	location, err := uigate.LocateTaskCode(board, code, id)
	if err == nil {
		return project.LoadAdmissionAt(location.Root, location.Ref, id)
	}
	if project.Enforced {
		return uigate.Admission{Enforced: true, Result: uigate.Result{Task: id, Version: uigate.Version,
			Status: uigate.Error, Code: "material-unavailable", Reason: err.Error(),
			Next: "восстановите доступ к рабочему дереву задачи и повторите"}}
	}
	return project.LoadAdmission(code, id)
}

func checkUIWork(root, start, id string) error {
	admission, err := readUIAdmission(root, start, id, false)
	if errors.Is(err, errDraftChanged) {
		return uigate.SnapshotChanged(id, err).Refusal()
	}
	if err != nil {
		return err
	}
	if !admission.Enforced {
		return admission.Confirm()
	}
	return admission.Require()
}

func moveUIAdmission(root, start, id, target string) (uigate.Admission, error) {
	if target != SectInProgress && target != SectCheck {
		return uigate.Admission{}, nil
	}
	admission, err := readUIAdmission(root, start, id, false)
	if errors.Is(err, errDraftChanged) {
		return admission, uigate.SnapshotChanged(id, err).Refusal()
	}
	if err != nil || !admission.Enforced {
		return admission, err
	}
	if err := admission.Result.Refusal(); err != nil {
		return admission, err
	}
	if target == SectCheck {
		return admission, admission.RequireReceipt()
	}
	return admission, nil
}

// saveMove writes the plan, UI receipt and status through one board transaction.
func saveMove(root, id string, board *Board, plan *plans.Snapshot, admission uigate.Admission, commit *CommitOpts, beforeWrite func() error) (string, error) {
	var changes []drafttx.Change
	var cardPath string
	if admission.Proof != nil && admission.Enforced {
		cardPath = filepath.Join("docs", "tasks", id+".md")
		var before drafttx.Image
		if commit.cleanSnapshot != nil {
			before = commit.cleanSnapshot.files[cardPath].After
		} else {
			var err error
			before, err = drafttx.Read(filepath.Join(root, cardPath))
			if err != nil {
				return "", err
			}
		}
		next, err := uigate.DocumentWithAdmission(string(before.Data), *admission.Proof)
		if err != nil {
			return "", err
		}
		after := before
		after.Data = []byte(next)
		changes = append(changes, drafttx.Change{Path: cardPath, Before: before, After: after})
	}
	if commit.cleanSnapshot != nil {
		changes = append(changes, commit.cleanSnapshot.boardChange(board))
	} else if board != nil && (plan != nil || len(changes) != 0) {
		before, err := drafttx.Read(board.Path)
		if err != nil {
			return "", err
		}
		after := before
		after.Data = []byte(strings.Join(board.Lines, "\n"))
		changes = append(changes, drafttx.Change{Path: filepath.Join("docs", "TASKS.md"), Before: before, After: after})
	}
	if plan != nil {
		plan.Start = startCapture(changes)
		var before drafttx.Image
		if commit.cleanSnapshot != nil {
			planPath, err := plans.TaskPath(id)
			if err != nil {
				return "", err
			}
			before = commit.cleanSnapshot.files[planPath].After
		}
		change, err := snapshotChange(plan, before)
		if err != nil {
			return "", err
		}
		if key := os.Getenv("DEVKIT_CLONE_TOKEN"); key != "" {
			if err := tasklink.Expect(root, id, key, change.After.Data); err != nil {
				return "", err
			}
		}
		changes = append([]drafttx.Change{change}, changes...)
	}
	if err := admission.Confirm(); err != nil {
		return "", err
	}
	if beforeWrite != nil {
		if err := beforeWrite(); err != nil {
			return "", err
		}
	}
	if len(changes) != 0 {
		lock := cliTx
		if lock == nil {
			var err error
			lock, err = drafttx.Acquire(root)
			if err != nil {
				return "", err
			}
			defer lock.Close()
		}
		if err := tasklink.AdmitMove(taskMainRoot(root), id, os.Getenv("DEVKIT_CLONE_TOKEN")); err != nil {
			return "", err
		}
		if commit.cleanSnapshot != nil {
			if err := commit.cleanSnapshot.install(root, changes); err != nil {
				return "", err
			}
		} else if err := lock.Apply(root, changes); err != nil {
			return "", err
		}
		if commit.Msg != "" && admission.NeedsImplementationReceipt() {
			commit.uiCapture = &uiCaptureCommit{changes: changes, admission: admission}
		}
		return cardPath, nil
	}
	return "", board.Save()
}

func readUIDecisionInput(root, start, id string, check func(uigate.Input, string) error) (uigate.Input, error) {
	var in uigate.Input
	var confirm func() error
	err := uiReadOutside(root, id, func() error {
		code := reviewCodeDir(root, start)
		location, err := uigate.LocateTaskCode(root, code, id)
		if err != nil {
			if code != root {
				return err
			}
			location.Root = code
		}
		in, confirm = uigate.LoadInputAt(root, location.Root, location.Ref, id)
		return check(in, location.Root)
	})
	if err != nil {
		return in, err
	}
	return in, confirm()
}

func runUIDecide(root string, p DecideParams) (string, error) {
	params := p.UI
	if params.Present {
		if params.Answer != "" || params.Source != "" || params.Verdict != "" || p.By != "" ||
			(params.JSON && p.Commit.Msg != "") {
			return "", fmt.Errorf("--ui-present несовместим с ответом. Для JSON предъявите снимок без -m")
		}
	} else if params.Remote != "" {
		return "", fmt.Errorf("--ui-remote применяется только вместе с --ui-present")
	} else if params.Answer == "" || params.JSON {
		return "", fmt.Errorf("укажите --ui-present либо --ui-answer со снимком предъявленного предмета")
	}
	rel, image, err := uiTaskImage(root, p.ID)
	if err != nil {
		return "", err
	}
	var shown uigate.Snapshot
	var delivery uiDelivery
	in, err := readUIDecisionInput(root, params.Start, p.ID, func(in uigate.Input, code string) error {
		if !params.Present {
			return nil
		}
		var err error
		shown, err = uigate.PrepareSnapshot(in)
		if err != nil || params.Remote == "" {
			return err
		}
		delivery, err = verifyOrPublishUIDelivery(code, params.Remote, shown, uiDeliveryVerifyOnly)
		return err
	})
	if err != nil {
		return "", err
	}
	if params.Present {
		record := *in.Record
		record.Presented = &shown
		tail, err := saveUIRecord(root, rel, image, record, p.Commit)
		if err != nil {
			return "", err
		}
		if params.JSON {
			data, err := json.Marshal(shown)
			return string(data), err
		}
		text := formatUIPresentation(shown)
		if delivery.ref != "" {
			text = delivery.instructions() + "\n\n" + text
		}
		return text + tail, nil
	}
	record, err := uigate.RecordAnswer(in, params.Answer, params.Verdict, p.By, params.Source, p.Text, p.Now)
	if err != nil {
		return "", err
	}
	tail, err := saveUIRecord(root, rel, image, record, p.Commit)
	return fmt.Sprintf("Для %s сохранён ответ человека на снимок %s%s", p.ID, params.Answer, tail), err
}

func formatUIResult(r uigate.Result, asJSON bool) (string, error) {
	if asJSON {
		data, err := json.Marshal(r)
		return string(data), err
	}
	return r.String(), nil
}

func formatUIPresentation(s uigate.Snapshot) string {
	c := s.Classification
	var out strings.Builder
	fmt.Fprintf(&out, "Предъявление %s, снимок %s\nПредмет %s\n%s\n", s.Task, s.ID, s.SubjectID, c.Subject.Summary)
	if c.Reason != "" {
		fmt.Fprintf(&out, "Основание\n%s\n", c.Reason)
	}
	if c.Verification != "" {
		fmt.Fprintf(&out, "Проверка\n%s\n", c.Verification)
	}
	for _, part := range []struct {
		name   string
		values map[string]string
	}{
		{"Сценарии", c.Subject.Scenarios}, {"Элементы", c.Subject.Elements},
		{"Ограничения", c.Subject.Constraints}, {"Потребители", c.Subject.Consumers},
		{"Изменения", c.Subject.Changes},
	} {
		out.WriteString(formatUISubjectPart(part.name, part.values))
	}
	if c.Material != nil {
		fmt.Fprintf(&out, "Материал %s\nGit-коммит %s\nФайлы\n", s.MaterialID, c.Material.Commit)
		for _, path := range c.Material.Files {
			fmt.Fprintf(&out, "- %s\n", path)
		}
		out.WriteString(formatUISubjectPart("Выбранные элементы", c.Material.Elements))
		fmt.Fprintf(&out, "Просмотр редакции\n%s\n", c.Material.View)
	} else {
		fmt.Fprintf(&out, "Разрешение работать без макета\nГраницы\n%s\nУсловия приёмки\n%s\n", c.Waiver.Boundary, c.Waiver.Acceptance)
	}
	fmt.Fprintf(&out, "Если человек согласился, сохраните ответ командой\n"+
		"taskctl decide %s --ui-answer %s --ui-verdict approve --source '<сообщение>' --by человек '<дословный ответ>'\n"+
		"Для отказа укажите --ui-verdict reject.", s.Task, s.ID)
	return out.String()
}

func formatUISubjectPart(name string, values map[string]string) string {
	var out strings.Builder
	fmt.Fprintln(&out, name)
	for _, id := range slices.Sorted(maps.Keys(values)) {
		fmt.Fprintf(&out, "- %s (%s)\n", id, values[id])
	}
	return out.String()
}
