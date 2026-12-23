package continuation

import (
	"errors"
	"fmt"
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
	if !doc.Has("continuation") {
		return false, nil
	}
	table := doc.Table("continuation")
	adapter := table.Str("adapter")
	if adapter != source.Adapter {
		return false, fmt.Errorf("профиль %s: [continuation] adapter = %q, ожидается %q", source.Adapter, adapter, source.Adapter)
	}
	modes := table.Arr("modes")
	if len(modes) == 0 {
		return false, fmt.Errorf("профиль %s: [continuation] modes требуется непустой список", source.Adapter)
	}
	for _, mode := range modes {
		if mode != "standalone" && mode != "managed" {
			return false, fmt.Errorf("профиль %s: [continuation] modes содержит неизвестный режим %q", source.Adapter, mode)
		}
	}
	return slices.Contains(modes, source.Mode), nil
}
