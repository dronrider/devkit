package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

const (
	maxRuntimeRequest             = 128 << 10
	maxRuntimeTargets             = 128
	runtimeServiceTimeout         = 25 * time.Minute
	runtimeSourceTimeout          = 30 * time.Second
	maxRuntimeTreeBytes           = 128 << 20
	defaultRuntimeAssignmentLimit = 65_536
	maxRuntimeAssignmentLimit     = 262_144
	runtimeRunPrefix              = "run-"
	runtimeRunMarker              = ".devkit-runtime-run"
)

type runtimeService struct {
	Origin         string  `json:"origin"`
	Source         string  `json:"source"`
	Standards      string  `json:"standards"`
	TaskPrefix     string  `json:"task_prefix"`
	State          string  `json:"state"`
	Socket         string  `json:"socket"`
	Runner         string  `json:"runner"`
	RequesterUID   *uint32 `json:"requester_uid,omitempty"`
	MaxAssignments int     `json:"max_assignments,omitempty"`
}

// The daemon and forced SSH command do not consult workspace or user settings.
func runtimeServiceCLI(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "attest-init", "attest-serve", "attest-proxy", "attest-install", "attest-setup-local":
		if len(args) == 2 && helpRequested(args) {
			fmt.Print(usageText)
			return true
		}
	default:
		return false
	}
	if args[0] == "attest-install" || args[0] == "attest-setup-local" {
		needArgs(args[1:], 1, 2, args[0]+" <абсолютный путь> [sha256]")
		body, err := readRuntimeBundle(args[1])
		if err != nil {
			fail(err)
		}
		if len(args) == 3 && fmt.Sprintf("%x", sha256.Sum256(body)) != args[2] {
			fail(errors.New("комплект изменился после проверки, проверьте его и повторите установку"))
		}
		if args[0] == "attest-install" {
			message, err := reviewaudit.InstallRuntimeProfile(body)
			if err != nil {
				fail(err)
			}
			fmt.Println(message)
		} else if err := setupLocalRuntime(body); err != nil {
			fail(err)
		}
		return true
	}
	needArgs(args[1:], 1, 1, args[0]+" <абсолютный путь>")
	if args[0] == "attest-proxy" {
		if err := runtimeProxy(args[1], os.Stdin, os.Stdout); err != nil {
			fail(err)
		}
		return true
	}
	s, err := readRuntimeServiceConfig(args[1])
	if err != nil {
		fail(err)
	}
	if args[0] == "attest-init" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		line, err := s.initKey(ctx)
		if err != nil {
			fail(err)
		}
		fmt.Println(line)
	} else {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := s.serve(ctx); err != nil {
			fail(err)
		}
	}
	return true
}

func readRuntimeBundle(file string) ([]byte, error) {
	if !filepath.IsAbs(file) {
		return nil, errors.New("укажите абсолютный путь к комплекту профиля")
	}
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("комплект профиля должен быть обычным файлом")
	}
	return readRuntimeRequest(f)
}

var (
	servicePrincipal  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	serviceTaskPrefix = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,15}$`)
	serviceTask       = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,15}-[0-9]{1,12}$`)
	serviceCommit     = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	serviceNonce      = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func (s runtimeService) projectID() string      { return reviewaudit.RuntimeProjectID(s.Origin) }
func (s runtimeService) signingKeyPath() string { return filepath.Join(s.State, "signing-key") }

