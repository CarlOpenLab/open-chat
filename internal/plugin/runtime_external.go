package plugin

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
)

// ExternalManifestEntry is a discovered external plugin directory under
// <DataDir>/plugins/<id>/plugin.json. Phase 2 runtime loaders bind these to
// NDJSON subprocesses and ESM frontend bundles without changing the Infra contract.
type ExternalManifestEntry struct {
	Manifest Manifest
	Dir      string
}

// DiscoverExternalManifests scans <DataDir>/plugins/*/plugin.json and registers
// any valid external plugin manifests not already registered as built-ins.
func (m *Manager) DiscoverExternalManifests() ([]ExternalManifestEntry, error) {
	if m.storage.root == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(m.storage.root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var found []ExternalManifestEntry
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(m.storage.root, entry.Name())
		manifestPath := filepath.Join(dir, "plugin.json")
		raw, err := os.ReadFile(manifestPath)
		if err != nil {
			continue
		}
		var manifest Manifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			log.Printf("plugin: invalid external manifest %s: %v", manifestPath, err)
			continue
		}
		manifest.Source = "external"
		if err := manifest.Validate(); err != nil {
			log.Printf("plugin: invalid external manifest %s: %v", manifestPath, err)
			continue
		}
		found = append(found, ExternalManifestEntry{Manifest: manifest, Dir: dir})

		m.mu.Lock()
		if _, exists := m.plugins[manifest.ID]; !exists {
			enabled, hasPersisted := m.state.Enabled[manifest.ID]
			if !hasPersisted {
				enabled = false // external plugins default to disabled until explicitly enabled
			}
			cfg, _ := m.storage.loadConfig(manifest.ID, manifest.DefaultConfig())
			status := "disabled"
			if enabled {
				status = "active"
			}
			m.plugins[manifest.ID] = &managedPlugin{
				manifest:    manifest,
				source:      "external",
				externalDir: dir,
				enabled:     enabled,
				status:      status,
				config:      cfg,
				rpcs:        map[string]RPCHandler{},
			}
		}
		m.mu.Unlock()
	}
	return found, nil
}
