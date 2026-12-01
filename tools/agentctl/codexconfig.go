package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// codexConfiguredRoots asks Codex to resolve its own configuration stack for
// the delegate's working tree. Reading a single TOML file would miss profiles,
// trusted project settings and configuration overrides in the command line.
func codexConfiguredRoots(ctx context.Context, model *exec.Cmd, options []string) ([]string, error) {
	args := append(slices.Clone(options), "app-server", "--stdio")
	serverCtx, stopServer := context.WithCancel(ctx)
	defer stopServer()
	server := codexProbeCommand(serverCtx, model, args...)
	stdin, err := server.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	stdout, err := server.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer stdout.Close()
	if err := server.Start(); err != nil {
		return nil, err
	}
	stopRead := context.AfterFunc(ctx, func() { stdout.Close() })
	defer func() {
		stopRead()
		stopServer()
		stdout.Close()
		_ = server.Wait()
	}()
	decoder := json.NewDecoder(io.LimitReader(stdout, 4<<20))
	encoder := json.NewEncoder(stdin)
	call := func(id int, method string, params map[string]any, dest any) error {
		if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for {
			var reply struct {
				ID     json.RawMessage
				Result json.RawMessage
				Error  json.RawMessage
			}
			if err := decoder.Decode(&reply); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
			if string(reply.ID) != strconv.Itoa(id) {
				continue
			}
			if len(reply.Error) > 0 || len(reply.Result) == 0 {
				return fmt.Errorf("Codex отклонил %s", method)
			}
			if dest != nil {
				return json.Unmarshal(reply.Result, dest)
			}
			return nil
		}
	}
	if err := call(1, "initialize", map[string]any{
		"clientInfo": map[string]string{"name": "devkit-agentctl", "version": "0"},
	}, nil); err != nil {
		if errors.Is(err, io.EOF) && slices.ContainsFunc(options, codexProfileOption) {
			return nil, fmt.Errorf("Codex app-server завершился до initialize с выбранным --profile (-p): %w", err)
		}
		return nil, fmt.Errorf("initialize: %w", err)
	}
	if err := encoder.Encode(map[string]string{"jsonrpc": "2.0", "method": "initialized"}); err != nil {
		return nil, err
	}
	var result struct {
		Config *struct {
			Workspace struct {
				WritableRoots []string `json:"writable_roots"`
			} `json:"sandbox_workspace_write"`
		}
	}
	if err := call(2, "config/read", map[string]any{"cwd": model.Dir, "includeLayers": false}, &result); err != nil {
		return nil, err
	}
	if result.Config == nil {
		return nil, fmt.Errorf("Codex не вернул эффективную конфигурацию")
	}
	return result.Config.Workspace.WritableRoots, nil
}

func codexProfileOption(option string) bool {
	return option == "--profile" || strings.HasPrefix(option, "--profile=") || strings.HasPrefix(option, "-p")
}