func readRuntimeServiceConfig(path string) (runtimeService, error) {
	var s runtimeService
	if os.Geteuid() == 0 {
		return s, errors.New("запускайте службу независимой проверки под отдельной непривилегированной учётной записью")
	}
	if err := checkProtectedRuntimePath(path, runtimeRegularFile); err != nil {
		return s, fmt.Errorf("настройка службы: %w", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer file.Close()
	data, err := readRuntimeRequest(file)
	if err != nil {
		return s, err
	}
	if err := decodeRuntimeJSON(data, &s); err != nil {
		return s, err
	}
	if _, err := runtimeAssignmentLimit(s.MaxAssignments); err != nil {
		return s, err
	}
	if s.Origin == "" || strings.TrimSpace(s.Origin) != s.Origin || strings.ContainsAny(s.Origin, "\x00\r\n") {
		return s, errors.New("origin: укажите точное значение origin проекта")
	}
	if !serviceTaskPrefix.MatchString(s.TaskPrefix) {
		return s, errors.New("task_prefix: начните префикс с заглавной латинской буквы, затем используйте до 15 таких букв или цифр")
	}
	if !servicePrincipal.MatchString(s.Runner) {
		return s, errors.New("runner: укажите имя подписанта до 128 символов из латинских букв, цифр, _, . и -, начиная с буквы, цифры или _")
	}
	if !filepath.IsAbs(s.Socket) || filepath.Clean(s.Socket) != s.Socket {
		return s, errors.New("socket: укажите нормализованный абсолютный путь к сокету")
	}
	for _, item := range []struct {
		name, path string
		kind       runtimePathKind
	}{
		{"state", s.State, runtimeDirectory},
		{"standards", s.Standards, runtimeDirectory},
		{"socket", filepath.Dir(s.Socket), runtimeDirectory},
	} {
		if err := checkProtectedRuntimePath(item.path, item.kind); err != nil {
			return s, fmt.Errorf("%s: %w", item.name, err)
		}
	}
	if err := checkRuntimeStandards(s.Standards); err != nil {
		return s, err
	}
	if err := checkRuntimeSource(s.Source); err != nil {
		return s, err
	}
	info, err := os.Stat(s.State)
	if err != nil {
		return s, err
	}
	if info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return s, errors.New("каталог state должен принадлежать учётной записи службы и иметь права 0700")
	}
	return s, nil
}

func checkRuntimeSource(source string) error {
	if filepath.IsAbs(source) {
		if err := checkRuntimeMirror(source); err != nil {
			return fmt.Errorf("source: %w", err)
		}
	} else if remote, err := url.Parse(source); err != nil || remote.Scheme != "https" || remote.Hostname() == "" ||
		remote.User != nil || remote.RawQuery != "" || remote.Fragment != "" {
		return errors.New("source: нужен HTTPS-адрес без учётных данных или путь к защищённому зеркалу")
	}
	return nil
}

func checkRuntimeStandards(root string) error {
	for _, name := range []string{"RULES.architecture.md", "RULES.style.md", "RULES.md"} {
		if err := checkProtectedRuntimePath(filepath.Join(root, name), runtimeRegularFile); err != nil {
			return fmt.Errorf("standards: %w", err)
		}
	}
	return nil
}

func checkRuntimeMirror(root string) error {
	if err := checkProtectedRuntimePath(root, runtimeDirectory); err != nil {
		return err
	}
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		uid := info.Sys().(*syscall.Stat_t).Uid
		if (!info.IsDir() && !info.Mode().IsRegular()) || info.Mode().Perm()&0022 != 0 ||
			(uid != 0 && uid != uint32(os.Geteuid())) {
			return errors.New("зеркало Git должно принадлежать администратору или службе и не содержать ссылок")
		}
		return nil
	}); err != nil {
		return err
	}
	for _, name := range []string{"objects/info/alternates", "objects/info/http-alternates", "info/grafts"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("зеркало Git должно хранить свои объекты и историю")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/git", "config", "--file", filepath.Join(root, "config"), "--no-includes", "--list", "--null")
	// The installer may be running from a checkout the observer cannot enter.
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	var result runtimeResponseBuffer
	cmd.Stdout = &result
	if err := cmd.Run(); err != nil {
		return errors.New("источником на диске должен быть защищённый bare-репозиторий Git")
	}
	bare := false
	for _, item := range strings.Split(string(result.body.Bytes()), "\x00") {
		key, value, _ := strings.Cut(item, "\n")
		switch {
		case strings.HasPrefix(key, "include.") || strings.HasPrefix(key, "includeif."):
			return errors.New("конфигурация зеркала Git должна быть в одном защищённом файле")
		case key == "core.bare":
			bare = value == "true"
		}
	}
	if !bare {
		return errors.New("источником на диске должен быть защищённый bare-репозиторий Git")
	}
	return nil
}

