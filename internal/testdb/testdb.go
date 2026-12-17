package testdb

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"net/url"
	"os"
	"strings"
	"testing"
)

func URL(t *testing.T) string {
	t.Helper()
	path := os.Getenv("OPUS_TEST_DATABASE_URL_FILE")
	if path == "" {
		t.Skip("set OPUS_TEST_DATABASE_URL_FILE for PostgreSQL integration tests")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("cannot read PostgreSQL test connection file")
	}
	base := strings.TrimSpace(string(raw))
	cfg, err := pgx.ParseConfig(base)
	if err != nil || cfg.Database != "opus_test" {
		t.Fatal("tests require the isolated opus_test database")
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	db, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal("cannot open test database")
	}
	var id [12]byte
	if _, err = rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	schema := "test_" + hex.EncodeToString(id[:])
	if _, err = db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); err != nil {
			t.Error(err)
		}
		db.Close()
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}
