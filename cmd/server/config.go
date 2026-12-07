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

const minJWTSecretBytes = 32

// errUsage means the process was started without a configuration file or a music folder.
var errUsage = errors.New("usage: server -config FILE | -root DIR [-db inventory.db] [-addr 0.0.0.0:80] [-scan-interval 15m]")

// fileConfig is the site configuration. The database path, listen address,
// and scan interval stay flags.
type fileConfig struct {
	MusicRoot string
	Auth      auth.Config
}

// resolveConfig returns the music folder and auth settings.
// -config loads both. -root is for local inventory work without auth settings.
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
// music_root, authorized_users, jwt_secret, and auth_mode are required.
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
	var sawRoot bool
	var authorizedUsers string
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
		switch key {
		case "music_root":
			if sawRoot {
				return fileConfig{}, fmt.Errorf("%s:%d: music_root is set twice", path, lineNo)
			}
			if value == "" {
				return fileConfig{}, fmt.Errorf("%s:%d: music_root is empty", path, lineNo)
			}
			sawRoot = true
			cfg.MusicRoot = value
		case "google_client_id":
			return fileConfig{}, fmt.Errorf("%s:%d: google_client_id is removed", path, lineNo)
		case "apple_client_ids":
			return fileConfig{}, fmt.Errorf("%s:%d: apple_client_ids is removed", path, lineNo)
		case "authorized_users":
			authorizedUsers = value
		case "jwt_secret":
			cfg.Auth.JWTSecret = value
		case "auth_mode":
			cfg.Auth.AuthMode = value
		case "jwt_issuer":
			cfg.Auth.JWTIssuer = value
		case "jwt_audience":
			cfg.Auth.JWTAudience = value
		default:
			return fileConfig{}, fmt.Errorf("%s:%d: unknown setting %q", path, lineNo, key)
		}
	}
	if err := sc.Err(); err != nil {
		return fileConfig{}, err
	}
	if !sawRoot {
		return fileConfig{}, fmt.Errorf("%s: music_root is required", path)
	}
	cfg.Auth.AuthorizedUsers = splitAuthorizedUsers(authorizedUsers)
	if len(cfg.Auth.AuthorizedUsers) == 0 {
		return fileConfig{}, fmt.Errorf("%s: authorized_users is required", path)
	}
	if cfg.Auth.JWTSecret == "" {
		return fileConfig{}, fmt.Errorf("%s: jwt_secret is required", path)
	}
	if len(cfg.Auth.JWTSecret) < minJWTSecretBytes {
		return fileConfig{}, fmt.Errorf("%s: jwt_secret must be at least %d bytes", path, minJWTSecretBytes)
	}
	if cfg.Auth.AuthMode == "" {
		return fileConfig{}, fmt.Errorf("%s: auth_mode is required", path)
	}
	if cfg.Auth.AuthMode != "dev" && cfg.Auth.AuthMode != "off" {
		return fileConfig{}, fmt.Errorf("%s: auth_mode must be dev or off", path)
	}
	return cfg, nil
}

// splitAuthorizedUsers trims ids and keeps them otherwise as written.
func splitAuthorizedUsers(csv string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out[part] = struct{}{}
	}
	return out
}
