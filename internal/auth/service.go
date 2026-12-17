package auth

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrUnauthorized   = errors.New("unauthorized")
	ErrNotAllowlisted = errors.New("not allowlisted")
	ErrNotEnrolled    = errors.New("identity not enrolled")
	ErrInvalidToken   = errors.New("invalid access token")
)

// IdentityStore resolves and binds Pocket ID subjects to Opus user ids.
type IdentityStore interface {
	LookupOIDCIdentity(issuer, subject string) (userID string, ok bool, err error)
	BindOIDCIdentity(issuer, subject, userID string) error
}

type Config struct {
	OIDC            OIDCSettings
	AuthorizedUsers map[string]struct{}
}

func (c Config) Validate() error {
	if err := c.OIDC.Validate(); err != nil {
		return err
	}
	if len(c.AuthorizedUsers) == 0 {
		return errors.New("authorized_users is required")
	}
	for id := range c.AuthorizedUsers {
		if len(id) == 0 || len(id) > 128 {
			return errors.New("authorized_users must contain user ids of 1 to 128 ASCII characters without whitespace")
		}
		for _, r := range id {
			if r <= ' ' || r > '~' {
				return errors.New("authorized_users must contain user ids of 1 to 128 ASCII characters without whitespace")
			}
		}
	}
	return nil
}

type Service struct {
	Config     Config
	Verifier   TokenVerifier
	Identities IdentityStore
}

func New(cfg Config, identities IdentityStore) *Service {
	return &Service{
		Config:     cfg,
		Verifier:   NewPocketIDTokenVerifier(cfg.OIDC),
		Identities: identities,
	}
}

// UserFromBearer verifies the Pocket ID access token and maps it to an Opus user id.
func (s *Service) UserFromBearer(header string) (string, error) {
	token, err := bearerToken(header)
	if err != nil {
		return "", ErrUnauthorized
	}
	claims, err := s.Verifier.Verify(context.Background(), token)
	if err != nil {
		if errors.Is(err, ErrOIDCUnavailable) {
			return "", ErrOIDCUnavailable
		}
		return "", ErrUnauthorized
	}
	return s.resolveAuthorizedUser(claims)
}

// ResolveSession verifies the token and returns the mapped Opus user id for bootstrap.
func (s *Service) ResolveSession(header string) (string, error) {
	token, err := bearerToken(header)
	if err != nil {
		return "", ErrUnauthorized
	}
	claims, err := s.Verifier.Verify(context.Background(), token)
	if err != nil {
		if errors.Is(err, ErrOIDCUnavailable) {
			return "", ErrOIDCUnavailable
		}
		return "", ErrUnauthorized
	}
	return s.resolveAuthorizedUser(claims)
}

func (s *Service) resolveAuthorizedUser(claims AccessTokenClaims) (string, error) {
	if s.Identities == nil {
		return "", ErrUnauthorized
	}
	issuer := strings.TrimRight(claims.Issuer, "/")
	userID, ok, err := s.Identities.LookupOIDCIdentity(issuer, claims.Subject)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotEnrolled
	}
	if _, allowed := s.Config.AuthorizedUsers[userID]; !allowed {
		return "", ErrNotAllowlisted
	}
	return userID, nil
}

func bearerToken(header string) (string, error) {
	fields := strings.Fields(header)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || fields[1] == "" {
		return "", ErrUnauthorized
	}
	return fields[1], nil
}
