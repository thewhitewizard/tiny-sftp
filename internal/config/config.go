package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/crypto/ssh"
)

type Config struct {
	Listen         string
	Root           string
	AuthorizedKeys []ssh.PublicKey
	HostKey        ssh.Signer
}

func Load(path string) (*Config, error) {
	if path == "" {
		return nil, fmt.Errorf("a configuration file is required (-config)")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	cfg, err := load(data, filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("config %q: %w", path, err)
	}
	return cfg, nil
}

func load(data []byte, dir string) (*Config, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	cfg := &Config{Listen: "127.0.0.1:2022"}
	var authorizedKeys, hostKey string
	fields := map[string]*string{
		"listen": &cfg.Listen, "root": &cfg.Root,
		"authorized_keys": &authorizedKeys, "host_key": &hostKey,
	}
	for name, raw := range values {
		field, ok := fields[name]
		if !ok {
			return nil, fmt.Errorf("unknown setting %q", name)
		}
		var value *string
		if err := json.Unmarshal(raw, &value); err != nil || value == nil {
			return nil, fmt.Errorf("%s must be a string", name)
		}
		*field = *value
	}
	if cfg.Listen == "" {
		return nil, fmt.Errorf("listen must not be empty")
	}
	for _, name := range []string{"root", "authorized_keys", "host_key"} {
		field := fields[name]
		if *field == "" {
			return nil, fmt.Errorf("%s is required", name)
		}
		if !filepath.IsAbs(*field) {
			*field = filepath.Join(dir, *field)
		}
	}
	root, err := filepath.Abs(cfg.Root)
	if err == nil {
		cfg.Root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		return nil, fmt.Errorf("root: %w", err)
	}
	if info, err := os.Stat(cfg.Root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("root %q must be an existing directory", cfg.Root)
	}
	cfg.AuthorizedKeys, err = loadAuthorizedKeys(authorizedKeys)
	if err != nil {
		return nil, fmt.Errorf("authorized_keys %q: %w", authorizedKeys, err)
	}
	cfg.HostKey, err = loadHostKey(hostKey)
	if err != nil {
		return nil, fmt.Errorf("host_key %q: %w", hostKey, err)
	}
	return cfg, nil
}

func loadAuthorizedKeys(path string) ([]ssh.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var keys []ssh.PublicKey
	for i, line := range bytes.Split(data, []byte("\n")) {
		key, _, options, _, err := ssh.ParseAuthorizedKey(line)
		if err != nil {
			continue
		}
		if len(options) != 0 || string(bytes.Fields(line)[0]) != key.Type() {
			return nil, fmt.Errorf("line %d: options are unsupported", i+1)
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("no valid public key")
	}
	return keys, nil
}

func loadHostKey(path string) (ssh.Signer, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	mode := info.Mode()
	if !mode.IsRegular() || (runtime.GOOS != "windows" && mode.Perm()&0o077 != 0) {
		return nil, fmt.Errorf("must be a regular file with no group or other permissions")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(data)
}