type runtimePathKind os.FileMode

const (
	runtimeRegularFile runtimePathKind = 0
	runtimeDirectory   runtimePathKind = runtimePathKind(os.ModeDir)
)

func checkProtectedRuntimePath(path string, kind runtimePathKind) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("нужен абсолютный путь")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if path != resolved {
		return errors.New("используйте физический путь без ссылок")
	}
	for name, wantKind := resolved, kind; ; name, wantKind = filepath.Dir(name), runtimeDirectory {
		info, err := os.Lstat(name)
		if err != nil {
			return err
		}
		uid := info.Sys().(*syscall.Stat_t).Uid
		protected := info.Mode().Perm()&0022 == 0 ||
			(wantKind == runtimeDirectory && name != resolved && uid == 0 && info.Mode()&os.ModeSticky != 0)
		if runtimePathKind(info.Mode().Type()) != wantKind || !protected || (uid != 0 && uid != uint32(os.Geteuid())) {
			return errors.New("файл и каталог должны быть защищены от записи автора")
		}
		if name == filepath.Dir(name) {
			return nil
		}
	}
}

func readRuntimeRequest(input io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(input, maxRuntimeRequest+1))
	if err == nil && len(body) > maxRuntimeRequest {
		err = errors.New("назначение превышает допустимый размер")
	}
	return body, err
}

func (s runtimeService) validate(req runtimeRequest) error {
	if req.ProjectID != s.projectID() || req.Role != roleReview || !serviceNonce.MatchString(req.Assignment) {
		return errors.New("назначение не относится к проекту и роли review")
	}
	if req.Probe {
		if req.Task != "" || req.Commit != "" || len(req.Targets) != 0 {
			return errors.New("проверка готовности сама создаёт материал")
		}
		return nil
	}
	if !serviceTask.MatchString(req.Task) || !strings.HasPrefix(req.Task, s.TaskPrefix+"-") || !serviceCommit.MatchString(req.Commit) {
		return errors.New("неверные задача или полный SHA")
	}
	if len(req.Targets) == 0 || len(req.Targets) > maxRuntimeTargets {
		return fmt.Errorf("нужны открытые цели writes/result, максимум %d за прогон", maxRuntimeTargets)
	}
	seen := make(map[reviewaudit.RuntimeTarget]bool, len(req.Targets))
	for _, target := range req.Targets {
		if target.Object == "" || len(target.Object) > 1024 || strings.ContainsAny(target.Object, "\x00\r\n") ||
			(target.Check != "writes" && target.Check != "result") || seen[target] {
			return errors.New("назначение содержит неверную или повторную цель")
		}
		seen[target] = true
	}
	return nil
}

func (s runtimeService) observe(ctx context.Context, req runtimeRequest, assignments *runtimeAssignments) (runtimeResponse, error) {
	if err := ctx.Err(); err != nil {
		return runtimeResponse{}, err
	}
	if err := s.validate(req); err != nil {
		return runtimeResponse{}, err
	}
	if err := assignments.claim(req.Assignment); err != nil {
		return runtimeResponse{}, err
	}
	dir, err := os.MkdirTemp(s.State, runtimeRunPrefix)
	if err != nil {
		return runtimeResponse{}, runtimeRunFilesystemError("подготовить одноразовое дерево", err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, runtimeRunMarker), nil, 0600); err != nil {
		return runtimeResponse{}, runtimeRunFilesystemError("пометить одноразовое дерево", err)
	}
	var tree string
	if req.Probe {
		if err := s.prepareSourceGit(ctx, dir); err != nil {
			return runtimeResponse{}, err
		}
		if _, err := runRuntimeGit(ctx, dir, dir, "ls-remote", "--", s.Source, "HEAD"); err != nil {
			return runtimeResponse{}, errors.New("проверка готовности: источник ревизий недоступен службе")
		}
		tree = filepath.Join(dir, "tree")
		if err := os.Mkdir(tree, 0700); err != nil {
			return runtimeResponse{}, runtimeRunFilesystemError("создать дерево пробы", err)
		}
	} else {
		tree, err = s.checkout(ctx, dir, req)
		if err != nil {
			return runtimeResponse{}, err
		}
		if err := s.ensureAuditHistory(ctx, dir, tree, req); err != nil {
			return runtimeResponse{}, err
		}
	}
	binary, err := os.Executable()
	if err != nil {
		return runtimeResponse{}, err
	}
	return s.runObservationWorker(ctx, binary, tree, req)
}

