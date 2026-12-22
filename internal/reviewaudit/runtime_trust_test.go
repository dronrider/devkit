package reviewaudit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadRuntimeOriginUsesOneLocalValue(t *testing.T) {
	root := t.TempDir()
	gitT(t, root, "init", "-q")
	included := filepath.Join(t.TempDir(), "gitconfig")
	write(t, included, "[remote \"origin\"]\nurl = https://example.invalid/included\n")
	gitT(t, root, "config", "--local", "include.path", included)
	if origin, err := ReadRuntimeOrigin(t.Context(), root, nil); origin != "" || !errors.Is(err, ErrRuntimeProjectNotConfigured) {
		t.Fatalf("origin из подключённой настройки: %q, %v", origin, err)
	}
	const first = "git@example.invalid:team/review.git"
	gitT(t, root, "config", "--local", "--add", "remote.origin.url", first)
	if origin, err := ReadRuntimeOrigin(t.Context(), root, nil); origin != first || err != nil {
		t.Fatalf("локальный origin: %q, %v", origin, err)
	}
	gitT(t, root, "config", "--local", "--add", "remote.origin.url", "https://example.invalid/second")
	if origin, err := ReadRuntimeOrigin(t.Context(), root, nil); origin != "" || !errors.Is(err, ErrInvalidRuntimeOrigin) {
		t.Fatalf("несколько локальных origin: %q, %v", origin, err)
	}
}

func TestManagedRuntimeTrustUsesReleaseOrigin(t *testing.T) {
	source, releaseKey, run, _ := nameRuntimeFixture(t)
	_, otherKey, _, _ := nameRuntimeFixture(t)
	root := source.root
	release := t.TempDir()
	gitT(t, release, "init", "-q")
	const releaseOrigin = "git@example.invalid:team/review.git"
	const otherOrigin = "git@example.invalid:personal/review.git"
	gitT(t, release, "remote", "add", "origin", releaseOrigin)
	gitT(t, root, "remote", "add", "origin", otherOrigin)

	system := t.TempDir()
	dir := filepath.Join(system, managedTrustDir)
	releaseList := filepath.Join(dir, digest(releaseOrigin)+".allowed_signers")
	otherList := filepath.Join(dir, digest(otherOrigin)+".allowed_signers")
	writeNameRuntimeAllowed(t, releaseList, releaseKey)
	writeNameRuntimeAllowed(t, otherList, otherKey)
	t.Setenv(nameRuntimeSigners, otherList)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "remote.origin.url")
	t.Setenv("GIT_CONFIG_VALUE_0", otherOrigin)
	owner := uint32(os.Getuid())

	trust, err := managedRuntimeTrust(system, owner, release)
	if err != nil || !trust.managed || trust.allowed != releaseList {
		t.Fatalf("доверие выпуска: %+v, %v", trust, err)
	}
	source.runtimeTrust = &trust
	if err := source.checkRuntimeSignature(signNameRuntimeRecord(t, releaseKey, run)); err != nil {
		t.Fatalf("квитанция проекта выпуска: %v", err)
	}
	if err := source.checkRuntimeSignature(signNameRuntimeRecord(t, otherKey, run)); err == nil {
		t.Fatal("принят подписант другого проекта")
	}

	if err := os.Remove(releaseList); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, digest(releaseOrigin)+".managed"), "managed\n")
	if _, err := managedRuntimeTrust(system, owner, release); err == nil || !strings.Contains(err.Error(), "проект не подключён") {
		t.Fatalf("утрата системного доверия: %v", err)
	}
	if err := os.Symlink(otherList, releaseList); err != nil {
		t.Fatal(err)
	}
	if _, err := managedRuntimeTrust(system, owner, release); err == nil {
		t.Fatal("принята ссылка на доверие другого проекта")
	}
}

func TestManagedRuntimeTrustLeavesOtherProjectsOnExistingPolicy(t *testing.T) {
	release := t.TempDir()
	gitT(t, release, "init", "-q")
	gitT(t, release, "remote", "add", "origin", "https://example.invalid/legacy")
	system := t.TempDir()
	const configured = "https://example.invalid/managed"
	dir := filepath.Join(system, managedTrustDir)
	write(t, filepath.Join(dir, digest(configured)+".allowed_signers"), "fixture")
	trust, err := managedRuntimeTrust(system, uint32(os.Getuid()), release)
	if err != nil || trust.managed {
		t.Fatalf("другой проект лишился прежней политики: %+v, %v", trust, err)
	}
	write(t, filepath.Join(dir, digest("https://example.invalid/legacy")+".json"), "{}")
	if _, err := managedRuntimeTrust(system, uint32(os.Getuid()), release); err == nil {
		t.Fatal("частичный системный профиль допустил прежнюю политику")
	}
}

func TestManagedRuntimeTrustRejectsWritableFilesAndDirectories(t *testing.T) {
	const origin = "git@example.invalid:team/review.git"
	root := t.TempDir()
	gitT(t, root, "init", "-q")
	gitT(t, root, "remote", "add", "origin", origin)
	system := t.TempDir()
	dir := filepath.Join(system, managedTrustDir)
	list := filepath.Join(dir, digest(origin)+".allowed_signers")
	write(t, list, "fixture")
	owner := uint32(os.Getuid())
	for _, path := range []string{dir, list} {
		if err := os.Chmod(path, 0777); err != nil {
			t.Fatal(err)
		}
		if _, err := managedRuntimeTrust(system, owner, root); err == nil {
			t.Fatalf("принят доступный на запись путь %s", path)
		}
		if err := os.Chmod(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
}
