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

// checkedJSONEdges resolves just the prerequisites used by the selected rows.
// Git and blame run outside the board lock. Blame uses the board we captured,
// and the merge book reads only the worktree release records we captured.
func checkedJSONEdges(root string, b *Board, arch *Archive, rows []*Row, withTimes bool) (*edges, map[int]int64, error) {
	ed := &edges{b: b, arch: arch, book: &merged.Book{}}
	var deps, want []string
	seen := map[string]bool{}
	sides := depSides(b)
	for _, row := range rows {
		if s := sides[row.ID]; s != nil {
			for _, id := range s.after {
				if seen[id] {
					continue
				}
				seen[id] = true
				deps = append(deps, id)
				if _, fixed := ed.prereq(id).FixedEdge(); !fixed {
					want = append(want, id)
				}
			}
		}
	}

	var board []byte
	var times map[int]int64
	workRecords := map[string][]string{}
	resolve := func() error {
		finish := perfStage(root, "edges")
		if len(want) != 0 {
			if board != nil {
				ed.book = merged.OpenWithWorktreeRecords(root, workRecords)
			} else {
				ed.book = merged.Open(root)
			}
			ed.book.Expect(want)
		}
		for _, id := range deps {
			ed.of(id)
		}
		if err := finish(); err != nil {
			return err
		}
		if withTimes {
			finish = perfStage(root, "board_times")
			times = boardTimesFrom(root, board)
			return finish()
		}
		return nil
	}
	if cliTx == nil || len(want) == 0 && !withTimes {
		err := resolve()
		return ed, times, err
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
		for _, id := range want {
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
	return ed, times, err
}
