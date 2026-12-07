package provider

import (
	"encoding/json"
	"os"
	"sync"
)

// ManifestMu serialises writes to .anvil/build-manifest.json. Components are
// constructed concurrently in one provider process during build-mode discovery,
// and each writer does a read-modify-write of the same file.
var ManifestMu sync.Mutex

// ManifestPath is the build manifest the CLI reads after discovery.
const ManifestPath = ".anvil/build-manifest.json"

// AppendManifestFunction adds entry to the manifest's "functions" list. Every
// other section, and every existing function entry, is kept verbatim, so
// component types with different entry fields (Lambda, WebFunction) can share
// the list without dropping each other's fields.
func AppendManifestFunction(entry interface{}) error {
	ManifestMu.Lock()
	defer ManifestMu.Unlock()

	if err := os.MkdirAll(".anvil", 0755); err != nil {
		return err
	}

	m := map[string]json.RawMessage{}
	if data, err := os.ReadFile(ManifestPath); err == nil {
		_ = json.Unmarshal(data, &m)
	}

	var functions []json.RawMessage
	if raw, ok := m["functions"]; ok {
		_ = json.Unmarshal(raw, &functions)
	}
	e, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	functions = append(functions, e)
	if m["functions"], err = json.Marshal(functions); err != nil {
		return err
	}

	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(ManifestPath, data, 0644)
}
