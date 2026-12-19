package inventory

import (
	"database/sql"
	"errors"
)

// OpenReadOnly validates an existing database without schema or data writes.
func OpenReadOnly(databaseURL string) (*Store, error) {
	db, err := connect(databaseURL, true)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, databaseURL: databaseURL}, nil
}
func (s *Store) SchemaVersion() (string, error) {
	var version string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("schema_version is missing")
	}
	return version, err
}
func (s *Store) OIDCMigrationRequired() (bool, error) {
	var hasMeta bool
	if err := s.db.QueryRow(`SELECT to_regclass('meta') IS NOT NULL`).Scan(&hasMeta); err != nil {
		return false, err
	}
	if !hasMeta {
		return true, nil
	}
	version, err := s.SchemaVersion()
	if err != nil {
		return false, err
	}
	if version != "1" && version != "2" {
		return false, errors.New("unsupported inventory schema")
	}
	var exists bool
	err = s.db.QueryRow(`SELECT to_regclass('oidc_identities') IS NOT NULL`).Scan(&exists)
	return !exists, err
}
