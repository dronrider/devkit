package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAttestObservationStopsOnSupervisorExit(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	request, input, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer request.Close()
	defer input.Close()
	supervised, supervisor, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer supervised.Close()
	defer supervisor.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	cmd := exec.CommandContext(ctx, binary, runtimeObservationWorker, dir, dir, dir, "reviewer")
	cmd.Stdin = request
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{supervised}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.Close(); err != nil {
		t.Error(err)
	}
	err = cmd.Wait()
	var status *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &status) || status.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("наблюдатель должен завершиться при закрытии канала службы: %v, %v", err, ctx.Err())
	}
}

func TestAttestObservationCancellationStopsWorkerGroup(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dk-worker-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "worker.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	limit := time.Now().Add(8 * time.Second)
	if err := listener.SetDeadline(limit); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(dir, "worker")
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(binary, "'", "'\\''") + "' -test.run=^TestAttestSynchronousWorkerFixture$ -- \"$@\"\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	s := runtimeService{Standards: socket}
	go func() {
		reply, err := s.runObservationWorker(ctx, worker, dir, runtimeRequest{})
		if len(reply.Evidence) != 0 {
			err = fmt.Errorf("отменённое наблюдение вернуло квитанцию")
		}
		done <- err
	}()
	conn, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(limit); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("после отмены дочерний процесс не закрыл соединение: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("причина отмены: %v", err)
		}
	case <-time.After(time.Until(limit)):
		t.Fatal("воркер не закончил работу после отмены")
	}
}

func TestAttestSynchronousWorkerFixture(t *testing.T) {
	args := os.Args[1:]
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) == 6 && args[1] == runtimeObservationWorker {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAttestSynchronousWorkerFixture$", "--", "descendant", args[3])
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	if len(args) == 3 && args[1] == "descendant" {
		conn, err := net.Dial("unix", args[2])
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := io.Copy(io.Discard, conn); err != nil {
			t.Fatal(err)
		}
	}
}
