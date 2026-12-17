package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveRootFlag(t *testing.T) {
	t.Setenv("OPUS_MUSIC_ROOT", "")
	root, err := resolveRoot("", "/srv/music")
	if err != nil {
		t.Fatal(err)
	}
	if root != "/srv/music" {
		t.Fatalf("root = %q", root)
	}
	if _, err := resolveRoot("", ""); !errors.Is(err, errUsage) {
		t.Fatalf("missing folder: %v", err)
	}
	if _, err := resolveRoot("/etc/opus.conf", "/srv/music"); err == nil {
		t.Fatal("config and root were both accepted")
	}
}

const validConfig = "music_root=/srv/music\nauthorized_users=Ada@Example.com,bea\noidc_issuer=https://id.example.com\noidc_audience=https://opus.example.com\noidc_required_permission=opus:access\n"

func TestLoadConfigOIDC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opus.conf")
	body := "# site\n\n" + strings.Replace(validConfig, "/srv/music", "/srv/my music", 1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MusicRoot != "/srv/my music" {
		t.Fatal("configuration not loaded")
	}
	if cfg.Auth.OIDC.Issuer != "https://id.example.com" || cfg.Auth.OIDC.Audience != "https://opus.example.com" || cfg.Auth.OIDC.RequiredPermission != "opus:access" {
		t.Fatalf("oidc settings = %+v", cfg.Auth.OIDC)
	}
	if _, ok := cfg.Auth.AuthorizedUsers["Ada@Example.com"]; !ok {
		t.Fatal("opaque user id was changed")
	}
}

func TestLoadConfigOptionalJWKSCache(t *testing.T) {
	cfg, err := parseConfig("opus.conf", strings.NewReader(validConfig+"oidc_jwks_cache_seconds=120\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.OIDC.JWKSCacheSeconds != 120 {
		t.Fatalf("cache seconds = %d", cfg.Auth.OIDC.JWKSCacheSeconds)
	}
}

func TestLoadConfigRejects(t *testing.T) {
	cases := []string{
		"", "music_root=\n", "music_root\n", "music_root=/a\n",
		strings.Replace(validConfig, "music_root=/srv/music\n", "", 1),
		strings.Replace(validConfig, "authorized_users=Ada@Example.com,bea", "authorized_users=", 1),
		strings.Replace(validConfig, "oidc_issuer=https://id.example.com", "oidc_issuer=", 1),
		strings.Replace(validConfig, "oidc_issuer=https://id.example.com", "oidc_issuer=http://id.example.com", 1),
		strings.Replace(validConfig, "oidc_audience=https://opus.example.com", "oidc_audience=", 1),
		strings.Replace(validConfig, "oidc_required_permission=opus:access", "oidc_required_permission=", 1),
		strings.Replace(validConfig, "authorized_users=Ada@Example.com,bea", "authorized_users=bad user", 1),
		validConfig + "music_root=/b\n",
		validConfig + "port=80\n",
		validConfig + "jwt_secret=test-secret-at-least-32-bytes-long!!\n",
		validConfig + "auth_mode=dev\n",
		validConfig + "jwt_issuer=opus\n",
		validConfig + "google_client_id=g\n",
		validConfig + "apple_client_ids=app.x\n",
	}
	for i, body := range cases {
		if _, err := parseConfig("opus.conf", strings.NewReader(body)); err == nil {
			t.Fatalf("accepted invalid config case %d", i)
		}
	}
}

func TestShippedConfigSupportsOIDC(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/opus.conf")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReplacer(
		"music_root=\n", "music_root=/srv/music\n",
		"authorized_users=\n", "authorized_users=ada\n",
		"oidc_issuer=\n", "oidc_issuer=https://id.example.com\n",
		"oidc_audience=\n", "oidc_audience=https://opus.example.com\n",
		"oidc_required_permission=\n", "oidc_required_permission=opus:access\n",
	).Replace(string(raw))
	cfg, err := parseConfig("opus.conf", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Auth.Validate(); err != nil {
		t.Fatal(err)
	}
}

func setEnvironmentConfig(t *testing.T) {
	t.Helper()
	for key, value := range map[string]string{
		"OPUS_MUSIC_ROOT": "/mounted/music", "OPUS_DATABASE_URL_FILE": "/run/secrets/database-url",
		"OPUS_AUTHORIZED_USERS": "ada,bea", "OPUS_OIDC_ISSUER": "https://id.example.org",
		"OPUS_OIDC_AUDIENCE": "https://music.example.org", "OPUS_OIDC_REQUIRED_PERMISSION": "opus:access",
		"OPUS_OIDC_JWKS_CACHE_SECONDS": "120",
	} {
		t.Setenv(key, value)
	}
}

func TestEnvironmentConfiguration(t *testing.T) {
	setEnvironmentConfig(t)
	cfg, err := resolveConfig("", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MusicRoot != "/mounted/music" || cfg.DatabaseURLFile != "/run/secrets/database-url" || cfg.Auth.OIDC.Issuer != "https://id.example.org" || cfg.Auth.OIDC.JWKSCacheSeconds != 120 {
		t.Fatalf("configuration: %+v", cfg)
	}
	if _, ok := cfg.Auth.AuthorizedUsers["bea"]; !ok {
		t.Fatal("allowlist not loaded")
	}
}

func TestEnvironmentRejectsIncompleteAuthentication(t *testing.T) {
	for _, key := range []string{"OPUS_DATABASE_URL_FILE", "OPUS_AUTHORIZED_USERS", "OPUS_OIDC_ISSUER", "OPUS_OIDC_AUDIENCE", "OPUS_OIDC_REQUIRED_PERMISSION"} {
		t.Run(key, func(t *testing.T) {
			setEnvironmentConfig(t)
			t.Setenv(key, "")
			if _, err := resolveConfig("", ""); err == nil {
				t.Fatal("accepted missing " + key)
			}
		})
	}
	for _, value := range []string{"garbage", "0", "-1", "1", "59"} {
		t.Run(value, func(t *testing.T) {
			setEnvironmentConfig(t)
			t.Setenv("OPUS_OIDC_JWKS_CACHE_SECONDS", value)
			if _, err := resolveConfig("", ""); err == nil {
				t.Fatal("accepted invalid cache lifetime")
			}
		})
	}
}

func TestExplicitConfigurationDoesNotUseEnvironment(t *testing.T) {
	setEnvironmentConfig(t)
	cfg, err := resolveConfig("", "/inventory-only")
	if err != nil || cfg.MusicRoot != "/inventory-only" || len(cfg.Auth.AuthorizedUsers) != 0 {
		t.Fatalf("inventory configuration: %+v %v", cfg, err)
	}
	path := filepath.Join(t.TempDir(), "opus.conf")
	if err := os.WriteFile(path, []byte(validConfig), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = resolveConfig(path, "")
	if err != nil || cfg.MusicRoot != "/srv/music" || cfg.Auth.OIDC.Issuer != "https://id.example.com" {
		t.Fatalf("file configuration: %+v %v", cfg, err)
	}
}
