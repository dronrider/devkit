package reviewaudit

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

type NamePythonWrite struct {
	Kind   string `json:"kind"`
	ReadAt string `json:"read_at"`
	Read   string `json:"read"`
}

func isNamePythonStateWriteKind(kind string) bool {
	return kind == "imported_stage_close" || kind == "attached_stage" || kind == "context_exit" ||
		kind == "path_fixture" || kind == "path_operation"
}

type pythonStateWriteRequest struct {
	Kind        string `json:"kind"`
	Symbol      string `json:"symbol"`
	Source      string `json:"source"`
	Destination string `json:"destination,omitempty"`
	Import      string `json:"import,omitempty"`
	Declaration int    `json:"declaration"`
	WriteLine   int    `json:"write_line"`
	ReadLine    int    `json:"read_line"`
	Actual      string `json:"actual"`
	Expression  string `json:"expression"`
	Target      string `json:"target"`
	Value       string `json:"value"`
	Read        string `json:"read"`
}

func checkNamePythonStateWrite(e Evidence, declaration string, words []string, source *evidenceSource) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	if e.Check != "writes" || e.Result != "checked" || e.ResultEvidence != nil || pair == nil || pair.Proof == nil {
		return fmt.Errorf("write_evidence.python: укажите checked для writes и заполните object_comparison.proof")
	}
	p := pair.Proof
	if w.File != nil || w.Callback != nil || len(w.Calls) != 0 || p.Assignment != nil || p.Reference != nil ||
		p.API != nil || p.CLI != nil || p.Effect != nil || p.Setting != nil || p.SQL != nil || len(p.Guards) != 0 ||
		p.Type != "" || pair.EquivalentAt != "" || pair.EquivalentFlow != nil {
		return fmt.Errorf("write_evidence.python: используйте одну форму доказательства записи")
	}
	if err := checkNameWord(w.Word, words); err != nil {
		return err
	}
	if err := checkExpectedObject(pair.Expected, *w.Word, words); err != nil {
		return err
	}
	if err := checkNameProofWords(pair, source); err != nil {
		return err
	}
	file, declLine, base, err := evidenceLocation(declaration)
	if err != nil || path.Ext(file) != ".py" {
		return fmt.Errorf("write_evidence.python: укажите объявление Python")
	}
	writeFile, writeLine, writeBase, err := evidenceLocation(w.WriteAt)
	if err != nil || writeBase != base || path.Ext(writeFile) != ".py" {
		return fmt.Errorf("write_evidence.python: укажите строку записи в Python той же ревизии")
	}
	actualFile, actualLine, actualBase, err := evidenceLocation(pair.ActualAt)
	if err != nil || actualBase != base || actualFile != writeFile || actualLine != writeLine || e.Location != w.WriteAt {
		return fmt.Errorf("write_evidence.python: location, actual_at и write_at должны указывать на одну операцию записи")
	}
	readFile, readLine, readBase, err := evidenceLocation(w.Python.ReadAt)
	crossFileFixture := w.Python.Kind == "path_fixture"
	fixture := crossFileFixture || w.Python.Kind == "path_operation"
	if err != nil || readBase != base || (!crossFileFixture && readFile != writeFile) {
		return fmt.Errorf("write_evidence.python.read_at: укажите чтение в модуле записи той же ревизии")
	}
	req := pythonStateWriteRequest{
		Kind: w.Python.Kind, Symbol: nameObjectSymbol(e.Object), Declaration: declLine,
		WriteLine: writeLine, ReadLine: readLine,
		Actual: pair.Actual, Expression: p.Expression, Target: w.Target, Value: w.Value, Read: w.Python.Read,
	}
	if !isNamePythonStateWriteKind(req.Kind) {
		return fmt.Errorf("write_evidence.python.kind: укажите imported_stage_close, attached_stage, context_exit, path_fixture или path_operation")
	}
	switch req.Kind {
	case "imported_stage_close", "attached_stage":
		if file == writeFile || path.Dir(file) != path.Dir(writeFile) {
			return fmt.Errorf("write_evidence.python: укажите запись в импортируемом Python-модуле из того же каталога")
		}
		req.Import = strings.TrimSuffix(path.Base(writeFile), ".py")
		if err := checkPythonImportPackage(file, req.Import, base, source); err != nil {
			return err
		}
		req.Destination, err = source.read(writeFile, base)
		if err != nil {
			return err
		}
	case "path_fixture":
		if file != writeFile || path.Dir(file) != path.Dir(readFile) || readFile == file || path.Ext(readFile) != ".py" {
			return fmt.Errorf("path_fixture: укажите тест и чтение в соседнем модуле Python")
		}
		req.Import = strings.TrimSuffix(path.Base(readFile), ".py")
		if err := checkPythonImportPackage(file, req.Import, base, source); err != nil {
			return err
		}
		req.Destination, err = source.read(readFile, base)
		if err != nil {
			return err
		}
	case "path_operation":
		if file != writeFile {
			return fmt.Errorf("path_operation: укажите запись и чтение фикстуры в модуле её теста")
		}
		// The marker is optional for tests without a wall-clock decorator.
		req.Destination, _ = source.read(path.Join(path.Dir(file), "loadmark.py"), base)
	case "context_exit":
		if file != writeFile {
			return fmt.Errorf("write_evidence.python: укажите изменение в модуле проверяемого контекстного менеджера")
		}
	}
	req.Source, err = source.read(file, base)
	if err != nil {
		return err
	}
	verified, err := runNamePythonVerifier[pythonStateWriteReply](pythonStateWriteAST, req)
	if err != nil {
		return fmt.Errorf("write_evidence.python: %w", err)
	}
	if verified.Error != "" {
		return fmt.Errorf("write_evidence.python: %s", verified.Error)
	}
	links := map[string]bool{declaration: req.Kind == "path_operation", w.WriteAt: true, w.Python.ReadAt: true}
	prefix := ""
	if base {
		prefix = "base@"
	}
	for _, line := range verified.EntryLines {
		links[prefix+file+":"+strconv.Itoa(line)] = true
	}
	for _, line := range verified.StateLines {
		links[prefix+readFile+":"+strconv.Itoa(line)] = true
	}
	if err := checkNameWriteWordLinks(p.Words, links); err != nil {
		return err
	}
	objects := nameProofObjects(pair)
	if fixture && len(objects) == 0 {
		return nil
	}
	if len(objects) != 1 || !strings.EqualFold(objects[0], verified.ObjectWord) {
		return fmt.Errorf("proof.words: подтвердите объект %q на проверенном пути записи", verified.ObjectWord)
	}
	return nil
}

type pythonStateWriteReply struct {
	Error      string `json:"error"`
	EntryLines []int  `json:"entry_lines"`
	StateLines []int  `json:"state_lines"`
	ObjectWord string `json:"object_word"`
}

func checkPythonImportPackage(caller, name string, base bool, source *evidenceSource) error {
	pkg := path.Join(path.Dir(caller), name, "__init__.py")
	if base {
		_, err := gitRaw(source.root, "cat-file", "-t", source.base+":"+pkg)
		if err == nil {
			return fmt.Errorf("write_evidence.python: импорт %q совпадает с пакетом %s", name, pkg)
		}
		return nil
	}
	if _, err := source.files.Lstat(pkg); err == nil {
		return fmt.Errorf("write_evidence.python: импорт %q совпадает с пакетом %s", name, pkg)
	}
	return nil
}
