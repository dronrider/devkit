package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/stage"
)

func TestReviewAttestationIsBoundToAssignment(t *testing.T) {
	dir := t.TempDir()
	observer := filepath.Join(dir, "observer")
	// A standalone observer sees only the assignment on stdin.
	script := `#!/bin/sh
test -z "$SSH_AUTH_SOCK$HOME$DEVKIT_STYLE_RUN_ALLOWED_SIGNERS" || exit 2
test "$#" -eq 0 || exit 3
cat > request
printf '{"assignment":"r1","role":"review","session":"child","evidence":[{"object":"test"}]}'
`
	if err := os.WriteFile(observer, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", "parent")
	a := runtimeRequest{Assignment: "r1", Role: roleReview, Task: "T-001", Commit: strings.Repeat("a", 40)}
	got, err := observeRuntime(context.Background(), observer, a)
	if err != nil || !bytes.Contains(got, []byte("test")) {
		t.Fatalf("%s %v", got, err)
	}
	request, err := os.ReadFile(filepath.Join(dir, "request"))
	if err != nil {
		t.Fatal(err)
	}
	var sent runtimeRequest
	if err = json.Unmarshal(request, &sent); err != nil || sent.Task != a.Task || sent.Commit != a.Commit {
		t.Fatalf("bad request %s", request)
	}
	if _, err = observeRuntime(context.Background(), observer, a, stage.Author{Session: "child"}); err == nil {
		t.Fatal("accepted author")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "child")
	if _, err = observeRuntime(context.Background(), observer, a); err == nil {
		t.Fatal("accepted dispatcher")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "parent")
	a.Role = "exec"
	if _, err = observeRuntime(context.Background(), observer, a); err == nil {
		t.Fatal("accepted exec role")
	}
	a.Role = roleReview
	a.Assignment = "next"
	if _, err = observeRuntime(context.Background(), observer, a); err == nil {
		t.Fatal("accepted old observation")
	}
}

func TestAttestationCannotLoadProjectPolicy(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	path := filepath.Join(home, ".devkit")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "policy"), filepath.Join(path, "style-runtime.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "policy"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRuntimePolicy(home, root); err == nil || !strings.Contains(err.Error(), "вне") {
		t.Fatalf("project policy: %v", err)
	}
}

func TestAttestSignsWithAgentOnly(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "a")
	// Keep the socket name within the platform limit even in a long TMPDIR.
	if len(socket) >= 100 {
		short, err := os.MkdirTemp("/tmp", "dk-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(short)
		socket = filepath.Join(short, "a")
	}
	t.Setenv("SSH_AUTH_SOCK", socket)
	agent := exec.Command("ssh-agent", "-D", "-a", socket)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { agent.Process.Kill(); agent.Wait() }()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	key := filepath.Join(dir, "fixture")
	for _, cmd := range []*exec.Cmd{exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key), exec.Command("ssh-add", key)} {
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	payload := []byte("observed bytes")
	sig, err := signRuntimePayload(context.Background(), key+".pub", os.Getenv("SSH_AUTH_SOCK"), payload)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	allowed := filepath.Join(dir, "allowed")
	proof := filepath.Join(dir, "signature")
	if err = os.WriteFile(allowed, append([]byte("test "), pub...), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(proof, []byte(sig), 0600); err != nil {
		t.Fatal(err)
	}
	verify := exec.Command("ssh-keygen", "-Y", "verify", "-f", allowed, "-I", "test", "-n", "devkit-style-001", "-s", proof)
	verify.Stdin = bytes.NewReader(payload)
	if out, err := verify.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err = signRuntimePayload(context.Background(), key+".pub", os.Getenv("SSH_AUTH_SOCK"), payload); err == nil {
		t.Fatal("подпись без агента")
	}
}

func TestAttestRejectsAmbiguousObserver(t *testing.T) {
	for _, response := range []string{
		`{"assignment":"old","assignment":"current","role":"review"}`,
		`{"role":"exec","ROLE":"review"}`,
		`{"session":"parent","\u0073ession":"reviewer"}`,
		`{"session":"reviewer"}{}`,
	} {
		if err := decodeRuntimeJSON([]byte(response), &runtimeResponse{}); err == nil {
			t.Errorf("неоднозначный ответ принят %s", response)
		}
	}
}

func TestAttestIdentifiesMissingSetting(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".devkit")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := runtimePolicy{}
	for _, name := range []string{"root", "runner", "observer", "public_key"} {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "style-runtime.json")
		if err = os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = loadRuntimePolicy(home, root); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("настройка %q: %v", name, err)
		}
		switch name {
		case "root":
			p.Root = root
		case "runner":
			p.Runner = "test"
		case "observer":
			p.Observer = "/bin/sh"
		}
	}
}