func runtimeRunFilesystemError(action string, err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return fmt.Errorf("не удалось %s, проверьте каталог состояния службы: %w", action, err)
}

func (s runtimeService) finishObservation(ctx context.Context, tree string, req runtimeRequest) (runtimeResponse, error) {
	if req.Probe {
		req.Task = reviewaudit.RuntimeProbeTask
		commit, targets, err := reviewaudit.PrepareRuntimeProbe(tree, s.Standards)
		if err != nil {
			return runtimeResponse{}, fmt.Errorf("проверка готовности не смогла создать одноразовый аудит: %w", err)
		}
		req.Commit, req.Targets = commit, targets
	} else if err := reviewaudit.CheckManagedRuntimeScope(tree, s.Standards, req.Task, req.Commit, req.Targets); err != nil {
		return runtimeResponse{}, fmt.Errorf("цели не совпали с аудитом проверяемой ревизии: %w", err)
	}
	session, err := newSessionID()
	if err != nil {
		return runtimeResponse{}, err
	}
	packet, err := reviewaudit.ObserveManagedGo(ctx, tree, s.Standards, req.Task, req.Commit, req.Targets)
	if err != nil {
		return runtimeResponse{}, err
	}
	signed, err := reviewaudit.SignManagedRuntime(tree, s.Standards, req.Task, req.Commit, s.Runner, req.Targets,
		reviewaudit.RuntimeAttestation{ProjectID: req.ProjectID, Assignment: req.Assignment, Session: session, Probe: req.Probe},
		packet, func(data []byte) (string, error) { return s.sign(ctx, data) })
	if err != nil {
		return runtimeResponse{}, err
	}
	return runtimeResponse{
		ProjectID: req.ProjectID, Task: req.Task, Commit: req.Commit, Assignment: req.Assignment,
		Role: req.Role, Session: session, Evidence: signed,
	}, nil
}

type runtimeAssignments struct {
	mu        sync.Mutex
	dir       string
	remaining int
}

func runtimeAssignmentLimit(configured int) (int, error) {
	if configured < 0 || configured > maxRuntimeAssignmentLimit {
		return 0, fmt.Errorf("max_assignments должен быть от 0 до %d", maxRuntimeAssignmentLimit)
	}
	if configured == 0 {
		return defaultRuntimeAssignmentLimit, nil
	}
	return configured, nil
}

func openRuntimeAssignments(state string, configured int) (*runtimeAssignments, error) {
	limit, err := runtimeAssignmentLimit(configured)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(state, "assignments")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("не удалось создать журнал назначений: %w", err)
	}
	file, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть журнал назначений: %w", err)
	}
	defer file.Close()
	remaining := limit
	for remaining > 0 {
		names, err := file.Readdirnames(min(remaining, 512))
		remaining -= len(names)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("не удалось прочитать журнал назначений: %w", err)
		}
	}
	return &runtimeAssignments{dir: dir, remaining: remaining}, nil
}

var errRuntimeAssignmentAlreadyClaimed = errors.New("назначение уже предъявляли, запросите новый прогон")

