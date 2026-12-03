package chat

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteJSONPreservesPreviousValueOnEncodingFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := WriteJSON(path, "принят"); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, make(chan string)); err == nil {
		t.Fatal("ожидалась ошибка кодирования")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "\"принят\"\n" {
		t.Fatalf("прежняя запись потеряна: %s, %v", got, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("временный файл остался: %v, %v", files, err)
	}
}
