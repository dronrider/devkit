package reviewaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"io/fs"
	"reflect"
	"slices"
	"strings"
)

const (
	runtimeHardLinkObservation = "hard_link_publication"
	runtimePublicationVersion  = 3
)

// ErrRuntimeNegativeControl identifies a receipt with a non-discriminating control.
var ErrRuntimeNegativeControl = errors.New("контроль должен получить os.ErrExist на том же конечном пути и прочитать отличающиеся прежние байты")

// nameRuntimePublicationRecord binds the observer's two runs to an os.Link
// call in the audited revision. Paths are relative to each run's fixture root.
type nameRuntimePublicationRecord struct {
	Version     int                `json:"version"`
	Task        string             `json:"task"`
	Commit      string             `json:"commit"`
	Object      string             `json:"object"`
	Declaration string             `json:"declaration"`
	At          string             `json:"at"`
	Call        string             `json:"call"`
	Source      string             `json:"source"`
	Destination string             `json:"destination"`
	Expected    []string           `json:"expected"`
	Words       []NameProofWord    `json:"words"`
	Published   namePublicationRun `json:"published"`
	Occupied    namePublicationRun `json:"occupied"`
}

type namePublicationRun struct {
	Attempted           bool   `json:"attempted"`
	TemporaryPath       string `json:"temporary_path"`
	DestinationPath     string `json:"destination_path"`
	ReadPath            string `json:"read_path"`
	InputSHA256         string `json:"input_sha256"`
	PriorSHA256         string `json:"prior_sha256,omitempty"`
	ReadSHA256          string `json:"read_sha256"`
	Outcome             string `json:"outcome"`
	TemporaryGoneAtRead bool   `json:"temporary_gone_at_read"`
}

func runtimePayloadVersion(payload string) (int, error) {
	var header struct {
		Version int `json:"version"`
	}
	err := json.Unmarshal([]byte(payload), &header)
	return header.Version, err
}

func readNameRuntimePublication(payload string) (nameRuntimePublicationRecord, error) {
	var run nameRuntimePublicationRecord
	if err := CheckRuntimeJSON([]byte(payload)); err != nil {
		return run, err
	}
	if err := decodeNameRuntimePayload(payload, &run); err != nil {
		return run, err
	}
	if run.Version != runtimePublicationVersion {
		return run, fmt.Errorf("для публикации требуется квитанция version %d", runtimePublicationVersion)
	}
	return run, nil
}

func (run nameRuntimePublicationRecord) checkEvidence(e Evidence, task, declaration string) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	if task == "" || run.Task != task || run.Object != e.Object || run.Declaration != declaration {
		return fmt.Errorf("квитанция публикации относится к другой задаче, цели или объявлению")
	}
	if !fullNameRuntimeCommit.MatchString(run.Commit) {
		return fmt.Errorf("квитанция публикации требует полный SHA")
	}
	if write == nil || run.At == "" || run.At != pair.ActualAt || run.At != write.WriteAt ||
		run.Destination != pair.Actual || run.Destination != write.Target || run.Source != write.Value ||
		run.Call != pair.Proof.Expression {
		return fmt.Errorf("квитанция публикации должна совпадать с точкой вызова, исходным и конечным путём доказательства")
	}
	if !slices.Equal(run.Expected, pair.Expected) || !reflect.DeepEqual(run.Words, pair.Proof.Words) {
		return fmt.Errorf("expected и proof.words должны совпадать с подписанной проверкой публикации")
	}
	main, control := run.Published, run.Occupied
	if !main.hasReadAtDestination() || main.Outcome != "published" || !main.TemporaryGoneAtRead ||
		main.PriorSHA256 != "" || main.ReadSHA256 != main.InputSHA256 {
		return fmt.Errorf("основной прогон должен прочитать исходные байты по конечному пути после удаления временного имени")
	}
	if !control.hasReadAtDestination() || control.Outcome != "destination_exists" ||
		control.DestinationPath != main.DestinationPath || control.InputSHA256 != main.InputSHA256 ||
		!validPublicationDigest(control.PriorSHA256) || control.ReadSHA256 != control.PriorSHA256 ||
		control.ReadSHA256 == main.ReadSHA256 {
		return ErrRuntimeNegativeControl
	}
	return nil
}