// The service holds its state lock while the journal is open. The mutex
// serializes claims and keeps the remaining capacity consistent across workers.
func (a *runtimeAssignments) claim(assignment string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	path := filepath.Join(a.dir, assignment)
	if a.remaining == 0 {
		_, err := os.Lstat(path)
		switch {
		case err == nil:
			return errRuntimeAssignmentAlreadyClaimed
		case errors.Is(err, os.ErrNotExist):
			return errors.New("журнал назначений заполнен, обратитесь к владельцу службы для проверки лимита max_assignments")
		default:
			return errors.New("не удалось прочитать журнал назначений")
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return errRuntimeAssignmentAlreadyClaimed
	}
	if err != nil {
		return errors.New("не удалось записать назначение")
	}
	a.remaining--
	if err := f.Close(); err != nil {
		return errors.New("не удалось завершить запись назначения")
	}
	return nil
}

func (s runtimeService) checkout(ctx context.Context, dir string, req runtimeRequest) (string, error) {
	tree := filepath.Join(dir, "tree")
	if err := os.Mkdir(tree, 0700); err != nil {
		return "", err
	}
	if err := s.prepareSourceGit(ctx, dir); err != nil {
		return "", err
	}
	git := func(args ...string) ([]byte, error) { return runRuntimeGit(ctx, tree, dir, args...) }
	format := "sha1"
	if len(req.Commit) == 64 {
		format = "sha256"
	}
	if _, err := git("init", "--quiet", "--template=", "--object-format="+format); err != nil {
		return "", errors.New("не удалось создать git-дерево проверяющего")
	}
	if err := s.fetchRuntimeRevision(ctx, dir, tree, req, "--depth=256"); err != nil {
		return "", err
	}
	entries, err := git("ls-tree", "-rlz", "--full-tree", req.Commit)
	if err != nil {
		return "", errors.New("не удалось проверить содержимое ревизии")
	}
	if err := checkRuntimeTree(entries); err != nil {
		return "", err
	}
	if _, err := git("checkout", "--quiet", "--detach", req.Commit); err != nil {
		return "", errors.New("не удалось извлечь ревизию проверки")
	}
	return tree, nil
}

func (s runtimeService) fetchRuntimeRevision(ctx context.Context, dir, tree string, req runtimeRequest, history string) error {
	ref := "refs/heads/" + strings.ToLower(req.Task)
	if _, err := runRuntimeGit(ctx, tree, dir, "fetch", "--quiet", history, "--no-tags", "--no-recurse-submodules", "--", s.Source, ref); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("источник службы не успел предоставить историю ветки %s: %w", ref, err)
		}
		return fmt.Errorf("источник службы не предоставил ветку %s, проверьте публикацию ревизии, доступ и предел размера", ref)
	}
	tip, err := runRuntimeGit(ctx, tree, dir, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return fmt.Errorf("не удалось прочитать вершину ветки после получения из источника: %w", err)
	}
	if strings.TrimSpace(string(tip)) != req.Commit {
		return errors.New("полный SHA назначения не совпал с вершиной ветки в источнике службы")
	}
	return nil
}

func (s runtimeService) ensureAuditHistory(ctx context.Context, dir, tree string, req runtimeRequest) error {
	anchors, err := reviewaudit.RuntimeAuditAnchors(tree, req.Task)
	if err != nil {
		return fmt.Errorf("источник службы не предоставил отчёт назначенной ревизии: %w", err)
	}
	shallow, err := runRuntimeGit(ctx, tree, dir, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(shallow)) != "true" {
		return nil
	}
	for _, anchor := range anchors {
		if _, err := runRuntimeGit(ctx, tree, dir, "merge-base", "--is-ancestor", anchor, req.Commit); err != nil {
			if err := s.fetchRuntimeRevision(ctx, dir, tree, req, "--unshallow"); err != nil {
				return fmt.Errorf("не удалось получить историю до базы аудита: %w", err)
			}
			break
		}
	}
	return nil
}

func (s runtimeService) prepareSourceGit(ctx context.Context, dir string) error {
	if !filepath.IsAbs(s.Source) {
		return nil
	}
	// This file applies to the local upload-pack subprocess too. A -c
	// option to the fetching Git would only apply to the client process.
	config := filepath.Join(dir, "source.gitconfig")
	if _, err := runRuntimeGit(ctx, dir, dir, "config", "--file", config, "safe.directory", s.Source); err != nil {
		return errors.New("не удалось настроить Git для защищённого зеркала службы")
	}
	return nil
}

