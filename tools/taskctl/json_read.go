package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/taskform"
)

var errJSONDocDirectory = errors.New("необычный файл в материале транзакции")

// checkJSONDoc retains the transaction's file checks for the paths read by
// JSON commands. Check ancestors as well as the file itself.
func checkJSONDoc(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	if !filepath.IsLocal(rel) || rel == "." {
		return fmt.Errorf("путь документа вне проекта: %s", path)
	}
	dir := root
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("символическая ссылка в материале транзакции: %s", dir)
		}
		if i == len(parts)-1 && info.IsDir() {
			return fmt.Errorf("%w: %s", errJSONDocDirectory, dir)
		}
		if i == len(parts)-1 && !info.Mode().IsRegular() || i < len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("необычный файл в материале транзакции: %s", dir)
		}
	}
	return nil
}

// A task detail can report an unreadable Markdown file after listing the row.
func checkJSONTaskDoc(root, path string) error {
	err := checkJSONDoc(root, path)
	if errors.Is(err, errJSONDocDirectory) {
		return nil
	}
	return err
}

func readJSONDoc(root, path string) (drafttx.Image, error) {
	if err := checkJSONDoc(root, path); err != nil {
		return drafttx.Image{}, err
	}
	img, err := drafttx.Read(path)
	perfCountRead(len(img.Data))
	return img, err
}

func loadJSONBoard(root string) (*Board, error) {
	path := boardPath(root)
	if err := checkJSONDoc(root, path); err != nil {
		return nil, err
	}
	return LoadBoard(path)
}

func loadJSONArchive(root string) (*Archive, error) {
	path := archivePath(root)
	if err := checkJSONDoc(root, path); err != nil {
		return nil, err
	}
	return LoadArchive(path)
}

func checkJSONRows(root string, rows []*Row) error {
	main := taskMainRoot(root)
	for _, r := range rows {
		if err := checkJSONTaskDoc(root, taskFilePath(root, r.ID)); err != nil {
			return err
		}
		if err := checkJSONDoc(root, reviewDraftAbs(root, r.ID)); err != nil {
			return err
		}
		if main != root {
			if err := checkJSONTaskDoc(main, taskFilePath(main, r.ID)); err != nil {
				return err
			}
		}
	}
	return nil
}

type jsonBoardFacts struct {
	edges           *edges
	times           map[int]int64
	branched        map[string]bool
	mergeHold       map[string]bool
	branchesUnknown bool
}

func (f *jsonBoardFacts) holdsRow(id string, sv *stageView) bool {
	return f.branched[id] || rowSessionHold(id, sv) != "" || f.branchesUnknown || f.mergeHold[id]
}