func (run namePublicationRun) hasReadAtDestination() bool {
	return run.Attempted &&
		validPublicationPath(run.TemporaryPath) &&
		validPublicationPath(run.DestinationPath) &&
		run.TemporaryPath != run.DestinationPath && run.ReadPath == run.DestinationPath &&
		validPublicationDigest(run.InputSHA256) && validPublicationDigest(run.ReadSHA256)
}

func validPublicationDigest(digest string) bool {
	if len(digest) != 2*sha256.Size || digest != strings.ToLower(digest) {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func validPublicationPath(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.ContainsAny(name, "\\:\x00")
}

func (run nameRuntimePublicationRecord) checkSource(e Evidence, source *evidenceSource) error {
	if err := checkNameRuntimeTree(source.root, source.reportPath, run.Commit); err != nil {
		return fmt.Errorf("proof.runtime.payload.commit: %w", err)
	}
	path, declarationLine, base, err := evidenceLocation(run.Declaration)
	if err != nil || base || !isGoRef(run.Declaration) {
		return fmt.Errorf("квитанция публикации требует объявление Go из коммита прогона")
	}
	sitePath, siteLine, siteBase, err := evidenceLocation(run.At)
	if err != nil || siteBase || sitePath != path {
		return fmt.Errorf("квитанция публикации требует вызов в файле объявления")
	}
	_, body, err := nameRuntimeBlob(source.root, run.Commit, path)
	if err != nil {
		return err
	}
	working, err := source.read(path, false)
	if err != nil {
		return err
	}
	if working != body {
		return fmt.Errorf("%s: содержимое рабочего файла отличается от коммита прогона", path)
	}
	// Parse and check the words against the same immutable blob.
	frozen := *source
	frozen.cache = map[string][]string{path: strings.Split(strings.TrimSuffix(body, "\n"), "\n")}
	g := newQueryGoSource(&frozen)
	tree, err := parser.ParseFile(g.fset, path, body, 0)
	if err != nil {
		return err
	}
	g.files[path] = tree
	fn, err := g.declaration(run.Declaration)
	if err != nil || g.fset.PositionFor(fn.node.Pos(), false).Line != declarationLine ||
		fn.node.Name.Name != nameObjectSymbol(run.Object) {
		return fmt.Errorf("квитанция публикации требует точное объявление проверяемой цели")
	}
	call, parents, err := g.call(fn, run.At, func(expr ast.Expr) bool {
		return g.namePackageSelector(fn, expr, "os", "Link")
	})
	if err != nil {
		return err
	}
	for _, parent := range parents {
		if _, closure := parent.(*ast.FuncLit); closure {
			return fmt.Errorf("квитанция публикации не связывает вызов внутри замыкания с объявлением")
		}
	}
	if g.fset.PositionFor(call.Pos(), false).Line != siteLine || len(call.Args) != 2 || !sameNameExpression(call, run.Call) ||
		!sameNameExpression(call.Args[0], run.Source) || !sameNameExpression(call.Args[1], run.Destination) {
		return fmt.Errorf("квитанция публикации требует точный вызов os.Link с обоими аргументами из исходника")
	}
	pair := e.ObjectComparison
	if len(pair.Expected) == 0 && len(pair.Proof.Words) == 0 && strings.TrimSpace(pair.NoExpectationReason) != "" {
		return nil
	}
	if err := checkNameProofWords(pair, &frozen); err != nil {
		return err
	}
	return checkNameWriteWordLinks(pair.Proof.Words, map[string]bool{run.At: true})
}
