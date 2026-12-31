package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/uigate"
)

// stagingBoard is an isolated non-git copy; commands run on the copy before
// any live image is installed.
type stagingBoard struct {
	root       string
	before     map[string]drafttx.Image
	uiEnforced bool
}

var stagingRoots sync.Map

func isStagingBoard(root string) bool {
	_, ok := stagingRoots.Load(root)
	return ok
}

func collectDocs(root string) (map[string]drafttx.Image, error) {
	out := map[string]drafttx.Image{}
	dir := filepath.Join(root, "docs")
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if os.IsNotExist(err) && path == dir {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("символическая ссылка в материале транзакции: %s", path)
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("необычный файл в материале транзакции: %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		img, err := drafttx.Read(path)
		if err != nil {
			return err
		}
		perfCountRead(len(img.Data))
		out[rel] = img
		return nil
	})
	return out, err
}
func newStagingBoard(root string) (*stagingBoard, error) {
	before, err := collectDocs(root)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "devkit-draft-stage-")
	if err != nil {
		return nil, err
	}
	for rel, img := range before {
		path := filepath.Join(dir, rel)
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, discardPartialStage(dir, err)
		}
		if err = os.WriteFile(path, img.Data, os.FileMode(img.Mode)); err != nil {
			return nil, discardPartialStage(dir, err)
		}
		// Запись нового файла пропускает режим через umask. Проекция должна
		// повторять исходный режим, иначе сравнение примет его за правку.
		if err = os.Chmod(path, os.FileMode(img.Mode)); err != nil {
			return nil, discardPartialStage(dir, err)
		}
	}
	stagingRoots.Store(dir, true)
	return &stagingBoard{root: dir, before: before, uiEnforced: uigate.LoadProject(root).Enforced}, nil
}
func (s *stagingBoard) Close() error {
	stagingRoots.Delete(s.root)
	return os.RemoveAll(s.root)
}

// changes returns complete before/after images, placing source files last.
func (s *stagingBoard) changes(sources map[string]bool) ([]drafttx.Change, error) {
	after, err := collectDocs(s.root)
	if err != nil {
		return nil, err
	}
	paths := map[string]bool{}
	for p := range s.before {
		paths[p] = true
	}
	for p := range after {
		paths[p] = true
	}
	names := make([]string, 0, len(paths))
	for p := range paths {
		names = append(names, p)
	}
	sort.Slice(names, func(i, j int) bool {
		if sources[names[i]] != sources[names[j]] {
			return !sources[names[i]]
		}
		return strings.Compare(names[i], names[j]) < 0
	})
	var out []drafttx.Change
	for _, p := range names {
		a, b := s.before[p], after[p]
		if a.Exists == b.Exists && a.Mode == b.Mode && bytes.Equal(a.Data, b.Data) {
			continue
		}
		out = append(out, drafttx.Change{Path: p, Before: a, After: b})
	}
	return out, nil
}

func discardPartialStage(dir string, cause error) error {
	if err := os.RemoveAll(dir); err != nil {
		return errors.Join(cause, fmt.Errorf("не удалось удалить неполную копию доски %s: %w", dir, err))
	}
	return cause
}
