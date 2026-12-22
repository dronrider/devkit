package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

type localRuntimeRepair struct {
	settings string
	owner    uint32
}

type localRuntimeCandidate struct {
	service runtimeService
	profile reviewaudit.RuntimeClient
	path    string
	allowed string
	pin     []byte
}

// The elevated command takes only a project ID. It never reads the caller's
// checkout, environment-based trust or a user-supplied service configuration.
func runtimeRepairCLI(args []string) bool {
	if len(args) == 0 || args[0] != "attest-repair-local" {
		return false
	}
	if len(args) == 2 && helpRequested(args) {
		fmt.Print(usageText)
		return true
	}
	needArgs(args[1:], 2, 2, "attest-repair-local --plan <checkout> | --apply <project> | --probe <project>")
	etc, err := filepath.EvalSymlinks("/etc")
	if err != nil {
		fail(err)
	}
	repair := localRuntimeRepair{settings: filepath.Join(etc, "devkit"), owner: 0}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	switch args[1] {
	case "--plan":
		project, err := runtimeRepairProject(ctx, args[2])
		if err != nil {
			fail(err)
		}
		if project == "" {
			return true
		}
		candidate, err := repair.candidate(project, uint32(os.Geteuid()))
		if err != nil {
			fail(err)
		}
		if candidate != nil {
			if err := checkRuntimeRepairService(ctx, candidate.service); err != nil {
				fail(err)
			}
			if os.Geteuid() != 0 {
				if err := candidate.verifyProbe(); err != nil {
					fail(err)
				}
			}
			fmt.Println(project)
		}
	case "--apply":
		message, err := repair.applyAsAdministrator(ctx, args[2])
		if err != nil {
			fail(err)
		}
		if message != "" {
			fmt.Println(message)
		}
	case "--probe":
		candidate, err := repair.candidate(args[2], uint32(os.Geteuid()))
		if err != nil {
			fail(err)
		}
		if candidate == nil || os.Geteuid() == 0 {
			fail(errors.New("для пробы нужен прежний клиент и отсутствующий открытый профиль local"))
		}
		if err := checkRuntimeRepairService(ctx, candidate.service); err != nil {
			fail(err)
		}
		if err := candidate.verifyProbe(); err != nil {
			fail(err)
		}
	default:
		fail(errors.New("для восстановления укажите --plan, --apply или --probe"))
	}
	return true
}

func runtimeRepairProject(ctx context.Context, checkout string) (string, error) {
	if !filepath.IsAbs(checkout) {
		return "", errors.New("для восстановления укажите абсолютный путь к клону")
	}
	out, err := setupRuntimeCommand(ctx, "/usr/bin/git", "-C", checkout, "config", "--local", "--no-includes", "--null", "--get-all", "remote.origin.url")
	if err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == 1 {
			return "", nil
		}
		return "", errors.New("для восстановления нужен настроенный origin проекта")
	}
	origin := strings.TrimSuffix(string(out), "\x00")
	if origin == "" || strings.TrimSpace(origin) != origin || strings.ContainsAny(origin, "\x00\r\n") {
		return "", errors.New("для восстановления укажите один URL origin проекта")
	}
	return reviewaudit.RuntimeProjectID(origin), nil
}

func (r localRuntimeRepair) profileDirectory() string {
	return filepath.Join(r.settings, "style-runtime")
}

func validRuntimeRepairProject(project string) bool {
	return len(project) == 64 && strings.Trim(project, "0123456789abcdef") == ""
}

func localRuntimeSetupService(project string) runtimeService {
	service := runtimeService{Runner: "devkit-rt-" + project[:16]}
	setupRuntimeServicePaths(&service, project)
	return service
}