func checkRuntimeTree(entries []byte) error {
	var size uint64
	for _, entry := range bytes.Split(entries, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		meta, _, _ := bytes.Cut(entry, []byte{'\t'})
		fields := bytes.Fields(meta)
		if len(fields) != 4 || string(fields[1]) != "blob" ||
			(string(fields[0]) != "100644" && string(fields[0]) != "100755") {
			return errors.New("независимая проверка требует дерево без ссылок и подмодулей")
		}
		n, err := strconv.ParseUint(string(fields[3]), 10, 64)
		if err != nil || n > maxRuntimeTreeBytes-size {
			return errors.New("дерево ревизии превышает 128 МиБ, нужен отдельный проверяющий")
		}
		size += n
	}
	return nil
}

func runRuntimeGit(ctx context.Context, work, home string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, runtimeSourceTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{
		"--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never",
		"-c", "protocol.file.allow=always", "-c", "protocol.https.allow=always",
	}, args...)...)
	cmd.Dir = work
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(home, "source.gitconfig"), "GIT_TERMINAL_PROMPT=0"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 3 * time.Second
	var out runtimeResponseBuffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return out.body.Bytes(), nil
}

func (s runtimeService) sign(ctx context.Context, data []byte) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-Y", "sign", "-f", s.signingKeyPath(), "-n", "devkit-style-001")
	cmd.Dir = s.State
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(data)
	sig, err := cmd.Output()
	if err != nil {
		return "", errors.New("не удалось подписать наблюдение ключом службы")
	}
	return string(sig), nil
}

func (s runtimeService) allowedSignerLine(ctx context.Context) (string, error) {
	info, err := os.Lstat(s.signingKeyPath())
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return "", errors.New("ключ должен принадлежать службе и иметь права 0600")
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-y", "-f", s.signingKeyPath())
	cmd.Dir = s.State
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	pub, err := cmd.Output()
	fields := strings.Fields(string(pub))
	if err != nil || len(fields) < 2 || fields[0] != "ssh-ed25519" {
		return "", errors.New("не удалось прочитать открытый ключ службы Ed25519")
	}
	return fmt.Sprintf("%s namespaces=\"devkit-style-001\" %s %s", s.Runner, fields[0], fields[1]), nil
}

func (s runtimeService) initKey(ctx context.Context) (string, error) {
	if _, err := os.Lstat(s.signingKeyPath()); !errors.Is(err, os.ErrNotExist) {
		return s.allowedSignerLine(ctx)
	}
	tmp, err := os.MkdirTemp(s.State, "key-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	key := filepath.Join(tmp, "key")
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
	cmd.Dir = tmp
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	if err := cmd.Run(); err != nil {
		return "", errors.New("не удалось создать ключ службы")
	}
	if err := os.Link(key, s.signingKeyPath()); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	return s.allowedSignerLine(ctx)
}

func (s runtimeService) serve(ctx context.Context) error {
	keyCheck, cancel := context.WithTimeout(ctx, 10*time.Second)
	_, err := s.allowedSignerLine(keyCheck)
	cancel()
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(s.State, "service.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("служба для этого каталога состояния уже запущена")
	}
	if err := s.removeInterruptedRuns(); err != nil {
		return fmt.Errorf("не удалось убрать прерванные прогоны: %w", err)
	}
	assignments, err := openRuntimeAssignments(s.State, s.MaxAssignments)
	if err != nil {
		return err
	}
	listener, activated, err := s.runtimeListener()
	if err != nil {
		return err
	}
	defer listener.Close()
	if !activated {
		mode := os.FileMode(0660)
		if s.RequesterUID != nil {
			mode = 0666 // Individual authorization is checked against the peer UID.
		}
		if err := os.Chmod(s.Socket, mode); err != nil {
			return err
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	active := make(chan struct{}, 2)
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if err := s.checkRuntimePeer(conn); err != nil {
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_ = json.NewEncoder(conn).Encode(runtimeResponse{Error: err.Error()})
			_ = conn.Close()
			continue
		}
		select {
		case active <- struct{}{}:
			workers.Go(func() {
				defer func() { <-active }()
				s.handle(ctx, conn, assignments)
			})
		default:
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_ = json.NewEncoder(conn).Encode(runtimeResponse{Error: "служба занята, повторите запрос"})
			_ = conn.Close()
		}
	}
}

// The service holds the state lock before removing marked trees from earlier runs.
func (s runtimeService) removeInterruptedRuns() error {
	state, err := os.OpenRoot(s.State)
	if err != nil {
		return err
	}
	defer state.Close()
	entries, err := fs.ReadDir(state.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		number, found := strings.CutPrefix(entry.Name(), runtimeRunPrefix)
		if !entry.IsDir() || !found {
			continue
		}
		if _, err := strconv.ParseUint(number, 10, 32); err != nil {
			continue
		}
		marker, err := state.Lstat(filepath.Join(entry.Name(), runtimeRunMarker))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !marker.Mode().IsRegular() || marker.Mode().Perm() != 0600 || marker.Size() != 0 ||
			marker.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			continue
		}
		if err := state.RemoveAll(entry.Name()); err != nil {
			return err
		}
	}
	return nil
}

func (s runtimeService) runtimeListener() (*net.UnixListener, bool, error) {
	if os.Getenv("LISTEN_PID") == "" && os.Getenv("LISTEN_FDS") == "" {
		listener, err := listenRuntimeSocket(s.Socket)
		return listener, false, err
	}
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return nil, false, errors.New("службе нужен один сокет от systemd")
	}
	file := os.NewFile(3, "review-listener")
	defer file.Close()
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, false, err
	}
	unix, ok := listener.(*net.UnixListener)
	if !ok || unix.Addr().String() != s.Socket {
		_ = listener.Close()
		return nil, false, errors.New("systemd передал другой сокет независимой проверки")
	}
	return unix, true, nil
}

