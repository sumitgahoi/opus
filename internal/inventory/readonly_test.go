package inventory

import (
	"opus/internal/testdb"
	"testing"
)

func TestOpenReadOnlyRejectsWrites(t *testing.T) {
	dsn := testdb.URL(t)
	writable, err := Open(dsn, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer writable.Close()
	ro, err := OpenReadOnly(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.DB().Exec(`DELETE FROM meta`); err == nil {
		t.Fatal("read-only connection accepted a write")
	}
}
func TestOpenReadOnlyDoesNotMigrate(t *testing.T) {
	dsn := testdb.URL(t)
	writable, err := Open(dsn, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer writable.Close()
	if _, err = writable.DB().Exec(`UPDATE meta SET value='0' WHERE key='schema_version'; DROP TABLE oidc_identities`); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	needed, err := ro.OIDCMigrationRequired()
	if err == nil || needed {
		t.Fatalf("needed=%v err=%v", needed, err)
	}
	version, err := ro.SchemaVersion()
	if err != nil || version != "0" {
		t.Fatalf("version=%q err=%v", version, err)
	}
}
func TestOpenReadOnlyLookup(t *testing.T) {
	dsn := testdb.URL(t)
	writable, err := Open(dsn, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer writable.Close()
	if err = writable.BindOIDCIdentity("https://id.example.com", "sub-ada", "ada"); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	user, ok, err := ro.LookupOIDCIdentity("https://id.example.com", "sub-ada")
	if err != nil || !ok || user != "ada" {
		t.Fatalf("user=%q ok=%v err=%v", user, ok, err)
	}
}