func checkInstalledRuntimeActivity(root string) error {
	profile, err := reviewaudit.ManagedRuntimeClient(root)
	if err != nil || profile == nil || profile.Mode != "local" || !validRuntimeRepairProject(profile.Project) {
		// The status command owns diagnosis of unreadable and missing profiles.
		return nil
	}
	service := localRuntimeSetupService(profile.Project)
	if service.Runner != profile.Runner || service.Socket != profile.Socket {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return checkRuntimeRepairService(ctx, service)
}

func (r localRuntimeRepair) candidate(project string, requester uint32) (*localRuntimeCandidate, error) {
	if !validRuntimeRepairProject(project) {
		return nil, errors.New("некорректный идентификатор проекта для восстановления")
	}
	profileDir := r.profileDirectory()
	path := filepath.Join(profileDir, project+".json")
	for _, file := range []string{path, filepath.Join(profileDir, project+".known_hosts")} {
		if _, err := os.Lstat(file); err == nil {
			return nil, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	config := filepath.Join(r.settings, "style-services", project+".json")
	marker := filepath.Join(profileDir, project+".managed")
	allowed := filepath.Join(profileDir, project+".allowed_signers")
	for _, file := range []string{config, marker, allowed} {
		if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
	}
	configBody, err := r.readProtected(config)
	if err != nil {
		return nil, err
	}
	var s runtimeService
	if err := decodeRuntimeJSON(configBody, &s); err != nil {
		return nil, errors.New("повреждена системная настройка службы local, обратитесь к владельцу")
	}
	expected := localRuntimeSetupService(project)
	if s.project() != project || s.Runner != expected.Runner || s.Socket != expected.Socket || s.State != expected.State ||
		s.RequesterUID == nil || *s.RequesterUID == 0 {
		return nil, errors.New("системная настройка службы local отличается от установленных параметров")
	}
	if requester != 0 && requester != *s.RequesterUID {
		return nil, errors.New("восстановление local доступно прежнему клиенту службы, обратитесь к владельцу")
	}
	managed, err := r.readProtected(marker)
	if err != nil {
		return nil, err
	}
	if string(managed) != "managed\n" {
		return nil, errors.New("метка системного профиля отличается, обратитесь к владельцу")
	}
	pin, err := r.readProtected(allowed)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(string(pin))
	if len(fields) != 4 || fields[0] != expected.Runner || fields[1] != `namespaces="devkit-style-001"` ||
		fields[2] != "ssh-ed25519" || string(pin) != strings.Join(fields, " ")+"\n" {
		return nil, errors.New("закреплённое доверие local отличается от начальной настройки, обратитесь к владельцу")
	}
	profile := reviewaudit.RuntimeClient{Mode: "local", Runner: s.Runner, Socket: s.Socket, Project: project}
	return &localRuntimeCandidate{service: s, profile: profile, path: path, allowed: allowed, pin: pin}, nil
}

func (r localRuntimeRepair) readProtected(path string) ([]byte, error) {
	if err := protectedRuntimePath(path, false); err != nil {
		return nil, fmt.Errorf("системное восстановление: %w", err)
	}
	for entry := path; ; entry = filepath.Dir(entry) {
		info, err := os.Lstat(entry)
		if err != nil {
			return nil, err
		}
		uid := info.Sys().(*syscall.Stat_t).Uid
		if (entry == path && uid != r.owner) || (uid != 0 && uid != r.owner) {
			return nil, errors.New("системная настройка восстановления должна принадлежать администратору")
		}
		if entry == filepath.Dir(entry) {
			break
		}
	}
	return readRuntimeBundle(path)
}

func (c localRuntimeCandidate) verifyProbe() error {
	packet, binding, err := runtimeProbeExchange(c.profile, "")
	if err != nil {
		return fmt.Errorf("проба прежнего клиента local: %w", err)
	}
	if err := reviewaudit.VerifyRuntimeProbeWithSigners(c.allowed, c.profile.Runner, packet, binding); err != nil {
		return fmt.Errorf("проба не подтвердила закреплённый ключ, обратитесь к владельцу: %w", err)
	}
	return nil
}

func (r localRuntimeRepair) applyAsAdministrator(ctx context.Context, project string) (string, error) {
	if os.Geteuid() != 0 {
		return "", errors.New("для записи открытого профиля нужны права администратора")
	}
	binary, err := os.Executable()
	if err != nil {
		return "", err
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil || protectedRuntimePath(binary, false) != nil {
		return "", errors.New("для восстановления используйте релизный agentctl из каталога администратора")
	}
	var requester uint32
	if value := os.Getenv("SUDO_UID"); value != "" {
		uid, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return "", errors.New("sudo не подтвердил UID прежнего клиента")
		}
		requester = uint32(uid)
	}
	return r.apply(project, requester, func(c localRuntimeCandidate) error {
		uid := strconv.FormatUint(uint64(*c.service.RequesterUID), 10)
		account, err := user.LookupId(uid)
		if err != nil || account.Uid != uid || !servicePrincipal.MatchString(account.Username) {
			return errors.New("учётная запись прежнего клиента local недоступна")
		}
		_, err = setupRuntimeAs(ctx, account.Username, binary, "attest-repair-local", "--probe", project)
		return err
	})
}

func (r localRuntimeRepair) apply(project string, requester uint32, probe func(localRuntimeCandidate) error) (string, error) {
	if candidate, err := r.candidate(project, requester); err != nil || candidate == nil {
		return "", err
	}
	// The regular installer uses the same directory lock. Recheck after taking
	// it and publish with an exclusive link, even if a file appears concurrently.
	lock, err := os.Open(r.profileDirectory())
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", fmt.Errorf("другая установка профиля ещё выполняется: %w", err)
	}
	c, err := r.candidate(project, requester)
	if err != nil || c == nil {
		return "", err
	}
	if err := probe(*c); err != nil {
		return "", err
	}
	current, err := r.candidate(project, requester)
	if err != nil || current == nil {
		return "", err
	}
	if !bytes.Equal(current.pin, c.pin) || current.profile != c.profile {
		return "", errors.New("системное доверие изменилось во время пробы, обратитесь к владельцу")
	}
	body, err := json.Marshal(c.profile)
	if err != nil {
		return "", err
	}
	if err := writeRuntimeSetupFile(c.path, append(body, '\n')); err != nil {
		return "", err
	}
	return fmt.Sprintf("независимая проверка local: восстановлен профиль %s после подписанной пробы", project), nil
}
