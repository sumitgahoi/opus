package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"opus/internal/auth"
)

// errUsage means the process was started without a configuration file or a music folder.
var errUsage = errors.New("usage: server with OPUS_* environment settings | -config FILE | -root DIR [-database-url-file FILE] [-addr 0.0.0.0:8080] [-scan-interval 15m]")

// fileConfig is the site configuration. Listen address and scan interval stay flags.
type fileConfig struct {
	MusicRoot       string
	DatabaseURLFile string
	Auth            auth.Config
}

// resolveConfig returns the music folder and auth settings.
// -config selects a file; no flags selects environment settings. -root is inventory-only.
func resolveConfig(configPath, rootFlag string) (fileConfig, error) {
	switch {
	case configPath != "" && rootFlag != "":
		return fileConfig{}, errors.New("set -config or -root, not both")
	case configPath != "":
		return loadConfig(configPath)
	case rootFlag == "":
		if environment("OPUS_MUSIC_ROOT") == "" {
			return fileConfig{}, fmt.Errorf("%w: OPUS_MUSIC_ROOT is required", errUsage)
		}
		return loadEnvironmentConfig()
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
// music_root and OIDC authentication settings are required.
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
		case "database_url_file":
			cfg.DatabaseURLFile = value
		case "authorized_users":
			cfg.Auth.AuthorizedUsers = splitAuthorizedUsers(value)
		case "oidc_issuer":
			cfg.Auth.OIDC.Issuer = value
		case "oidc_audience":
			cfg.Auth.OIDC.Audience = value
		case "oidc_required_permission":
			cfg.Auth.OIDC.RequiredPermission = value
		case "oidc_jwks_cache_seconds":
			n, err := strconv.Atoi(value)
			if err != nil || n < 60 {
				return fileConfig{}, fmt.Errorf("%s:%d: oidc_jwks_cache_seconds must be an integer of at least 60", path, lineNo)
			}
			cfg.Auth.OIDC.JWKSCacheSeconds = n
		case "jwt_secret", "auth_mode", "jwt_issuer", "jwt_audience", "google_client_id", "apple_client_ids":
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

func loadEnvironmentConfig() (fileConfig, error) {
	cfg := fileConfig{
		MusicRoot:       environment("OPUS_MUSIC_ROOT"),
		DatabaseURLFile: environment("OPUS_DATABASE_URL_FILE"),
		Auth: auth.Config{
			AuthorizedUsers: splitAuthorizedUsers(environment("OPUS_AUTHORIZED_USERS")),
			OIDC: auth.OIDCSettings{
				Issuer:             environment("OPUS_OIDC_ISSUER"),
				Audience:           environment("OPUS_OIDC_AUDIENCE"),
				RequiredPermission: environment("OPUS_OIDC_REQUIRED_PERMISSION"),
			},
		},
	}
	if value := environment("OPUS_OIDC_JWKS_CACHE_SECONDS"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 60 {
			return fileConfig{}, errors.New("OPUS_OIDC_JWKS_CACHE_SECONDS must be an integer of at least 60")
		}
		cfg.Auth.OIDC.JWKSCacheSeconds = n
	}
	if strings.TrimSpace(cfg.MusicRoot) == "" {
		return fileConfig{}, errors.New("OPUS_MUSIC_ROOT is required")
	}
	if cfg.DatabaseURLFile == "" {
		return fileConfig{}, errors.New("OPUS_DATABASE_URL_FILE is required")
	}
	if err := cfg.Auth.Validate(); err != nil {
		return fileConfig{}, err
	}
	return cfg, nil
}

func environment(key string) string { return strings.TrimSpace(os.Getenv(key)) }
