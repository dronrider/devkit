package reviewaudit

import (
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
	const fixture = `package sample

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type deployAttempt struct {
	ID string
}

type unrelated struct{}

func attemptPath(root string) (string, error) {
	return filepath.Join(root, "ship-attempt.json"), nil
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
		{"unrelated_content_type", "a deployAttempt", "a unrelated", "тип и путь назначения"},
		{"renamed_before_sync", syncFile + closeFile + renameFile, renameFile + syncFile + closeFile, "того же временного файла"},
		{"omitted_directory_sync", "return d.Sync()", "return nil", "тот же каталог"},
		{"missing_file_sync", "f.Sync()", "f.Chmod(0600)", "того же временного файла"},
		{"unverified_path_helper", "func saveAttempt(root string, a deployAttempt) error {\n\tp, err := attemptPath(root)", "func saveAttempt(root string, a deployAttempt) error {\n\tp, err := filepath.Abs(root)", "тип и путь назначения"},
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
}
