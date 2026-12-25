package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

func TestAttestServiceFetchesOnlyExpectedTaskRevision(t *testing.T) {
	mirror := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = mirror
		cmd.Env = []string{
			"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		}
		body, err := cmd.Output()
		if err != nil {
			var status *exec.ExitError
			if errors.As(err, &status) {
				t.Fatalf("git %v: %v\n%s", args, err, status.Stderr)
			}
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(body))
	}
	git("init", "--quiet", "--template=", "--initial-branch=xr-42")
	commit := func(content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(mirror, "revision.txt"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "revision.txt")
		git("commit", "-qm", content)
		return git("rev-parse", "HEAD")
	}
	s := runtimeService{TaskPrefix: "XR", Origin: "https://example.invalid/project", Source: mirror}
	req := runtimeRequest{
		ProjectID: s.projectID(), Role: roleReview, Task: "XR-42", Commit: commit("first"),
		Assignment: "10000000-1111-4111-8111-111111111111",
		Targets:    []reviewaudit.RuntimeTarget{{Object: "revision.go#ReadRevision", Check: "result"}},
	}
	ctx := context.Background()
	assertRevision := func(content string) {
		t.Helper()
		tree, err := s.checkout(ctx, t.TempDir(), req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(tree, "revision.txt"))
		if err != nil || string(body) != content {
			t.Fatalf("дерево наблюдателя: %q, %v", body, err)
		}
	}
	assertRevision("first")
	second := commit("second")
	if _, err := s.checkout(ctx, t.TempDir(), req); err == nil || !strings.Contains(err.Error(), "не совпал") {
		t.Fatalf("проверка уступила устаревшей ревизии: %v", err)
	}
	req.Commit = second
	assertRevision("second")

	for _, edit := range []func(*runtimeRequest){
		func(r *runtimeRequest) { r.ProjectID = strings.Repeat("0", 64) },
		func(r *runtimeRequest) { r.Role = roleExec },
		func(r *runtimeRequest) { r.Task = "OTHER-42" },
		func(r *runtimeRequest) { r.Commit = "HEAD" },
		func(r *runtimeRequest) { r.Targets = append(r.Targets, r.Targets[0]) },
	} {
		changed := req
		edit(&changed)
		if err := s.validate(changed); err == nil {
			t.Fatalf("принято изменённое назначение: %+v", changed)
		}
	}
}

