package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"opus/internal/auth"
)

func TestResolveRootFlag(t *testing.T) {
	root, err := resolveRoot("", "/srv/music")
	if err != nil {
		t.Fatal(err)
	}
	if root != "/srv/music" {
		t.Fatalf("root = %q", root)
	}
	if _, err := resolveRoot("", ""); err != errUsage {
		t.Fatalf("missing folder: %v", err)
	}
	if _, err := resolveRoot("/etc/opus.conf", "/srv/music"); err == nil {
		t.Fatal("config and root were both accepted")
	}
}

const validConfig = "music_root=/srv/music\nauthorized_users=Ada@Example.com,bea\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\n"

func TestLoadConfigJWT(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opus.conf")
	body := "# site\n\n" + strings.Replace(validConfig, "/srv/music", "/srv/my music", 1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MusicRoot != "/srv/my music" || cfg.Auth.JWTSecret != "test-secret-at-least-32-bytes-long!!" || cfg.Auth.AuthMode != "dev" {
		t.Fatal("configuration not loaded")
	}
	if _, ok := cfg.Auth.AuthorizedUsers["Ada@Example.com"]; !ok {
		t.Fatal("opaque user id was changed")
	}
	svc := auth.New(cfg.Auth)
	token, _, err := svc.MintDevToken("Ada@Example.com")
	if err != nil {
		t.Fatal(err)
	}
	if user, err := svc.UserFromBearer("Bearer " + token); err != nil || user != "Ada@Example.com" {
		t.Fatalf("default issuer/audience: %q %v", user, err)
	}
}

func TestLoadConfigOptionalIssuerAudience(t *testing.T) {
	cfg, err := parseConfig("opus.conf", strings.NewReader(validConfig+"jwt_issuer=custom-iss\njwt_audience=custom-aud\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.JWTIssuer != "custom-iss" || cfg.Auth.JWTAudience != "custom-aud" {
		t.Fatal("custom issuer/audience not loaded")
	}

}

func TestLoadConfigRejects(t *testing.T) {
	cases := []string{
		"", "music_root=\n", "music_root\n", "music_root=/a\n",
		strings.Replace(validConfig, "music_root=/srv/music\n", "", 1),
		strings.Replace(validConfig, "authorized_users=Ada@Example.com,bea", "authorized_users=", 1),
		strings.Replace(validConfig, "jwt_secret=test-secret-at-least-32-bytes-long!!", "jwt_secret=", 1),
		strings.Replace(validConfig, "jwt_secret=test-secret-at-least-32-bytes-long!!", "jwt_secret=short", 1),
		strings.Replace(validConfig, "auth_mode=dev\n", "", 1),
		strings.Replace(validConfig, "auth_mode=dev", "auth_mode=", 1),
		strings.Replace(validConfig, "authorized_users=Ada@Example.com,bea", "authorized_users=bad user", 1),
		validConfig + "music_root=/b\n", validConfig + "jwt_secret=another-secret-that-is-long-enough\n",
		validConfig + "port=80\n", validConfig + "google_client_id=g\n", validConfig + "apple_client_ids=app.x\n",
	}
	for i, body := range cases {
		if _, err := parseConfig("opus.conf", strings.NewReader(body)); err == nil {
			t.Fatalf("accepted invalid config case %d", i)
		}
	}
}

func TestConfigErrorsDoNotExposeSecret(t *testing.T) {
	secret := "private-config-value-not-for-error-output"
	body := "music_root=/a\nauthorized_users=ada\njwt_secret=" + secret + "\nauth_mode=dev\n" + secret + "\n"
	_, err := parseConfig("opus.conf", strings.NewReader(body))
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("config error missing or leaked input")
	}
}

func TestShippedConfigSupportsJWT(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/opus.conf")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReplacer("music_root=\n", "music_root=/srv/music\n", "authorized_users=\n", "authorized_users=ada\n", "jwt_secret=\n", "jwt_secret=test-secret-at-least-32-bytes-long!!\n", "auth_mode=\n", "auth_mode=dev\n").Replace(string(raw))
	cfg, err := parseConfig("opus.conf", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := auth.New(cfg.Auth).MintDevToken("ada"); err != nil {
		t.Fatal(err)
	}
}

func TestLoadConfigAuthModes(t *testing.T) {
	for _, mode := range []string{"dev", "off", "production", "deev", "DEV", ""} {
		t.Run(mode, func(t *testing.T) {
			body := strings.Replace(validConfig, "auth_mode=dev", "auth_mode="+mode, 1)
			cfg, err := parseConfig("opus.conf", strings.NewReader(body))
			if mode != "dev" && mode != "off" {
				if err == nil {
					t.Fatal("accepted unsupported auth_mode")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = auth.New(cfg.Auth).MintDevToken("bea")
			if mode == "off" && err != auth.ErrDevMintDisabled {
				t.Fatalf("off mode mint: %v", err)
			}
			if mode == "dev" && err != nil {
				t.Fatal(err)
			}
		})
	}
}
