package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/taskform"
)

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
		if i == len(parts)-1 && !info.Mode().IsRegular() || i < len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("необычный файл в материале транзакции: %s", dir)
		}
	}
	return nil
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
		for _, path := range []string{taskFilePath(root, r.ID), reviewDraftAbs(root, r.ID)} {
			if err := checkJSONDoc(root, path); err != nil {
				return err
			}
		}
		if main != root {
			if err := checkJSONDoc(main, taskFilePath(main, r.ID)); err != nil {
				return err
			}
		}
	}
	return nil
}

type jsonBoardFacts struct {
	edges     *edges
	times     map[int]int64
	branched  map[string]bool
	mergeHold map[string]bool
}

func (f *jsonBoardFacts) holdsRow(id string, sv *stageView) bool {
	return f.branched[id] || rowSessionHold(id, sv) != "" || f.mergeHold[id]
}

// checkedJSONFacts resolves the displayed edges, row dates and Git evidence
// of work on displayed In progress tasks. It runs Git outside the lock and
// gives the merge book only the worktree release records captured under it.
func checkedJSONFacts(root string, b *Board, arch *Archive, rows []*Row, withRowNotes bool) (*jsonBoardFacts, error) {
	facts := &jsonBoardFacts{
		edges:     &edges{b: b, arch: arch, book: &merged.Book{}},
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
			branches := taskBranches(root)
			for _, id := range inProgress {
				facts.branched[id] = hasTaskBranch(branches, id)
				if !facts.branched[id] {
					needMerge = append(needMerge, id)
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
		for _, id := range deps {
			facts.edges.of(id)
		}
		for _, id := range needMerge {
			verdict, err := facts.edges.book.Task(id)
			// При недоступном Git задача сохраняет след работы, как в holdsRow.
			facts.mergeHold[id] = err != nil || verdict.Merged
		}
		if err := finish(); err != nil {
			return err
		}
		if withRowNotes {
			finish = perfStage(root, "board_times")
			facts.times = boardTimesFrom(root, board)
			return finish()
		}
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
