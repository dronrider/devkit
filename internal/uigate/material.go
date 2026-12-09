package uigate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
)

// ReadMaterial fingerprints ordinary Git blobs and the same paths in the
// current worktree. Paths are relative to the project, including in a subdir.
func ReadMaterial(root string, material Material) (Files, error) {
	if err := material.validate(); err != nil {
		return Files{}, err
	}
	limit, err := gitrun.Timeout()
	if err != nil {
		return Files{}, err
	}
	resolved, err := gitrun.RunRaw(root, []string{"--no-replace-objects", "rev-parse", "--verify", material.Commit + "^{commit}"}, limit)
	if err != nil {
		return Files{}, fmt.Errorf("Git-коммит %s недоступен: %w", material.Commit, err)
	}

	if strings.TrimSpace(resolved) != material.Commit {
		return Files{}, fmt.Errorf("%s не является полным хешем коммита", material.Commit)
	}

	files := slices.Clone(material.Files)
	slices.Sort(files)
	blobs, err := materialBlobs(root, material.Commit, files, limit)
	if err != nil {
		return Files{}, err
	}
	committed := make([]filePrint, 0, len(files))
	rawWorktree := make([]filePrint, 0, len(files))
	worktree := make([]filePrint, 0, len(files))
	dir, err := os.OpenRoot(root)
	if err != nil {
		return Files{}, err
	}
	defer dir.Close()
	for _, name := range files {
		blob := blobs[name]
		content, err := gitrun.RunRaw(root, []string{"--no-replace-objects", "cat-file", "blob", blob}, limit)
		if err != nil {
			return Files{}, fmt.Errorf("выбранный файл %q в Git недоступен: %w", name, err)
		}
		current, err := worktreeFile(dir, name)
		if err != nil {
			return Files{}, fmt.Errorf("выбранный файл %q в рабочем дереве недоступен: %w", name, err)
		}
		stored := filePrint{name, fileSHA([]byte(content))}
		raw := filePrint{name, fileSHA(current)}
		effective := raw
		if raw != stored {
			same, err := checkoutLineEndings(root, name, []byte(content), current, limit)
			if err != nil {
				return Files{}, err
			}
			if same {
				effective = stored
			}
		}
		committed = append(committed, stored)
		rawWorktree = append(rawWorktree, raw)
		worktree = append(worktree, effective)
	}
	return Files{
		Committed: digest("mat1-", committed), Worktree: digest("mat1-", worktree),
		rawWorktree: digest("mat1-", rawWorktree),
	}, nil
}

// readMaterialAt compares bytes for selected files in two immutable trees.
func readMaterialAt(root string, material Material, at string) (Files, error) {
	if err := material.validate(); err != nil {
		return Files{}, err
	}
	limit, err := gitrun.Timeout()
	if err != nil {
		return Files{}, err
	}
	resolved, err := gitrun.RunRaw(root, []string{"--no-replace-objects", "rev-parse", "--verify", material.Commit + "^{commit}"}, limit)
	if err != nil || strings.TrimSpace(resolved) != material.Commit {
		return Files{}, fmt.Errorf("Git-коммит %s недоступен", material.Commit)
	}
	names := slices.Clone(material.Files)
	slices.Sort(names)
	committed, err := materialBlobs(root, material.Commit, names, limit)
	if err != nil {
		return Files{}, err
	}
	current, err := materialBlobs(root, at, names, limit)
	if err != nil {
		return Files{}, err
	}
	var expected, actual []filePrint
	for _, name := range names {
		content, err := gitrun.RunRaw(root, []string{"--no-replace-objects", "cat-file", "blob", committed[name]}, limit)
		if err != nil {
			return Files{}, err
		}
		effective := content
		if current[name] != committed[name] {
			effective, err = gitrun.RunRaw(root, []string{"--no-replace-objects", "cat-file", "blob", current[name]}, limit)
			if err != nil {
				return Files{}, err
			}
		}
		expected = append(expected, filePrint{name, fileSHA([]byte(content))})
		actual = append(actual, filePrint{name, fileSHA([]byte(effective))})
	}
	return Files{Committed: digest("mat1-", expected), Worktree: digest("mat1-", actual)}, nil
}

