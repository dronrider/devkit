package reviewaudit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const managedTrustDir = "devkit/style-runtime"

var ErrRuntimeProjectNotConfigured = errors.New("проект не подключён к независимой проверке")
var ErrInvalidRuntimeOrigin = errors.New("укажите один URL origin проекта")

type runtimeTrust struct {
	allowed string
	project string
	managed bool
}

func RuntimeProjectID(origin string) string { return digest(origin) }

func loadRuntimeTrust(authority, candidate string) (runtimeTrust, error) {
	trust, err := managedRuntimeTrust("/etc", 0, authority)
	if err != nil || trust.managed {
		return trust, err
	}
	trust.allowed, err = nameRuntimeAllowedSigners(candidate)
	return trust, err
}

func managedRuntimeTrust(system string, owner uint32, checkout string) (runtimeTrust, error) {
	fail := func(err error) (runtimeTrust, error) {
		return runtimeTrust{}, fmt.Errorf("proof.runtime: системное доверие проверки: %w", err)
	}
	base, err := os.OpenRoot(system)
	if err != nil {
		return fail(err)
	}
	defer base.Close()
	parent, err := base.Lstat("devkit")
	if errors.Is(err, os.ErrNotExist) {
		return runtimeTrust{}, nil
	}
	if err != nil {
		return fail(err)
	}
	if !parent.IsDir() || !hasProtectedRuntimeOwnership(parent, owner) {
		return fail(fmt.Errorf("каталог devkit должен принадлежать администратору и быть закрыт для записи остальными"))
	}
	info, err := base.Lstat(managedTrustDir)
	if errors.Is(err, os.ErrNotExist) {
		return runtimeTrust{}, nil
	}
	if err != nil {
		return fail(err)
	}
	if !info.IsDir() || !hasProtectedRuntimeOwnership(info, owner) {
		return fail(fmt.Errorf("каталог %s должен принадлежать администратору и быть закрыт для записи остальными", managedTrustDir))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	origin, err := ReadRuntimeOrigin(ctx, checkout, nil)
	cancel()
	if errors.Is(err, ErrRuntimeProjectNotConfigured) {
		return runtimeTrust{}, nil
	}
	if errors.Is(err, ErrInvalidRuntimeOrigin) {
		return fail(errors.New("в чекауте выпуска укажите один URL origin проекта"))
	}
	if err != nil {
		return fail(errors.New("в чекауте выпуска нужен настроенный origin проекта"))
	}
	project := RuntimeProjectID(origin)
	name := filepath.Join(managedTrustDir, project+".allowed_signers")
	info, err = base.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		// A retired or partially installed managed profile must fail closed.
		// A different project may still use the established external policy.
		for _, suffix := range []string{".managed", ".json", ".known_hosts"} {
			_, markerErr := base.Lstat(filepath.Join(managedTrustDir, project+suffix))
			if markerErr == nil {
				return fail(fmt.Errorf("%w, владелец выпуска устанавливает %s", ErrRuntimeProjectNotConfigured, filepath.Join(system, name)))
			}
			if !errors.Is(markerErr, os.ErrNotExist) {
				return fail(markerErr)
			}
		}
		return runtimeTrust{}, nil
	}
	if err != nil {
		return fail(err)
	}
	if !info.Mode().IsRegular() || !hasProtectedRuntimeOwnership(info, owner) || info.Size() == 0 {
		return fail(fmt.Errorf("нужен непустой обычный файл %s, доступный для записи только администратору", name))
	}
	return runtimeTrust{allowed: filepath.Join(system, name), project: project, managed: true}, nil
}

func hasProtectedRuntimeOwnership(info os.FileInfo, owner uint32) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == owner && info.Mode().Perm()&0022 == 0
}

// ReadRuntimeOrigin reads one local origin with includes disabled. The default
// command ignores Git environment overrides. The installer supplies a command
// that reads the checkout as the developer who owns it.
func ReadRuntimeOrigin(ctx context.Context, checkout string, runAs func(context.Context, string, ...string) ([]byte, error)) (string, error) {
	if runAs == nil {
		runAs = func(ctx context.Context, binary string, args ...string) ([]byte, error) {
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = checkout
			cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
			return cmd.Output()
		}
	}
	out, err := runAs(ctx, "/usr/bin/git", "-C", checkout, "config", "--local", "--no-includes", "--null", "--get-all", "remote.origin.url")
	if err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == 1 {
			return "", ErrRuntimeProjectNotConfigured
		}
		return "", err
	}
	origin, terminated := strings.CutSuffix(string(out), "\x00")
	if !terminated || origin == "" || strings.TrimSpace(origin) != origin || strings.ContainsAny(origin, "\x00\r\n") {
		return "", ErrInvalidRuntimeOrigin
	}
	return origin, nil
}
