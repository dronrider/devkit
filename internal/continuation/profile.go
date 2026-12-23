package continuation

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/dronrider/devkit/internal/subtoml"
)

// Supports reads the optional continuation capability. The managed profile is
// independent of the model's harness profile.
func Supports(profiles string, source Source) (bool, error) {
	dir := profiles
	if source.Mode == "managed" {
		dir = filepath.Join(dir, "managed")
	}
	path := filepath.Join(dir, source.Adapter+".toml")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	doc, err := subtoml.Parse(path, string(data))
	if err != nil {
		return false, err
	}
	table := doc.Table("continuation")
	return table.Str("adapter") == source.Adapter && slices.Contains(table.Arr("modes"), source.Mode), nil
}
