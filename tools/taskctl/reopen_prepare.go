package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/drafttx"
)

type reopenMove struct {
	from, to string
}

func reopenMoves(root, src, dst, id string) ([]reopenMove, error) {
	if src == dst {
		return nil, nil
	}
	dir := filepath.Dir(src)
	satellites, err := filepath.Glob(filepath.Join(dir, id+"-*"))
	if err != nil {
		return nil, err
	}
	files := append([]string{src}, satellites...)
	journal := filepath.Join(dir, id+".review.md")
	if _, err := os.Lstat(journal); err == nil {
		files = append(files, journal)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	var moves []reopenMove
	for _, file := range files {
		info, err := os.Lstat(file)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("перенос требует обычного файла: %s", file)
		}
		target := filepath.Join(filepath.Dir(dst), filepath.Base(file))
		if _, err := os.Lstat(target); err == nil {
			return nil, fmt.Errorf("%s уже существует: устраните дубликат перед reopen", target)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		from, err := filepath.Rel(root, file)
		if err != nil {
			return nil, err
		}
		to, err := filepath.Rel(root, target)
		if err != nil {
			return nil, err
		}
		moves = append(moves, reopenMove{from, to})
	}
	return moves, nil
}

// Ранг цели зависит от её файла в docs/tasks. Возвращаем файлы на
// проекции до пересчёта, а настоящий каталог меняем после подготовки.
func rehydrateReopened(staged *stagingBoard, b *Board, moves []reopenMove) (*Board, error) {
	for _, move := range moves {
		oldPath := filepath.Join(staged.root, move.from)
		newPath := filepath.Join(staged.root, move.to)
		if err := os.Rename(oldPath, newPath); err != nil {
			return nil, err
		}
		if filepath.Ext(newPath) == ".md" {
			if err := rewriteLinksInFile(newPath, filepath.Dir(oldPath), filepath.Dir(newPath)); err != nil {
				return nil, err
			}
		}
	}
	projected := *b
	projected.Path = boardPath(staged.root)
	_, restored, err := rehydrate(&projected)
	return restored, err
}

func reopenLinkTargets(root string, moves []reopenMove) map[string]string {
	targets := make(map[string]string, len(moves))
	for _, move := range moves {
		targets[filepath.Join(root, move.from)] = filepath.Join(root, move.to)
	}
	return targets
}

func reopenReferences(root string, staged *stagingBoard, moves []reopenMove) ([]drafttx.Change, error) {
	if len(moves) == 0 {
		return nil, nil
	}
	stagedTargets := reopenLinkTargets(staged.root, moves)
	if err := walkReferenceFiles(staged.root, false, func(path string, _ os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := rewriteReferenceLinks(string(data), filepath.Dir(path), stagedTargets)
		if text == string(data) {
			return nil
		}
		return os.WriteFile(path, []byte(text), 0o644)
	}); err != nil {
		return nil, err
	}

	targets := reopenLinkTargets(root, moves)
	var changes []drafttx.Change
	err := walkReferenceFiles(root, true, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		before, err := drafttx.Read(path)
		if err != nil {
			return err
		}
		if !before.Exists {
			return nil
		}
		text := rewriteReferenceLinks(string(before.Data), filepath.Dir(path), targets)
		if text == string(before.Data) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		after := before
		after.Data = []byte(text)
		changes = append(changes, drafttx.Change{Path: rel, Before: before, After: after})
		return nil
	})
	return changes, err
}

func applyReopened(root string, staged *stagingBoard, moves []reopenMove) ([]string, error) {
	references, err := reopenReferences(root, staged, moves)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]bool, len(moves))
	for _, move := range moves {
		sources[move.from] = true
	}
	changes, err := staged.changes(sources)
	if err != nil {
		return nil, err
	}
	changes = append(references, changes...)
	lock := cliTx
	if lock == nil {
		lock, err = drafttx.Acquire(root)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	if err := lock.Apply(root, changes); err != nil {
		return nil, err
	}
	if cliTx != nil {
		for _, move := range moves {
			cliIndexAction(root, filepath.Join(root, move.from), filepath.Join(root, move.to))
		}
	}
	paths := make([]string, len(changes))
	for i, change := range changes {
		paths[i] = change.Path
	}
	return paths, nil
}
