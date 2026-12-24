package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
)

func TestManagedAttestationBindsResponseToRequest(t *testing.T) {
	req := runtimeRequest{
		ProjectID: "project", Assignment: "next", Role: roleReview, Task: "XR-1", Commit: strings.Repeat("a", 40),
	}
	reply := runtimeResponse{
		ProjectID: req.ProjectID, Assignment: req.Assignment, Role: req.Role, Task: req.Task, Commit: req.Commit,
		Session: "observer-fixture", Evidence: json.RawMessage(`[{"object":"fixture"}]`),
	}
	encode := func(r runtimeResponse) []byte {
		t.Helper()
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if got, err := runtimeResponseEvidence(req, encode(reply), nil); err != nil || string(got) != string(reply.Evidence) {
		t.Fatalf("ответ назначенной сессии: %s, %v", got, err)
	}
	for _, change := range []struct {
		name string
		edit func(*runtimeResponse)
	}{
		{"проект", func(r *runtimeResponse) { r.ProjectID = "other-project" }},
		{"задача", func(r *runtimeResponse) { r.Task = "XR-2" }},
		{"ревизия", func(r *runtimeResponse) { r.Commit = strings.Repeat("b", 40) }},
		{"назначение", func(r *runtimeResponse) { r.Assignment = "old" }},
		{"роль", func(r *runtimeResponse) { r.Role = roleExec }},
	} {
		t.Run(change.name, func(t *testing.T) {
			changed := reply
			change.edit(&changed)
			if _, err := runtimeResponseEvidence(req, encode(changed), nil); err == nil {
				t.Fatal("принят ответ с другим назначением")
			}
		})
	}
	if _, err := runtimeResponseEvidence(req, encode(reply), []stage.Author{{Session: reply.Session}}); err == nil {
		t.Fatal("принят ответ автора")
	}
}

func TestManagedAttestationUsesLocalSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dk-runtime-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "review.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	if response, err := requestRuntimeSocket(cancelled, path, []byte("{}")); !errors.Is(err, context.Canceled) || len(response) != 0 {
		t.Fatalf("отменённое подключение к действующему сокету: %s, %v", response, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		finished <- answerRuntimeTestRequest(listener, deadline)
	}()
	req := runtimeRequest{
		ProjectID: strings.Repeat("a", 64), Assignment: "10000000-1111-4111-8111-111111111111",
		Role: roleReview, Task: "XR-1", Commit: strings.Repeat("a", 40),
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	p := reviewaudit.RuntimeClient{Mode: "local", Socket: path}
	evidence, err := requestManagedRuntime(ctx, p, "", req, nil)
	if serviceErr := <-finished; serviceErr != nil {
		t.Fatal(serviceErr)
	}
	if err != nil || !strings.Contains(string(evidence), "socket-fixture") {
		t.Fatalf("ответ локальной службы: %s, %v", evidence, err)
	}
}

func TestAttestReportsSocketClosedWithoutResponse(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dk-no-reply-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "review.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	deadline := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		conn, err := listener.AcceptUnix()
		if err == nil {
			defer conn.Close()
			if err = conn.SetReadDeadline(deadline); err == nil {
				_, err = io.Copy(io.Discard, conn)
			}
		}
		finished <- err
	}()
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	p := reviewaudit.RuntimeClient{Mode: "local", Socket: path}
	evidence, err := requestManagedRuntime(ctx, p, "", runtimeRequest{Role: roleReview}, nil)
	if serviceErr := <-finished; serviceErr != nil {
		t.Fatal(serviceErr)
	}
	if len(evidence) != 0 || err == nil || !strings.Contains(err.Error(), "закрыла подключение без ответа") {
		t.Fatalf("обрыв запроса должен дать диагноз службы: %v", err)
	}
}

func answerRuntimeTestRequest(listener *net.UnixListener, deadline time.Time) error {
	conn, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	body, err := io.ReadAll(conn)
	if err != nil {
		return err
	}
	var req runtimeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	const session = "20000000-2222-4222-8222-222222222222"
	binding, err := json.Marshal(reviewaudit.RuntimeAttestation{
		ProjectID: req.ProjectID, Assignment: req.Assignment, Session: session,
	})
	if err != nil {
		return err
	}
	evidence := fmt.Sprintf(`[{"object":"socket-fixture","object_comparison":{"proof":{"runtime":{"payload":%q}}}}]`,
		`{"managed_assignment":`+string(binding)+"}")
	return json.NewEncoder(conn).Encode(runtimeResponse{
		ProjectID: req.ProjectID, Assignment: req.Assignment, Role: req.Role, Task: req.Task, Commit: req.Commit,
		Session: session, Evidence: json.RawMessage(evidence),
	})
}