func TestAttestServiceDeepensHistoryToAuditBase(t *testing.T) {
	repo := initRuntimeMirror(t)
	run := func(input string, args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = repo
		cmd.Stdin = strings.NewReader(input)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		out, err := cmd.Output()
		if err != nil {
			var status *exec.ExitError
			if errors.As(err, &status) {
				t.Fatalf("git %v: %v\n%s", args, err, status.Stderr)
			}
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	const commit = "committer Fixture <fixture@example.invalid> 1 +0000\ndata 1\nx\n"
	run("commit refs/heads/main\n"+commit+"\n", "fast-import", "--quiet")
	base := run("", "rev-parse", "refs/heads/main")
	var history strings.Builder
	for index := 0; index < 257; index++ {
		history.WriteString("commit refs/heads/xr-42\n" + commit)
		if index == 0 {
			fmt.Fprintf(&history, "from %s\n", base)
		}
		if index == 256 {
			report := fmt.Sprintf(`{"version":1,"id":"XR-42","base_sha":"%s","head_sha":"%s"}`, base, base)
			fmt.Fprintf(&history, "M 100644 inline docs/tasks/XR-42.review-audit.json\ndata %d\n%s\n", len(report), report)
			history.WriteString("M 100644 inline docs/tasks/XR-42.md\ndata 4\ntask\n")
		}
		history.WriteByte('\n')
	}
	run(history.String(), "fast-import", "--quiet")
	req := runtimeRequest{Task: "XR-42", Commit: run("", "rev-parse", "refs/heads/xr-42")}
	s := runtimeService{Source: repo}
	ctx := context.Background()
	checkout := func() (string, string) {
		t.Helper()
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		tree, err := s.checkout(ctx, dir, req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runRuntimeGit(ctx, tree, dir, "merge-base", "--is-ancestor", base, req.Commit); err == nil {
			t.Fatal("фикстура не воспроизвела отсутствие базы после первого fetch")
		}
		return dir, tree
	}
	dir, tree := checkout()
	if err := s.ensureAuditHistory(ctx, dir, tree, req); err != nil {
		t.Fatal(err)
	}
	if _, err := runRuntimeGit(ctx, tree, dir, "merge-base", "--is-ancestor", base, req.Commit); err != nil {
		t.Fatalf("исходная база не стала предком доступной истории: %v", err)
	}
	dir, tree = checkout()
	run("", "update-ref", "refs/heads/xr-42", base)
	if err := s.ensureAuditHistory(ctx, dir, tree, req); err == nil || !strings.Contains(err.Error(), "не совпал") {
		t.Fatalf("догрузка не отклонила перемещённую вершину: %v", err)
	}
}

func TestAttestServicePreservesKeyAndClaimAcrossRuns(t *testing.T) {
	s := runtimeService{State: t.TempDir(), Runner: "reviewer"}
	ctx := context.Background()
	pub, err := s.initKey(ctx)
	if err != nil || !strings.HasPrefix(pub, `reviewer namespaces="devkit-style-001" ssh-ed25519 `) {
		t.Fatalf("открытое доверие: %q, %v", pub, err)
	}
	signature, err := s.sign(ctx, []byte("наблюдение"))
	if err != nil || !strings.HasPrefix(signature, "-----BEGIN SSH SIGNATURE-----") {
		t.Fatalf("подпись одноразового наблюдения: %v", err)
	}
	restarted := runtimeService{State: s.State, Runner: s.Runner}
	if again, err := restarted.initKey(ctx); err != nil || again != pub {
		t.Fatalf("после повтора изменилось открытое доверие: %v", err)
	}
	const assignment = "10000000-1111-4111-8111-111111111111"
	if err := testRuntimeAssignments(t, s.State, 0).claim(assignment); err != nil {
		t.Fatal(err)
	}
	if err := testRuntimeAssignments(t, restarted.State, 0).claim(assignment); err == nil || !strings.Contains(err.Error(), "уже предъявляли") {
		t.Fatalf("служба приняла повтор назначения: %v", err)
	}
}

func TestAttestServiceRemovesInterruptedRunOnRestart(t *testing.T) {
	socketDir, err := os.MkdirTemp("/tmp", "dk-restart-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(socketDir)
	s := runtimeService{State: t.TempDir(), Runner: "reviewer", Socket: filepath.Join(socketDir, "r.sock")}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	publicKey, err := s.initKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const assignment = "10000000-1111-4111-8111-111111111111"
	if err := testRuntimeAssignments(t, s.State, 0).claim(assignment); err != nil {
		t.Fatal(err)
	}
	interrupted := filepath.Join(s.State, "run-101")
	unmarked := filepath.Join(s.State, "run-102")
	outside := t.TempDir()
	marker := ".devkit-runtime-run"
	for _, dir := range []string{interrupted, unmarked} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{interrupted, outside} {
		if err := os.WriteFile(filepath.Join(dir, marker), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(s.State, "run-103")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(interrupted, "external")); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := s.serve(ctx); err != nil {
			t.Errorf("служба не запустилась: %v", err)
		}
	}()
	defer func() {
		cancel()
		<-stopped
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Lstat(s.Socket); err == nil {
			break
		}
		select {
		case <-stopped:
			t.Fatal("служба завершилась до открытия сокета")
		case <-ctx.Done():
			t.Fatal("служба не открыла сокет за отведённое время")
		case <-ticker.C:
		}
	}
	if _, err := os.Lstat(interrupted); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("перезапуск оставил временное дерево: %v", err)
	}
	for _, name := range []string{unmarked, link, filepath.Join(outside, marker), filepath.Join(s.State, "assignments", assignment)} {
		if _, err := os.Lstat(name); err != nil {
			t.Errorf("перезапуск затронул %s: %v", filepath.Base(name), err)
		}
	}
	if after, err := s.allowedSignerLine(ctx); err != nil || after != publicKey {
		t.Fatalf("перезапуск изменил ключ: %v", err)
	}
}

func TestAttestAssignmentLimitPersistsAcrossRestarts(t *testing.T) {
	state := t.TempDir()
	const existing = "10000000-1111-4111-8111-111111111111"
	initial := testRuntimeAssignments(t, state, 2)
	if err := initial.claim(existing); err != nil {
		t.Fatal(err)
	}
	assignments := testRuntimeAssignments(t, state, 2)
	type claimResult struct {
		id  string
		err error
	}
	results := make(chan claimResult, 2)
	const first = "20000000-2222-4222-8222-222222222222"
	const second = "30000000-3333-4333-8333-333333333333"
	for _, id := range []string{first, second} {
		go func() { results <- claimResult{id: id, err: assignments.claim(id)} }()
	}
	var accepted string
	for range 2 {
		result := <-results
		if result.err == nil {
			if accepted != "" {
				t.Fatalf("на одно свободное место приняты %s и %s", accepted, result.id)
			}
			accepted = result.id
		} else if !strings.Contains(result.err.Error(), "журнал назначений заполнен") {
			t.Fatal(result.err)
		}
	}
	if accepted == "" {
		t.Fatal("на свободное место не принято ни одного назначения")
	}
	journal := filepath.Join(state, "assignments")
	entries, err := os.ReadDir(journal)
	if err != nil || len(entries) != 2 {
		t.Fatalf("ожидались исходное назначение и один новый маркер: %v, %v", entries, err)
	}
	if entries[0].Name() != existing || entries[1].Name() != accepted {
		t.Fatalf("журнал должен содержать маркеры %s и %s: %v", existing, accepted, entries)
	}
	if marker, err := entries[1].Info(); err != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
		t.Fatalf("маркер принятого назначения должен быть пустым обычным файлом: %v, %v", marker, err)
	}
	const next = "40000000-4444-4444-8444-444444444444"
	full := testRuntimeAssignments(t, state, 2)
	if err := full.claim(next); err == nil || !strings.Contains(err.Error(), "журнал назначений заполнен") {
		t.Fatalf("после перезапуска журнал потерял предел: %v", err)
	}
	if err := full.claim(existing); err == nil || !strings.Contains(err.Error(), "уже предъявляли") {
		t.Fatalf("предел изменил отказ по прежнему назначению: %v", err)
	}
	expanded := testRuntimeAssignments(t, state, 3)
	if err := expanded.claim(next); err != nil {
		t.Fatalf("проверка лимита после его увеличения владельцем: %v", err)
	}
	if marker, err := os.Lstat(filepath.Join(journal, next)); err != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
		t.Fatalf("увеличенный лимит должен допустить запись пустого маркера: %v, %v", marker, err)
	}
	if _, err := openRuntimeAssignments(state, maxRuntimeAssignmentLimit+1); err == nil {
		t.Fatal("принят недопустимый лимит журнала")
	}
}

func TestAttestAssignmentReportsUnavailableFullJournal(t *testing.T) {
	state := t.TempDir()
	journal := filepath.Join(state, "assignments")
	if err := os.WriteFile(journal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	assignments := runtimeAssignments{dir: journal}
	err := assignments.claim("10000000-1111-4111-8111-111111111111")
	if err == nil || !strings.Contains(err.Error(), "не удалось прочитать журнал назначений") {
		t.Fatalf("нечитаемый журнал должен дать причину отказа: %v", err)
	}
}

func testRuntimeAssignments(t *testing.T, state string, limit int) *runtimeAssignments {
	t.Helper()
	assignments, err := openRuntimeAssignments(state, limit)
	if err != nil {
		t.Fatal(err)
	}
	return assignments
}

func TestAttestServiceNamesInvalidConfigFields(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("служба загружает настройки только под непривилегированной учётной записью")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "service.json")
	for _, tc := range []struct {
		field, value string
	}{
		{"origin", " "},
		{"task_prefix", "xr"},
		{"runner", "invalid runner"},
		{"socket", "relative.sock"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			settings := map[string]string{
				"origin": "https://example.invalid/review", "task_prefix": "XR",
				"runner": "reviewer", "socket": filepath.Join(dir, "r.sock"),
			}
			settings[tc.field] = tc.value
			body, err := json.Marshal(settings)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(config, body, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := readRuntimeServiceConfig(config); err == nil || !strings.HasPrefix(err.Error(), tc.field+":") {
				t.Fatalf("диагностика для %s: %v", tc.field, err)
			}
		})
	}
}

func TestAttestExpiredObservationLeavesAssignmentAvailable(t *testing.T) {
	s := runtimeService{Origin: "https://example.invalid/review", State: t.TempDir()}
	assignments := testRuntimeAssignments(t, s.State, 1)
	req := runtimeRequest{
		ProjectID: s.projectID(), Assignment: "10000000-1111-4111-8111-111111111111", Role: roleReview, Probe: true,
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	reply, err := s.observe(ctx, req, assignments)
	if !errors.Is(err, context.DeadlineExceeded) || len(reply.Evidence) != 0 {
		t.Errorf("просроченное наблюдение: пакет %s, ошибка %v", reply.Evidence, err)
	}
	if err := assignments.claim(req.Assignment); err != nil {
		t.Errorf("просроченное наблюдение заняло назначение: %v", err)
	}
}

func TestAttestServiceReadinessThroughProxy(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dk-probe-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	requester := uint32(os.Geteuid())
	s := runtimeService{
		Origin: "https://example.invalid/review", State: t.TempDir(), Standards: repoRoot(t),
		Source: initRuntimeMirror(t), Runner: "reviewer", Socket: filepath.Join(dir, "r.sock"),
		RequesterUID: &requester,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := s.initKey(ctx); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.Socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	assignments := testRuntimeAssignments(t, s.State, 2)
	done := make(chan error, 1)
	go func() {
		conn, err := listener.AcceptUnix()
		if err == nil {
			err = s.checkRuntimePeer(conn)
			if err == nil {
				s.handle(ctx, conn, assignments)
			} else {
				_ = conn.Close()
			}
		}
		done <- err
	}()
	req := runtimeRequest{
		ProjectID: s.projectID(), Assignment: "10000000-1111-4111-8111-111111111111", Role: roleReview, Probe: true,
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runtimeProxy(s.Socket, bytes.NewReader(body), &out); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var reply runtimeResponse
	if err := decodeRuntimeJSON(out.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Error != "" || reply.Task != reviewaudit.RuntimeProbeTask || reply.Commit == "" {
		t.Fatalf("ответ реальной службы: %+v", reply)
	}
	if err := reviewaudit.CheckRuntimeAttestation(reply.Evidence, reviewaudit.RuntimeAttestation{
		ProjectID: s.projectID(), Assignment: req.Assignment, Session: reply.Session, Probe: true,
	}); err != nil {
		t.Fatal(err)
	}
	req.Assignment = "20000000-2222-4222-8222-222222222222"
	s.Source = filepath.Join(t.TempDir(), "missing.git")
	if _, err := s.observe(ctx, req, assignments); err == nil || !strings.Contains(err.Error(), "источник ревизий недоступен") {
		t.Fatalf("проба скрыла отказ источника ревизий: %v", err)
	}
	req.Assignment = "30000000-3333-4333-8333-333333333333"
	if _, err := s.observe(ctx, req, assignments); err == nil || !strings.Contains(err.Error(), "журнал назначений заполнен") {
		t.Fatalf("следующая проба пропустила предел журнала: %v", err)
	}
}

func TestAttestServiceRejectsAnotherSocketUID(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root допускается к проверке служебного сокета")
	}
	dir, err := os.MkdirTemp("/tmp", "dk-peer-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "r.sock")
	listener, err := listenRuntimeSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	peer, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	requester := uint32(os.Geteuid()) + 1
	s := runtimeService{RequesterUID: &requester}
	if err := s.checkRuntimePeer(peer); err == nil || !strings.Contains(err.Error(), "нет права на независимую проверку") {
		t.Fatalf("чужой UID прошёл проверку подключения: %v", err)
	}
}

func TestAttestRuntimeDistinguishesSSHSetupFailures(t *testing.T) {
	for _, test := range []struct{ diagnostic, expected string }{
		{"Host key verification failed.\n", "ключ узла службы review.example не подтверждён"},
		{"Permission denied (publickey).\n", "SSH-доступ к службе review.example отклонён"},
		{"ssh: connect to host review.example port 22: Connection refused\n", "командная служба review.example недоступна"},
		{"ошибка: локальная служба закрыла подключение без ответа\n", "командная служба review.example закрыла подключение без ответа"},
	} {
		got := runtimeSSHFailure("review.example", test.diagnostic)
		if !strings.Contains(got.Error(), test.expected) || strings.Contains(got.Error(), test.diagnostic) {
			t.Errorf("диагностика %q: %v", test.diagnostic, got)
		}
	}
}

func TestAttestServiceReplacesStaleSocketAndKeepsActiveListener(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dk-socket-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "r.sock")
	first, err := listenRuntimeSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	first.SetUnlinkOnClose(false)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := listenRuntimeSocket(path)
	if err != nil {
		t.Fatalf("перезапуск после оставшегося сокета: %v", err)
	}
	defer second.Close()
	if replacement, err := listenRuntimeSocket(path); err == nil {
		replacement.Close()
		t.Fatal("перезапуск заменил живой сокет")
	}
}

func TestAttestRuntimeTreeSizeLimit(t *testing.T) {
	entries := []byte("100644 blob a 134217728\tfirst\x00100755 blob b     1\tsecond\x00")
	if err := checkRuntimeTree(entries); err == nil || !strings.Contains(err.Error(), "128 МиБ") {
		t.Fatalf("проверка общего размера дерева: %v", err)
	}
	if err := checkRuntimeTree(entries[:bytes.IndexByte(entries, 0)+1]); err != nil {
		t.Fatalf("дерево ровно допустимого размера: %v", err)
	}
}

func TestAttestServiceChecksProtectedBareMirrorFiles(t *testing.T) {
	path := initRuntimeMirror(t)
	workingDirectory := filepath.Join(t.TempDir(), "checkout")
	if err := os.Mkdir(workingDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workingDirectory)
	if err := os.Remove(workingDirectory); err != nil {
		t.Fatal(err)
	}
	if err := checkRuntimeMirror(path); err != nil {
		t.Fatalf("проверка зеркала зависит от доступности рабочего каталога: %v", err)
	}
	if err := os.Chmod(filepath.Join(path, "config"), 0664); err != nil {
		t.Fatal(err)
	}
	if err := checkRuntimeMirror(path); err == nil {
		t.Fatal("принят доступный на запись конфиг зеркала")
	}
}

func initRuntimeMirror(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/bin/git", "init", "-q", "--bare", "--template=", "--", path)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, output)
	}
	head, err := os.ReadFile(filepath.Join(path, "HEAD"))
	if err != nil || !strings.HasPrefix(string(head), "ref: refs/heads/") {
		t.Fatalf("git init не подготовил HEAD bare-зеркала: %v, %q", err, head)
	}
	return path
}

func TestAttestSetupKeepsExistingAdministratorFile(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "local.service")
	if err := writeRuntimeSetupFile(path, []byte("approved")); err != nil {
		t.Fatal(err)
	}
	initial, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeRuntimeSetupFile(path, []byte("approved")); err != nil {
		t.Fatalf("повтор с теми же байтами: %v", err)
	}
	if retried, err := os.Lstat(path); err != nil || !os.SameFile(initial, retried) {
		t.Fatalf("повтор установки заменил существующий файл: %v", err)
	}
	if err := writeRuntimeSetupFile(path, []byte("replacement")); err == nil {
		t.Fatal("установка молча заменила действующую настройку")
	}
	current, err := os.ReadFile(path)
	if err != nil || string(current) != "approved" {
		t.Fatalf("действующая настройка изменилась: %s, %v", current, err)
	}
	if after, err := os.Lstat(path); err != nil || !os.SameFile(initial, after) {
		t.Fatalf("установка заменила существующий файл: %v", err)
	}
}

func TestAttestObservePreservesTemporaryDirectoryFailure(t *testing.T) {
	state := t.TempDir()
	assignments, err := openRuntimeAssignments(state, 10)
	if err != nil {
		t.Fatal(err)
	}
	brokenState := filepath.Join(state, "not-a-directory")
	if err := os.WriteFile(brokenState, nil, 0600); err != nil {
		t.Fatal(err)
	}
	service := runtimeService{Origin: "https://example.invalid/project", State: brokenState}
	request := runtimeRequest{
		Probe: true, ProjectID: service.projectID(), Role: roleReview,
		Assignment: "10000000-1111-4111-8111-111111111111",
	}
	reply, err := service.observe(t.Context(), request, assignments)
	if !errors.Is(err, syscall.ENOTDIR) || !strings.Contains(err.Error(), "проверьте каталог состояния службы") {
		t.Fatalf("ожидалась причина ENOTDIR с контекстом: %v", err)
	}
	if strings.Contains(err.Error(), brokenState) {
		t.Fatalf("в сообщении остался внутренний путь службы: %v", err)
	}
	if len(reply.Evidence) != 0 {
		t.Fatalf("при отказе получены квитанции: %+v", reply)
	}
	if _, err := os.Stat(filepath.Join(assignments.dir, request.Assignment)); err != nil {
		t.Fatalf("назначение не дошло до подготовки дерева: %v", err)
	}
}

func TestRuntimeRunFilesystemErrorPreservesCauseWithoutPath(t *testing.T) {
	const path = "/private-state/run"
	for _, input := range []error{
		&os.PathError{Op: "write", Path: path, Err: os.ErrPermission},
		os.ErrPermission,
	} {
		err := runtimeRunFilesystemError("пометить одноразовое дерево", input)
		if !errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), path) ||
			!strings.Contains(err.Error(), "не удалось пометить одноразовое дерево") {
			t.Fatalf("ожидалась причина отказа записи без служебного пути: %v", err)
		}
	}
}