// Called after acquiring the service's state lock. A stale socket must belong
// to this account and live in the already checked socket directory.
func listenRuntimeSocket(path string) (*net.UnixListener, error) {
	address := &net.UnixAddr{Name: path, Net: "unix"}
	listener, err := net.ListenUnix("unix", address)
	if !errors.Is(err, syscall.EADDRINUSE) {
		return listener, err
	}
	info, statErr := os.Lstat(path)
	if statErr != nil || info.Mode()&os.ModeSocket == 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, err
	}
	conn, dialErr := net.DialTimeout("unix", path, time.Second)
	if dialErr == nil {
		_ = conn.Close()
		return nil, err
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return nil, err
	}
	if removeErr := os.Remove(path); removeErr != nil {
		return nil, removeErr
	}
	return net.ListenUnix("unix", address)
}

func (s runtimeService) handle(ctx context.Context, conn *net.UnixConn, assignments *runtimeAssignments) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	body, err := readRuntimeRequest(conn)
	var req runtimeRequest
	if err == nil {
		err = decodeRuntimeJSON(body, &req)
	}
	var reply runtimeResponse
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, runtimeServiceTimeout)
		reply, err = s.observe(ctx, req, assignments)
		if expired := ctx.Err(); expired != nil {
			err = expired
		}
		cancel()
	}
	if err != nil {
		reply = runtimeResponse{Error: err.Error()}
	}
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	_ = json.NewEncoder(conn).Encode(reply)
}

func (s runtimeService) checkRuntimePeer(conn *net.UnixConn) error {
	if s.RequesterUID == nil {
		return nil
	}
	peer, err := runtimePeerUID(conn)
	if err != nil {
		return fmt.Errorf("ядро не подтвердило UID клиента независимой проверки: %w", err)
	}
	if peer != *s.RequesterUID && peer != 0 {
		return errors.New("нет права на независимую проверку этого проекта")
	}
	return nil
}

func runtimeProxy(socket string, input io.Reader, output io.Writer) error {
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return errors.New("нужен абсолютный путь к сокету службы")
	}
	body, err := readRuntimeRequest(input)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), runtimeServiceTimeout+10*time.Second)
	defer cancel()
	reply, err := requestRuntimeSocket(ctx, socket, body)
	if err != nil {
		return err
	}
	_, err = output.Write(reply)
	return err
}
