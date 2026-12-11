package auth

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrUnauthorized    = errors.New("unauthorized")
	ErrNotAllowlisted  = errors.New("not allowlisted")
	ErrInvalidToken    = errors.New("invalid access token")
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

func (c Config) Validate() error {
	if len(c.JWTSecret) < 32 {
		return errors.New("jwt_secret must contain at least 32 bytes")
	}
	if c.AuthMode != "dev" && c.AuthMode != "off" {
		return errors.New("auth_mode must be dev or off")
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
	if s.Config.AuthMode != "dev" {
		return "", time.Time{}, ErrDevMintDisabled
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", time.Time{}, ErrInvalidToken
	}
	if err := s.Config.Validate(); err != nil {
		return "", time.Time{}, err
	}
	if _, ok := s.Config.AuthorizedUsers[userID]; !ok {
		return "", time.Time{}, ErrNotAllowlisted
	}
	now := s.Now().Unix()
	exp := time.Unix(now, 0).Add(s.Config.AccessTokenTTL).Unix()
	if exp <= now {
		return "", time.Time{}, ErrInvalidToken
	}
	token, err := signHS256(s.Config.JWTSecret, jwtClaims{Subject: userID, Issuer: s.Config.JWTIssuer, Audience: s.Config.JWTAudience, IssuedAt: &now, ExpiresAt: &exp})
	return token, time.Unix(exp, 0), err
}

func (s *Service) UserFromBearer(header string) (string, error) {
	fields := strings.Fields(header)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || len(s.Config.JWTSecret) < 32 {
		return "", ErrUnauthorized
	}
	claims, err := verifyHS256(s.Config.JWTSecret, fields[1])
	if err != nil {
		return "", ErrUnauthorized
	}
	now := s.Now().Unix()
	if claims.Subject == "" || claims.Issuer != s.Config.JWTIssuer || claims.Audience != s.Config.JWTAudience || claims.IssuedAt == nil || claims.ExpiresAt == nil {
		return "", ErrUnauthorized
	}
	if *claims.IssuedAt > now || *claims.ExpiresAt <= now || *claims.ExpiresAt <= *claims.IssuedAt || (claims.NotBefore != nil && *claims.NotBefore > now) {
		return "", ErrUnauthorized
	}
	if _, ok := s.Config.AuthorizedUsers[claims.Subject]; !ok {
		return "", ErrUnauthorized
	}
	return claims.Subject, nil
}
