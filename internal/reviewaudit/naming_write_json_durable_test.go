package reviewaudit

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNameDurableJSONFileContent(t *testing.T) {
	const syncFile = `	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
`
	const closeFile = `	if err = f.Close(); err != nil {
		return err
	}
`
	const renameFile = `	if err = os.Rename(f.Name(), p); err != nil {
		return err
	}
`
	const directPath = `	return filepath.Join(root, "ship-attempt.json"), nil
`
	const gitPath = `	p, err := git(root, "rev-parse", "--git-path", "devkit/ship-attempt.json")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return p, nil
`
	const fixture = `package sample

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/gitrun"
)

type deployAttempt struct {
	ID string
}

type unrelated struct{}

func attemptPath(root string) (string, error) {
` + directPath + `}

func git(root string, args ...string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	return gitrun.Run(root, args, limit)
}

func saveAttempt(root string, a deployAttempt) error {
	p, err := attemptPath(root)
	if err != nil {
		return err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "ship-attempt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
` + syncFile + closeFile + renameFile + `	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
`
	const wire = `{
 "check":"writes","result":"checked",
 "object_comparison":{"expected":["Attempt"],"actual":"a","actual_at":"@data, err := json.Marshal",
  "proof":{"expression":"json.Marshal(a)","words":[
   {"word":"Attempt","role":"object","fact":{"location":"@data, err := json.Marshal",
    "quote":"json.Marshal(a)","value":"a","text":"Сериализуется запись deployAttempt."}}]}},
 "write_evidence":{"word":"Attempt","target":"p","value":"data","write_at":"@if err = os.Rename",
  "file":{"path":"p","role":"content","payload_at":"@func saveAttempt","temporary_at":"@f, err := os.CreateTemp",
          "encode_at":"@data, err := json.Marshal"}}
}`
	for _, tc := range []struct {
		name, old, replacement, want string
	}{
		{name: "durable_save_attempt"},
		{"wrong_write_receiver", "= f.Write(data)", "= os.Stderr.Write(data)", "те же байты"},
		{"wrong_write_payload", "= f.Write(data)", "= f.Write([]byte(p))", "те же байты"},
		{"reassigned_payload", "defer os.Remove(f.Name())", "data = nil\n defer os.Remove(f.Name())", "прямая запись"},
		{"ignored_write_error", "f.Write(data); err != nil", "f.Write(data); err == nil", "те же байты"},
		{"ignored_marshal_error", "data, err := json.Marshal(a)\n\tif err != nil", "data, err := json.Marshal(a)\n\tif err == nil", "проверкой ошибки"},
		{"wrong_cleanup_receiver", "defer os.Remove(f.Name())", "defer os.Remove(os.Stderr.Name())", "отложенным удалением"},
		{"wrong_file_sync", "err = f.Sync()", "err = os.Stderr.Sync()", "того же временного файла"},
		{"wrong_file_close", "err = f.Close()", "err = os.Stderr.Close()", "того же временного файла"},
		{"ignored_file_sync_error", "f.Sync(); err != nil", "f.Sync(); err == nil", "того же временного файла"},
		{"wrong_temp_directory", "f, err := os.CreateTemp(dir,", "f, err := os.CreateTemp(root,", "в том же каталоге"},
		{"wrong_rename_source", "os.Rename(f.Name(), p)", "os.Rename(os.Stderr.Name(), p)", "исходный путь"},
		{"wrong_rename_path", "os.Rename(f.Name(), p)", "os.Rename(f.Name(), root)", "исходный путь"},
		{"ignored_rename_error", "os.Rename(f.Name(), p); err != nil", "os.Rename(f.Name(), p); err == nil", "исходный путь"},
		{"wrong_directory_open", "os.Open(dir)", "os.Open(root)", "тот же каталог"},
		{"wrong_directory_sync", "return d.Sync()", "return f.Sync()", "тот же каталог"},
		{"ignored_open_error", "d, err := os.Open(dir)\n\tif err != nil", "d, err := os.Open(dir)\n\tif err == nil", "тот же каталог"},
		{"unrelated_content_type", "a deployAttempt", "a unrelated", "стандартной сериализацией"},
		{"ignored_payload_fields", "ID string", "ID string `json:\"-\"`", "стандартной сериализацией"},
		{"invalid_json_tag", "ID string", "ID string `json:\"\u2603\"`\n Shadow struct{} `json:\"ID\"`", "стандартной сериализацией"},
		{"included_channel", "ID string", "ID string\nNever chan int", "стандартной сериализацией"},
		{"nonfinite_float", "ID string", "ID string\nRatio float64", "стандартной сериализацией"},
		{"excluded_channel", "ID string", "ID string\nNever chan int `json:\"-\"`", ""},
		{"unexported_channel", "ID string", "ID string\nnever chan int", ""},
		{"included_string_slice", "ID string", "ID string\nTasks []string", ""},
		{"wrong_path_helper_root", "filepath.Join(root, \"ship-attempt.json\")", "filepath.Join(os.TempDir(), \"ship-attempt.json\")", "исходного корня"},
		{"wrong_path_helper_file", "ship-attempt.json", "unrelated.json", "исходного корня"},
		{"path_helper_traversal", "ship-attempt.json", "../ship-attempt.json", "исходного корня"},
		{"renamed_before_sync", syncFile + closeFile + renameFile, renameFile + syncFile + closeFile, "того же временного файла"},
		{"omitted_directory_sync", "return d.Sync()", "return nil", "тот же каталог"},
		{"missing_file_sync", "f.Sync()", "f.Chmod(0600)", "того же временного файла"},
		{"unverified_path_helper", "func saveAttempt(root string, a deployAttempt) error {\n\tp, err := attemptPath(root)", "func saveAttempt(root string, a deployAttempt) error {\n\tp, err := filepath.Abs(root)", "исходного корня"},
		{"invalid_write_close_receiver", "f.Close()\n\t\treturn err", "os.Stderr.Close()\n\t\treturn err", "те же байты"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixture
			if tc.old != "" {
				if !strings.Contains(code, tc.old) {
					t.Fatalf("cannot find %q in fixture", tc.old)
				}
				code = strings.Replace(code, tc.old, tc.replacement, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			e := namingWire(t, wire, at)
			assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), tc.want)
		})
	}

	t.Run("custom_marshaler_other_file", func(t *testing.T) {
		source, at := nameCurrentProofFixture(t, fixture)
		write(t, filepath.Join(source.root, "marshal.go"), `package sample

type attemptAlias = deployAttempt

func (a attemptAlias) MarshalJSON() ([]byte, error) {
	return []byte("null"), nil
}
`)
		source.names["marshal.go"] = true
		e := namingWire(t, wire, at)
		assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), "стандартной сериализацией")
	})

	for _, tc := range []struct {
		name, old, replacement, want string
	}{
		{name: "git_path"},
		{"git_ignores_root", "git(root, \"rev-parse\"", "git(os.TempDir(), \"rev-parse\"", "исходного корня"},
		{"git_wrapper_ignores_root", "gitrun.Run(root, args, limit)", "gitrun.Run(os.TempDir(), args, limit)", "исходного корня"},
		{"git_bypasses_wrapper", "git(root, \"rev-parse\", \"--git-path\", \"devkit/ship-attempt.json\")", "filepath.Join(os.TempDir(), \"unrelated.json\"), (error)(nil)", "исходного корня"},
		{"git_returns_other_path", "return p, nil", "return root, nil", "исходного корня"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(fixture, directPath, gitPath, 1)
			if tc.old != "" {
				if !strings.Contains(code, tc.old) {
					t.Fatalf("cannot find %q in fixture", tc.old)
				}
				code = strings.Replace(code, tc.old, tc.replacement, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			e := namingWire(t, wire, at)
			assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), tc.want)
		})
	}
}
