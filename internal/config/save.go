package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// saveHeader 写在每次保存的 config.toml 顶部。
const saveHeader = "# majortom configuration (written by the settings UI / majortom init; manual edits take effect too)\n"

// LoadFileConfigForSave returns the base config for a settings save: the config.toml content,
// or — when the file does not exist yet — the effective runtime config (so a save from a fresh
// installation does not drop values the runtime was started with). Secrets that only came from
// the environment are stripped from the seed so they are never baked into the file.
func LoadFileConfigForSave(path string, effective Config) (Config, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = DefaultConfigPath()
	}
	if _, err := os.Stat(path); err == nil {
		return LoadFileConfig(path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("failed to read config file %s: %w", path, err)
	}
	seed := effective
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_API_KEY")); v != "" && v == seed.APIKey {
		seed.APIKey = ""
	}
	return seed, nil
}

// normalizeForSave 清理不该固化进文件的字段：data_dir 等于默认值时省略，
// 这样 config.toml 在本机与其它机器之间保持可移植。
func normalizeForSave(cfg Config) Config {
	if strings.TrimSpace(cfg.DataDir) == DefaultDataDir() {
		cfg.DataDir = ""
	}
	return cfg
}

// RenderTOML 把 cfg 编码为 config.toml 文本（与 SaveConfig 使用同一套字段取舍，但不写文件）。
func RenderTOML(cfg Config) (string, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(normalizeForSave(cfg)); err != nil { //nolint:gosec // G117: api_key is deliberately persisted to config.toml (0600) so the settings UI can round-trip it
		return "", err
	}
	return saveHeader + buf.String(), nil
}

// SaveConfig 把 cfg 写成 TOML 文件（权限 0600）。写入是原子的：先写同目录临时文件，
// 再 rename 覆盖目标，避免写到一半留下损坏的 config.toml。
func SaveConfig(path string, cfg Config) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("config file path is empty")
	}
	content, err := RenderTOML(cfg)
	if err != nil {
		return fmt.Errorf("failed to encode config: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create config directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to set config permissions: %w", err)
	}
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("failed to replace config file: %w", err)
	}
	return nil
}
