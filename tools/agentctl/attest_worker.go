package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
)

const (
	runtimeObservationWorker   = "--runtime-observation-worker"
	maxRuntimeObservationInput = 8 * maxRuntimeRequest
)

func (s runtimeService) runObservationWorker(ctx context.Context, binary, tree string, request runtimeRequest) (runtimeResponse, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return runtimeResponse{}, err
	}
	supervised, supervisor, err := os.Pipe()
	if err != nil {
		return runtimeResponse{}, err
	}
	defer supervised.Close()
	defer supervisor.Close()
	cmd := exec.CommandContext(ctx, binary, runtimeObservationWorker, tree, s.Standards, s.State, s.Runner)
	cmd.ExtraFiles = []*os.File{supervised}
	cmd.Dir = tree
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + tree,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_NO_LAZY_FETCH=1"}
	cmd.Stdin = bytes.NewReader(body)
	var out runtimeResponseBuffer
	cmd.Stdout = &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 3 * time.Second
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}
	processErr := cmd.Run()
	if err := ctx.Err(); err != nil {
		return runtimeResponse{}, err
	}
	if out.exceeded {
		return runtimeResponse{}, errors.New("ответ процесса наблюдения превышает допустимый размер")
	}
	if processErr != nil {
		return runtimeResponse{}, fmt.Errorf("процесс наблюдения завершился без результата: %w", processErr)
	}
	var reply runtimeResponse
	if err := decodeRuntimeJSON(out.body.Bytes(), &reply); err != nil {
		return runtimeResponse{}, fmt.Errorf("процесс наблюдения вернул некорректный ответ: %w", err)
	}
	if reply.Error != "" {
		return runtimeResponse{}, errors.New(reply.Error)
	}
	return reply, nil
}

func runtimeObservationWorkerCLI(args []string) bool {
	if len(args) == 0 || args[0] != runtimeObservationWorker {
		return false
	}
	needArgs(args[1:], 4, 4, runtimeObservationWorker)
	if err := gitrun.UseSupervisedProcessGroup(); err != nil {
		fail(err)
	}
	// Only the daemon keeps the writing end open. A killed daemon must not
	// leave an active observer behind to use a tree the next daemon cleans up.
	const supervisorFD = 3
	supervisor := os.NewFile(supervisorFD, "служебный канал наблюдателя")
	info, err := supervisor.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		fail(errors.New("для наблюдения нужен действующий процесс службы"))
	}
	syscall.CloseOnExec(supervisorFD)
	go func() {
		var unused [1]byte
		_, _ = supervisor.Read(unused[:])
		_ = syscall.Kill(-os.Getpid(), syscall.SIGKILL)
	}()
	body, err := io.ReadAll(io.LimitReader(os.Stdin, maxRuntimeObservationInput+1))
	var request runtimeRequest
	if err == nil && len(body) > maxRuntimeObservationInput {
		err = errors.New("назначение наблюдателя превышает допустимый размер")
	}
	if err == nil {
		err = decodeRuntimeJSON(body, &request)
	}
	var reply runtimeResponse
	if err == nil {
		s := runtimeService{Standards: args[2], State: args[3], Runner: args[4]}
		reply, err = s.finishObservation(context.Background(), args[1], request)
	}
	if err != nil {
		reply = runtimeResponse{Error: err.Error()}
	}
	if err := json.NewEncoder(os.Stdout).Encode(reply); err != nil {
		fail(err)
	}
	return true
}
