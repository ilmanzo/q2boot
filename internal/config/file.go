package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
)

// Load returns os.ErrNotExist verbatim so callers can detect "first run".
// Fields absent from the file keep their DefaultConfig values.
func Load(path string) (*VMConfig, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", path, err)
	}
	if rawMap == nil {
		rawMap = make(map[string]json.RawMessage)
	}

	var migrated bool

	for _, key := range []string{"ssh_port", "monitor_port"} {
		raw, ok := rawMap[key]
		if !ok {
			continue
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && trimmed[0] == '"' {
			var s string
			if err := json.Unmarshal(trimmed, &s); err != nil {
				return nil, false, fmt.Errorf("parse %s: invalid %s: %w", path, key, err)
			}
			val, err := strconv.ParseUint(s, 10, 16)
			if err != nil {
				return nil, false, fmt.Errorf("parse %s: invalid %s: %w", path, key, err)
			}
			rawMap[key] = json.RawMessage(strconv.FormatUint(val, 10))
			migrated = true
		}
	}

	if _, ok := rawMap["ram"]; ok {
		delete(rawMap, "ram")
		migrated = true
	}

	reMarshaled, err := json.Marshal(rawMap)
	if err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", path, err)
	}

	cfg := DefaultConfig()
	if err := json.Unmarshal(reMarshaled, cfg); err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", path, err)
	}

	return cfg, migrated, nil
}

func Save(path string, cfg *VMConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
