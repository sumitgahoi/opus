package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestLoadConfigJWT(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opus.conf")
	body := "# site\n\nmusic_root = /srv/my music\nauthorized_users=ada,bea\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MusicRoot != "/srv/my music" {
		t.Fatalf("root = %q", cfg.MusicRoot)
	}
	if cfg.Auth.JWTSecret == "" || cfg.Auth.AuthMode != "dev" {
		t.Fatalf("auth = %#v", cfg.Auth)
	}
	if _, ok := cfg.Auth.AuthorizedUsers["ada"]; !ok {
		t.Fatalf("authorized = %#v", cfg.Auth.AuthorizedUsers)
	}
}

func TestLoadConfigOptionalIssuerAudience(t *testing.T) {
	body := "music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\njwt_issuer=custom-iss\njwt_audience=custom-aud\n"
	cfg, err := parseConfig("opus.conf", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.JWTIssuer != "custom-iss" || cfg.Auth.JWTAudience != "custom-aud" {
		t.Fatalf("iss/aud = %#v", cfg.Auth)
	}
}

func TestLoadConfigRejects(t *testing.T) {
	cases := []string{
		"",
		"music_root=\n",
		"music_root=/a\nmusic_root=/b\n",
		"port=80\nmusic_root=/a\n",
		"music_root\n",
		"music_root=/a\n",
		"music_root=/a\nauthorized_users=ada\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=short\nauth_mode=dev\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=Dev\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=production\n",
		"music_root=/a\nauthorized_users=\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\ngoogle_client_id=g\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\napple_client_ids=app.x\n",
	}
	for _, body := range cases {
		_, err := parseConfig("opus.conf", strings.NewReader(body))
		if err == nil {
			t.Fatalf("accepted %q", body)
		}
	}
}