// checkedJSONFacts resolves the displayed edges, row dates and Git evidence
// of work on displayed In progress tasks. It runs Git outside the lock and
// gives the merge book only the worktree release records captured under it.
func checkedJSONFacts(root string, b *Board, arch *Archive, rows []*Row, withRowNotes bool) (*jsonBoardFacts, error) {
	facts := &jsonBoardFacts{
		edges:     &edges{b: b, arch: arch, book: &merged.Book{}, briefWhy: true},
		branched:  map[string]bool{},
		mergeHold: map[string]bool{},
	}
	var deps, edgeRecords, inProgress []string
	seen := map[string]bool{}
	sides := depSides(b)
	for _, row := range rows {
		if withRowNotes && canShowIdleNote(row.Sect, row) {
			inProgress = append(inProgress, row.ID)
		}
		if s := sides[row.ID]; s != nil {
			for _, id := range s.after {
				if seen[id] {
					continue
				}
				seen[id] = true
				deps = append(deps, id)
				if _, fixed := facts.edges.prereq(id).FixedEdge(); !fixed {
					edgeRecords = append(edgeRecords, id)
				}
			}
		}
	}
	recordIDs := append(slices.Clone(edgeRecords), inProgress...)
	slices.Sort(recordIDs)
	recordIDs = slices.Compact(recordIDs)

	var board []byte
	workRecords := map[string][]string{}
	resolve := func() error {
		finish := perfStage(root, "edges")
		var needMerge []string
		if len(inProgress) != 0 {
			branches, err := taskBranches(root)
			facts.branchesUnknown = err != nil
			if err == nil {
				for _, id := range inProgress {
					facts.branched[id] = hasTaskBranch(branches, id)
					if !facts.branched[id] {
						needMerge = append(needMerge, id)
					}
				}
			}
		}
		want := append(edgeRecords, needMerge...)
		if len(want) != 0 {
			if board != nil {
				facts.edges.book = merged.OpenWithWorktreeRecords(root, workRecords)
			} else {
				facts.edges.book = merged.Open(root)
			}
			slices.Sort(want)
			facts.edges.book.Expect(slices.Compact(want))
		}
		mergeFailed := false
		for _, id := range deps {
			_, err := facts.edges.book.EdgeChecked(facts.edges.prereq(id))
			mergeFailed = mergeFailed || err != nil
		}
		for _, id := range needMerge {
			verdict, err := facts.edges.book.Task(id)
			mergeFailed = mergeFailed || err != nil
			// При недоступном Git задача сохраняет след работы, как в holdsRow.
			facts.mergeHold[id] = err != nil || verdict.Merged
		}
		if err := finish(); err != nil {
			return err
		}
		var datesErr error
		if withRowNotes {
			finish = perfStage(root, "board_times")
			facts.times, datesErr = boardTimesFrom(root, board)
			if err := finish(); err != nil {
				return err
			}
		}
		warnJSONGit(root, facts.branchesUnknown, mergeFailed, datesErr != nil)
		return nil
	}
	if cliTx == nil || len(recordIDs) == 0 && !withRowNotes {
		return facts, resolve()
	}

	// A linked tree reads the merge records from its own checkout and the
	// common main checkout. Only the current tree supplies board and archive.
	main := merged.MainTree(root)
	common := cliTx.ServiceDir()
	capture := true
	read := func(tree string) (map[string]drafttx.Image, error) {
		images := map[string]drafttx.Image{}
		if tree == root {
			current, err := readJSONDoc(root, boardPath(root))
			if err != nil {
				return nil, err
			}
			images["board"] = current
			if capture {
				board = current.Data
			}
			archive, err := readJSONDoc(root, archivePath(root))
			if err != nil {
				return nil, err
			}
			images["archive"] = archive
		} else if err := drafttx.CheckRelatedSnapshot(tree, common); err != nil {
			return nil, err
		}
		for _, id := range recordIDs {
			var shas []string
			for _, path := range merged.WorktreeRecordPaths(tree, id) {
				img, err := readJSONDoc(tree, path)
				if errors.Is(err, errJSONDocDirectory) {
					continue
				}
				if err != nil {
					return nil, err
				}
				shas = append(shas, taskform.MergedShas(string(img.Data))...)
			}
			slices.Sort(shas)
			shas = slices.Compact(shas)
			if len(shas) != 0 {
				images[id] = drafttx.Image{Data: []byte(strings.Join(shas, "\n")), Exists: true}
				if capture {
					workRecords[id] = append(workRecords[id], shas...)
				}
			}
		}
		return images, nil
	}
	lock := cliTx
	cliTx = nil
	var err error
	cliTx, err = draftReadOutsideWith(root, main, lock, read, func() error {
		capture = false
		return resolve()
	})
	return facts, err
}

// These checks run only after a failed optional Git query. Successful JSON
// reads do not need to probe the repository or the board's history again.
func warnJSONGit(root string, branchesFailed, mergeFailed, datesFailed bool) {
	if !(branchesFailed || mergeFailed || datesFailed) || !jsonGitRepository(root) {
		return
	}
	if branchesFailed {
		fmt.Fprintln(os.Stderr, "предупреждение: Git не прочитал список веток, пометка простоя недоступна")
	}
	if mergeFailed && (!jsonGitRevisionMissing(root, "main") || !jsonGitRevisionMissing(root, "master")) {
		fmt.Fprintln(os.Stderr, "предупреждение: Git не прочитал сведения о слиянии задач")
	}
	if datesFailed && !jsonGitRevisionMissing(root, "HEAD") {
		out, err := exec.Command("git", "-C", root, "ls-tree", "-z", "HEAD", "--", "docs/TASKS.md").Output()
		if err != nil || len(out) != 0 {
			fmt.Fprintln(os.Stderr, "предупреждение: Git не прочитал даты изменений строк доски")
		}
	}
}

func jsonGitRepository(root string) bool {
	if _, err := gitRevParse(root, "--git-dir"); err == nil {
		return true
	}
	// A failed Git executable cannot identify even a checkout on disk.
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
			return true
		}
		if filepath.Dir(dir) == dir {
			return os.Getenv("GIT_DIR") != ""
		}
	}
}

func jsonGitRevisionMissing(root, revision string) bool {
	_, err := gitRevParse(root, "--verify", "--quiet", revision)
	var exit *exec.ExitError
	// Exit 1 from quiet verification is the ordinary absence of a revision.
	return errors.As(err, &exit) && exit.ExitCode() == 1
}
