package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
)

const (
	pluginsDirName = "plugins"
	stateFileName  = "state.json"
	configFileName = "config.json"
	dataSubdirName = "data"
)

type persistedState struct {
	Enabled map[string]bool `json:"enabled"`
}

type pluginStorage struct {
	root string // <DataDir>/plugins
}

func newPluginStorage(dataDir string) *pluginStorage {
	return &pluginStorage{root: filepath.Join(dataDir, pluginsDirName)}
}

func (s *pluginStorage) pluginDir(id string) string {
	return filepath.Join(s.root, id)
}

func (s *pluginStorage) pluginDataDir(id string) string {
	return filepath.Join(s.root, id, dataSubdirName)
}

func (s *pluginStorage) loadState() (persistedState, error) {
	st := persistedState{Enabled: map[string]bool{}}
	if s.root == "" {
		return st, nil
	}
	b, err := os.ReadFile(filepath.Join(s.root, stateFileName))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return persistedState{Enabled: map[string]bool{}}, err
	}
	if st.Enabled == nil {
		st.Enabled = map[string]bool{}
	}
	return st, nil
}

func (s *pluginStorage) saveState(st persistedState) error {
	if s.root == "" {
		return nil
	}
	return writeJSONAtomic(filepath.Join(s.root, stateFileName), st)
}

func (s *pluginStorage) loadConfig(id string, defaults map[string]any) (map[string]any, error) {
	out := map[string]any{}
	maps.Copy(out, defaults)
	if s.root == "" || !ValidPluginID(id) {
		return out, nil
	}
	b, err := os.ReadFile(filepath.Join(s.pluginDir(id), configFileName))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var loaded map[string]any
	if err := json.Unmarshal(b, &loaded); err != nil {
		return out, err
	}
	maps.Copy(out, loaded)
	return out, nil
}

func (s *pluginStorage) saveConfig(id string, cfg map[string]any) error {
	if s.root == "" {
		return nil
	}
	if !ValidPluginID(id) {
		return fmt.Errorf("invalid plugin id %q", id)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	return writeJSONAtomic(filepath.Join(s.pluginDir(id), configFileName), cfg)
}

func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".tmp-plugin-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		out := map[string]any{}
		maps.Copy(out, in)
		return out
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}
