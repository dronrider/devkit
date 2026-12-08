package main

import (
	"encoding/json"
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
	"github.com/dronrider/devkit/internal/trace"
	"github.com/dronrider/devkit/internal/uigate"
)

const uiUsage = "ui set <ID> --file <путь|-> [-m ...] | ui check <ID> [--json]"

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
		msg, err := cmdUISet(root(*dir), pos[0], classification, commit)
		return msg, 0, err
	case "check":
		jsonOut := fs.Bool("json", false, "машинный вывод JSON")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "ui check <ID> [--json]")
		result := cmdUICheck(root(*dir), *dir, pos[0])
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
	Verdict   string
	Source    string
	JSON      bool
}

func (p uiDecisionParams) active() bool {
	return p.Requested || p.Present || p.Answer != "" || p.Verdict != "" || p.Source != "" || p.JSON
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
	rel, image, err := uiTaskImage(root, id)
	if err != nil {
		return uigate.Check(uigate.Input{Task: id, RecordError: err})
	}
	in := uiInput(root, start, id, rel, image, false)
	return uigate.Check(in)
}

func uiInput(root, start, id, rel string, image drafttx.Image, presenting bool) uigate.Input {
	in := uigate.Input{Task: id}
	in.Record, in.RecordError = uigate.ReadRecord(string(image.Data))
	r := in.Record
	if in.RecordError != nil || r == nil || r.Validate() != nil || r.Material == nil ||
		(!presenting && r.Role == uigate.Preparation) || r.ConsentTask == id {
		return in
	}
	paths := []string{rel, filepath.Join("docs", "TASKS.md")}
	if r.ConsentTask != "" {
		in.Source, paths = uiReadPrerequisite(root, r.ConsentTask, paths)
	}
	var codeRoot string
	check := func() error {
		codeRoot = reviewCodeDir(root, start)
		if codeRoot != root {
			codeRoot, in.MaterialError = gitRun(codeRoot, "rev-parse", "--show-toplevel")
			if in.MaterialError != nil {
				return nil
			}
		}
		in.Files, in.MaterialError = uigate.ReadMaterial(codeRoot, *r.Material)
		source := in.Source
		if in.MaterialError == nil && source != nil && source.Err == nil && source.Record != nil &&
			source.Record.Validate() == nil && source.Record.Material != nil {
			source.Files, source.Err = uigate.ReadMaterial(codeRoot, *source.Record.Material)
		}
		return nil
	}
	if err := cliReadOutsideWith(root, uiCapture(paths), check); err != nil {
		in.RecordError = err
		return in
	}
	if presenting && in.MaterialError == nil {
		// Git reads run outside the common lock. Recheck only the worktree
		// paths before writing the presented revision or the human response.
		in.MaterialError = in.Files.ConfirmWorktree(codeRoot, *r.Material)
	}
	return in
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

func uiReadPrerequisite(root, id string, paths []string) (*uigate.Prerequisite, []string) {
	source := &uigate.Prerequisite{Task: id}
	boardRoot := taskMainRoot(root)
	board, err := LoadBoard(boardPath(boardRoot))
	if err != nil || board.find(id) != nil {
		source.Err = err
		return source, paths
	}
	paths = append(paths, filepath.Join("docs", "TASKS-archive.md"))
	archive, err := LoadArchive(archivePath(boardRoot))
	if err != nil {
		source.Err = err
		return source, paths
	}
	row := archive.find(id)
	if row == nil {
		source.Err = fmt.Errorf("задачи дизайна %s нет на доске и в архиве", id)
		return source, paths
	}
	source.Closed = true
	source.UserAcceptance = acceptOf(row.Cells[1]) == acceptUser
	rel, ok := archiveTaskFile(boardRoot, id, row.Cells[4])
	if !ok {
		source.Err = fmt.Errorf("файл закрытой задачи дизайна %s недоступен", id)
		return source, paths
	}
	paths = append(paths, rel)
	data, err := os.ReadFile(filepath.Join(boardRoot, rel))
	if err != nil {
		source.Err = err
		return source, paths
	}
	acceptance, _, _ := readSectionFromText(string(data), acceptanceHeading)
	barrier, _ := trace.Acceptance(acceptance)
	source.ConsentBarrier = barrier == "согласие"
	source.Record, source.Err = uigate.ReadRecord(string(data))
	return source, paths
}

func runUIDecide(root string, p DecideParams) (string, error) {
	params := p.UI
	if params.Present {
		if params.Answer != "" || params.Source != "" || params.Verdict != "" || p.By != "" ||
			(params.JSON && p.Commit.Msg != "") {
			return "", fmt.Errorf("--ui-present несовместим с ответом. Для JSON предъявите снимок без -m")
		}
	} else if params.Answer == "" || params.JSON {
		return "", fmt.Errorf("укажите --ui-present либо --ui-answer со снимком предъявленного предмета")
	}
	rel, image, err := uiTaskImage(root, p.ID)
	if err != nil {
		return "", err
	}
	in := uiInput(root, params.Start, p.ID, rel, image, true)
	if params.Present {
		shown, err := uigate.PrepareSnapshot(in)
		if err != nil {
			return "", err
		}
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
		return formatUIPresentation(shown) + tail, nil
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
	var out strings.Builder
	fmt.Fprintf(&out, "%s (%s, %s)\n%s\n", r.Task, r.Status, r.Code, r.Reason)
	for _, value := range []struct{ label, id string }{
		{"Предмет", r.Subject}, {"Материал", r.Material},
		{"Прежний предмет", r.PreviousSubject}, {"Прежний материал", r.PreviousMaterial},
		{"Задача дизайна", r.ConsentTask}, {"Снимок", r.Snapshot},
	} {
		if value.id != "" {
			fmt.Fprintf(&out, "%s %s\n", value.label, value.id)
		}
	}
	fmt.Fprintf(&out, "Дальше\n%s", r.Next)
	return out.String(), nil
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
