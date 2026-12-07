package auth

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrUnauthorized    = errors.New("unauthorized")
	ErrNotAllowlisted  = errors.New("not allowlisted")
	ErrInvalidToken    = errors.New("invalid identity token")
	ErrDevMintDisabled = errors.New("dev token minting is disabled")
)

type Config struct {
	JWTSecret       string
	AuthMode        string
	JWTIssuer       string
	JWTAudience     string
	AuthorizedUsers map[string]struct{}
	AccessTokenTTL  time.Duration
}

type Service struct {
	Config Config
	Now    func() time.Time
}

func New(cfg Config) *Service {
	if cfg.JWTIssuer == "" {
		cfg.JWTIssuer = "opus"
	}
	if cfg.JWTAudience == "" {
		cfg.JWTAudience = "opus-clients"
	}
	if cfg.AccessTokenTTL == 0 {
		cfg.AccessTokenTTL = 30 * 24 * time.Hour
	}
	return &Service{Config: cfg, Now: time.Now}
}

func (s *Service) MintDevToken(userID string) (string, time.Time, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", time.Time{}, ErrInvalidToken
	}
	if s.Config.AuthMode != "dev" {
		return "", time.Time{}, ErrDevMintDisabled
	}
	if _, ok := s.Config.AuthorizedUsers[userID]; !ok {
		return "", time.Time{}, ErrNotAllowlisted
	}
	now := s.Now().UTC()
	exp := now.Add(s.Config.AccessTokenTTL)
	tok, err := signHS256([]byte(s.Config.JWTSecret), map[string]any{
		"sub": userID,
		"iss": s.Config.JWTIssuer,
		"aud": s.Config.JWTAudience,
		"iat": now.Unix(),
		"exp": exp.Unix(),
	})
	return tok, exp, err
}

func (s *Service) UserFromBearer(header string) (string, error) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", ErrUnauthorized
	}
	raw := strings.TrimSpace(header[len(prefix):])
	if raw == "" {
		return "", ErrUnauthorized
	}
	claims, err := verifyHS256([]byte(s.Config.JWTSecret), raw)
	if err != nil {
		return "", ErrUnauthorized
	}
	if claimString(claims, "iss") != s.Config.JWTIssuer {
		return "", ErrUnauthorized
	}
	aud := claimString(claims, "aud")
	if aud != s.Config.JWTAudience {
		return "", ErrUnauthorized
	}
	sub := claimString(claims, "sub")
	if sub == "" {
		return "", ErrUnauthorized
	}
	exp, ok := claimTime(claims, "exp")
	if !ok || !s.Now().UTC().Before(exp) {
		return "", ErrUnauthorized
	}
	if _, ok := s.Config.AuthorizedUsers[sub]; !ok {
		return "", ErrUnauthorized
	}
	return sub, nil
}
