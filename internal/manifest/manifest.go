// Package manifest reads manifest.json (MANIFEST_FILE_PATH), keeping the file
// keys order and appending "status": "success" like the Python version.
package manifest

import (
	"fmt"
	"os"

	"imalive/internal/pyjson"
	"imalive/internal/utils"
)

// Path is the manifest location, manifest.json in the working dir by default.
func Path() string { return utils.GetEnv("MANIFEST_FILE_PATH", "manifest.json") }

// Read returns the manifest with "status": "success", or ok == false and a
// {"status": "error", "reason": "..."} payload.
func Read() (m *pyjson.OrderedMap, ok bool) {
	return ReadFile(Path())
}

func ReadFile(path string) (*pyjson.OrderedMap, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return failure(err), false
	}
	v, err := pyjson.Decode(data)
	if err != nil {
		return failure(err), false
	}
	m, isMap := v.(*pyjson.OrderedMap)
	if !isMap {
		return failure(fmt.Errorf("%s is not a JSON object", path)), false
	}
	return m.Set("status", "success"), true
}

func failure(err error) *pyjson.OrderedMap {
	return pyjson.New().Set("status", "error").Set("reason", err.Error())
}

// Version is the manifest "version", "unknown" when missing.
func Version() string {
	m, ok := Read()
	if !ok {
		return "unknown"
	}
	if v, found := m.Get("version"); found && utils.IsNotEmpty(v) {
		return utils.Str(v)
	}
	return "unknown"
}
