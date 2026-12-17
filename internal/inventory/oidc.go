package inventory

import (
	"database/sql"
	"errors"
	"strings"
)

// LookupOIDCIdentity returns the Opus user id bound to (issuer, subject).
func (s *Store) LookupOIDCIdentity(issuer, subject string) (string, bool, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	subject = strings.TrimSpace(subject)
	if issuer == "" || subject == "" {
		return "", false, nil
	}
	var userID string
	err := s.db.QueryRow(
		`SELECT user_id FROM oidc_identities WHERE issuer = $1 AND subject = $2`,
		issuer, subject,
	).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return userID, true, nil
}

// BindOIDCIdentity links (issuer, subject) to an Opus user id.
// Conflicts when the subject is bound to another user or the user already has another subject for this issuer.
func (s *Store) BindOIDCIdentity(issuer, subject, userID string) error {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	subject = strings.TrimSpace(subject)
	userID = strings.TrimSpace(userID)
	if issuer == "" || subject == "" || userID == "" {
		return errors.New("issuer, subject, and user id are required")
	}

	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var existingUser string
	err = tx.QueryRow(
		`SELECT user_id FROM oidc_identities WHERE issuer = $1 AND subject = $2`,
		issuer, subject,
	).Scan(&existingUser)
	switch {
	case err == nil:
		if existingUser == userID {
			return nil
		}
		return errors.New("subject already bound to another user")
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}

	var existingSubject string
	err = tx.QueryRow(
		`SELECT subject FROM oidc_identities WHERE issuer = $1 AND user_id = $2`,
		issuer, userID,
	).Scan(&existingSubject)
	switch {
	case err == nil:
		if existingSubject == subject {
			return nil
		}
		return errors.New("user already has another subject for this issuer")
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}

	_, err = tx.Exec(
		`INSERT INTO oidc_identities (issuer, subject, user_id, created_at_ms) VALUES ($1, $2, $3, $4)`,
		issuer, subject, userID, s.nowMS(),
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}