func materialBlobs(root, ref string, names []string, limit time.Duration) (map[string]string, error) {
	args := append([]string{"--no-replace-objects", "--literal-pathspecs", "ls-tree", "-rz", ref, "--"}, names...)
	tree, err := gitrun.RunRaw(root, args, limit)
	if err != nil {
		return nil, fmt.Errorf("состав комплекта в Git недоступен: %w", err)
	}
	blobs := make(map[string]string, len(names))
	for row := range strings.SplitSeq(tree, "\x00") {
		entry, name, found := strings.Cut(row, "\t")
		if found {
			fields := strings.Fields(entry)
			if len(fields) == 3 && (fields[0] == "100644" || fields[0] == "100755") && fields[1] == "blob" {
				blobs[name] = fields[2]
			}
		}
	}
	for _, name := range names {
		if blobs[name] == "" {
			return nil, fmt.Errorf("выбранный путь %q отсутствует в Git-коммите %s или не является обычным файлом", name, ref)
		}
	}
	return blobs, nil
}

type filePrint struct {
	Path string
	SHA  string
}

func fileSHA(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// checkoutLineEndings allows a uniform Git LF-to-CRLF checkout. It never
// runs a clean filter over the material being checked.
func checkoutLineEndings(root, name string, stored, current []byte, limit time.Duration) (bool, error) {
	if bytes.ContainsAny(stored, "\x00\r") ||
		!bytes.Equal(bytes.ReplaceAll(stored, []byte("\n"), []byte("\r\n")), current) {
		return false, nil
	}
	attrs, err := gitrun.RunRaw(root, []string{"check-attr", "-z", "filter", "text", "eol", "--", name}, limit)
	if err != nil {
		return false, err
	}
	parts := strings.Split(attrs, "\x00")
	if len(parts) != 10 || parts[0] != name || parts[1] != "filter" ||
		parts[3] != name || parts[4] != "text" || parts[6] != name || parts[7] != "eol" {
		return false, fmt.Errorf("Git не вернул атрибуты выбранного файла %q", name)
	}
	if (parts[2] != "unspecified" && parts[2] != "unset") || parts[5] == "unset" {
		return false, nil
	}
	switch parts[8] {
	case "crlf":
		return true, nil
	case "lf":
		return false, nil
	}
	auto, _ := gitrun.Run(root, []string{"config", "--get", "core.autocrlf"}, limit)
	if strings.EqualFold(auto, "true") || strings.EqualFold(auto, "yes") || auto == "1" || strings.EqualFold(auto, "on") {
		return true, nil
	}
	eol, _ := gitrun.Run(root, []string{"config", "--get", "core.eol"}, limit)
	return auto != "input" && eol == "crlf" && (parts[5] == "set" || parts[5] == "auto"), nil
}

// ConfirmWorktree rechecks exact disk bytes without running Git under the
// board lock. A concurrent rewrite requires a new read outside the lock.
func (f Files) ConfirmWorktree(root string, material Material) error {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	names := slices.Clone(material.Files)
	slices.Sort(names)
	files := make([]filePrint, 0, len(names))
	for _, name := range names {
		content, err := worktreeFile(dir, name)
		if err != nil {
			return fmt.Errorf("выбранный файл %q в рабочем дереве недоступен: %w", name, err)
		}
		files = append(files, filePrint{name, fileSHA(content)})
	}
	if digest("mat1-", files) != f.rawWorktree {
		return fmt.Errorf("выбранные файлы изменились во время проверки. Повторите команду")
	}
	return nil
}

func worktreeFile(dir *os.Root, name string) ([]byte, error) {
	components := strings.Split(name, "/")
	for i := range components {
		p := filepath.Join(components[:i+1]...)
		info, err := dir.Lstat(p)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("символическая ссылка %q", p)
		}
		if i == len(components)-1 && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%q не является обычным файлом", p)
		}
	}
	file, err := dir.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}
