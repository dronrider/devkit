package main

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/uigate"
)

const startBoard = "docs/TASKS.md"

func captureDigest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func startCapture(changes []drafttx.Change) *plans.StartCapture {
	capture := &plans.StartCapture{}
	for _, change := range changes {
		file := plans.StartFile{Before: captureDigest(change.Before.Data), After: captureDigest(change.After.Data)}
		if change.Path == startBoard {
			capture.Board = file
		} else {
			capture.Card = &file
		}
	}
	return capture
}

func resumeStart(root, id string, admission uigate.Admission, opts CommitOpts) (string, bool, error) {
	snapshot, err := plans.ReadTask(root, id)
	if err != nil || snapshot == nil {
		return "", false, err
	}
	path, err := plans.TaskPath(id)
	if err != nil {
		return "", false, err
	}
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", false, err
	}
	head, err := gitRun(root, "rev-parse", "HEAD")
	if err != nil {
		return "", false, err
	}
	tracked, err := gitRun(root, "ls-tree", head, "--", filepath.ToSlash(path))
	if err != nil || tracked != "" {
		return "", false, err
	}
	if snapshot.Start == nil || len(snapshot.Revisions) != 1 {
		return "", false, fmt.Errorf("%s: незакоммиченный переход в работу не совпадает с исходным снимком", id)
	}
	planImage, err := drafttx.Read(filepath.Join(root, path))
	if err != nil {
		return "", false, err
	}
	changes := []drafttx.Change{{Path: path, After: planImage}}
	paths := []string{path, startBoard}

	verify := func(path string, proof plans.StartFile) error {
		current, err := drafttx.Read(filepath.Join(root, path))
		if err != nil {
			return err
		}
		before, err := gitrun.RunRaw(root, []string{"show", head + ":./" + filepath.ToSlash(path)}, limit)
		if err != nil {
			return err
		}
		if !current.Exists || captureDigest(current.Data) != proof.After || captureDigest([]byte(before)) != proof.Before {
			return fmt.Errorf("%s: %s изменился после перевода; автоматический коммит старта требует сверки правок", id, path)
		}
		changes = append(changes, drafttx.Change{Path: path, Before: drafttx.Image{Exists: true}, After: current})
		return nil
	}
	if err := verify(startBoard, snapshot.Start.Board); err != nil {
		return "", false, err
	}
	if snapshot.Start.Card != nil {
		card := filepath.ToSlash(filepath.Join("docs", "tasks", id+".md"))
		if err := verify(card, *snapshot.Start.Card); err != nil {
			return "", false, err
		}
		paths = append(paths, card)
	}
	if err := admission.Confirm(); err != nil {
		return "", false, err
	}
	opts.uiCapture = &uiCaptureCommit{changes: changes, admission: admission, expectedBase: head}
	tail, err := opts.apply(root, paths)
	return fmt.Sprintf("%s: завершён коммит перехода в работу%s", id, tail), true, err
}
