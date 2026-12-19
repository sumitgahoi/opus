package inventory

import (
	"testing"

	"opus/internal/testdb"
)

func TestMigrationV1ToV2PreservesDataAndAllowsReadOnlyOIDC(t *testing.T) {
	url := testdb.URL(t)
	db, err := connect(url, false)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := db.Exec(initialSchema); err != nil {
		t.Fatalf("apply v1: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO meta (key, value) VALUES ('schema_version', '1')`); err != nil {
		t.Fatalf("set v1: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO library_state (singleton_id, library_id) VALUES (1, 'lib-v1')`); err != nil {
		t.Fatalf("insert library_state: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO assets (id, content_id, size, metadata, added_at_ms) VALUES ('s1', 'h1', 100, '{"title":"Keep"}', 1000)`); err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO liked (user_id, song_id) VALUES ('ada', 's1')`); err != nil {
		t.Fatalf("insert liked: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO oidc_identities (issuer, subject, user_id, created_at_ms) VALUES ('https://id.example', 'sub-1', 'ada', 1000)`); err != nil {
		t.Fatalf("insert oidc: %v", err)
	}
	_ = db.Close()

	store, err := Open(url, t.TempDir())
	if err != nil {
		t.Fatalf("Open v1->v2: %v", err)
	}
	defer store.Close()

	ver, err := store.SchemaVersion()
	if err != nil || ver != "2" {
		t.Fatalf("SchemaVersion = %q, %v; want 2", ver, err)
	}
	for _, table := range []string{"asset_itunes_ids", "wishlist_items", "wishlist_ops"} {
		var exists bool
		if err := store.db.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s missing: exists=%v err=%v", table, exists, err)
		}
	}
	var likedCount, oidcCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM liked WHERE user_id='ada' AND song_id='s1'`).Scan(&likedCount); err != nil || likedCount != 1 {
		t.Fatalf("liked lost: count=%d err=%v", likedCount, err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM oidc_identities WHERE user_id='ada'`).Scan(&oidcCount); err != nil || oidcCount != 1 {
		t.Fatalf("oidc lost: count=%d err=%v", oidcCount, err)
	}

	ro, err := OpenReadOnly(url)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer ro.Close()
	needed, err := ro.OIDCMigrationRequired()
	if err != nil || needed {
		t.Fatalf("OIDCMigrationRequired = %v, %v; want false, nil", needed, err)
	}
}
