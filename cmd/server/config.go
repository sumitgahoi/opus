package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"opus/internal/auth"
)

// errUsage means the process was started without a configuration file or a music folder.
var errUsage = errors.New("usage: server -config FILE | -root DIR [-db inventory.db] [-addr 0.0.0.0:80] [-scan-interval 15m]")

// fileConfig is the site configuration. The database path, listen address,
// and scan interval stay flags.
type fileConfig struct {
	MusicRoot string
	Auth      auth.Config
}

// resolveConfig returns the music folder and auth settings.
// -config loads both. -root is for local inventory work without authentication.
func resolveConfig(configPath, rootFlag string) (fileConfig, error) {
	switch {
	case configPath != "" && rootFlag != "":
		return fileConfig{}, errors.New("set -config or -root, not both")
	case configPath != "":
		return loadConfig(configPath)
	case rootFlag == "":
		return fileConfig{}, errUsage
	default:
		return fileConfig{MusicRoot: rootFlag}, nil
	}
}

// resolveRoot returns the music folder from the configuration file or from -root.
func resolveRoot(configPath, rootFlag string) (string, error) {
	cfg, err := resolveConfig(configPath, rootFlag)
	if err != nil {
		return "", err
	}
	return cfg.MusicRoot, nil
}

// loadConfig reads key=value settings. Blank lines and lines starting with # are ignored.
// music_root and JWT authentication settings are required.
func loadConfig(path string) (fileConfig, error) {
	f, err := os.Open(path)
	if err != nil {
		return fileConfig{}, err
	}
	defer f.Close()
	return parseConfig(path, f)
}

func parseConfig(path string, r io.Reader) (fileConfig, error) {
	var cfg fileConfig
	seen := make(map[string]bool)
	sc := bufio.NewScanner(r)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fileConfig{}, fmt.Errorf("%s:%d: expected key=value", path, lineNo)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if seen[key] {
			return fileConfig{}, fmt.Errorf("%s:%d: setting is set twice", path, lineNo)
		}
		seen[key] = true
		switch key {
		case "music_root":
			if value == "" {
				return fileConfig{}, fmt.Errorf("%s:%d: music_root is empty", path, lineNo)
			}
			cfg.MusicRoot = value
		case "authorized_users":
			cfg.Auth.AuthorizedUsers = splitAuthorizedUsers(value)
		case "jwt_secret":
			cfg.Auth.JWTSecret = value
		case "auth_mode":
			cfg.Auth.AuthMode = value
		case "jwt_issuer":
			cfg.Auth.JWTIssuer = value
		case "jwt_audience":
			cfg.Auth.JWTAudience = value
		case "google_client_id", "apple_client_ids":
			return fileConfig{}, fmt.Errorf("%s:%d: removed auth setting %s", path, lineNo, key)
		default:
			return fileConfig{}, fmt.Errorf("%s:%d: unknown setting", path, lineNo)
		}
	}
	if err := sc.Err(); err != nil {
		return fileConfig{}, err
	}
	if cfg.MusicRoot == "" {
		return fileConfig{}, fmt.Errorf("%s: music_root is required", path)
	}
	if err := cfg.Auth.Validate(); err != nil {
		return fileConfig{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func splitAuthorizedUsers(csv string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out[part] = struct{}{}
		}
	}
	return out
}
