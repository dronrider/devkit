package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/stage"
)

func cmdContinuation(start, id string, in io.Reader) (string, error) {
	root, err := findRoot(start)
	if err != nil {
		return "", err
	}
	dec := json.NewDecoder(io.LimitReader(in, 256*1024))
	dec.DisallowUnknownFields()
	var req continuation.Request
	if err := dec.Decode(&req); err != nil {
		return "", fmt.Errorf("запрос продолжения: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", fmt.Errorf("ожидался один запрос продолжения")
	}

	res, err := continuationEngine().Handle(root, id, req)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(res)
	return string(data), err
}

func continuationEngine() continuation.Engine {
	return continuation.Engine{Home: stage.Home(), Supported: func(root string, source continuation.Source) (bool, error) {
		dir, err := harnessDir(root)
		if err != nil {
			return false, nil
		}
		supported, err := continuation.Supports(dir, source)
		if err != nil || !supported {
			return supported, err
		}
		if source.Mode == "standalone" {
			layers, err := mergeLayers(dir, machineConfigPath(), projectConfigPath(root))
			if err != nil {
				return false, err
			}
			if !inList(layers.Enabled, source.Adapter) {
				return false, nil
			}
		}
		return true, nil
	}}
}
