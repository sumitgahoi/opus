package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type jwtHeader struct {
	Kid string `json:"kid"`
	Alg string `json:"alg"`
}

type jwtClaims map[string]any

func parseJWT(token string) (header jwtHeader, claims jwtClaims, signed, sig []byte, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return jwtHeader{}, nil, nil, nil, errors.New("jwt: malformed")
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return jwtHeader{}, nil, nil, nil, fmt.Errorf("jwt header: %w", err)
	}
	if err := json.Unmarshal(hb, &header); err != nil {
		return jwtHeader{}, nil, nil, nil, fmt.Errorf("jwt header: %w", err)
	}
	cb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return jwtHeader{}, nil, nil, nil, fmt.Errorf("jwt claims: %w", err)
	}
	if err := json.Unmarshal(cb, &claims); err != nil {
		return jwtHeader{}, nil, nil, nil, fmt.Errorf("jwt claims: %w", err)
	}
	sig, err = base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return jwtHeader{}, nil, nil, nil, fmt.Errorf("jwt sig: %w", err)
	}
	signed = []byte(parts[0] + "." + parts[1])
	return header, claims, signed, sig, nil
}

func signHS256(secret []byte, claims map[string]any) (string, error) {
	hb, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	header := base64.RawURLEncoding.EncodeToString(hb)
	payload := base64.RawURLEncoding.EncodeToString(cb)
	signed := header + "." + payload
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signed))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signed + "." + sig, nil
}

func verifyHS256(secret []byte, token string) (jwtClaims, error) {
	header, claims, signed, sig, err := parseJWT(token)
	if err != nil {
		return nil, err
	}
	if header.Alg != "HS256" {
		return nil, errors.New("jwt: unexpected alg")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(signed)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, errors.New("jwt: bad signature")
	}
	return claims, nil
}

func claimString(claims jwtClaims, key string) string {
	v, ok := claims[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func claimTime(claims jwtClaims, key string) (time.Time, bool) {
	v, ok := claims[key]
	if !ok || v == nil {
		return time.Time{}, false
	}
	switch t := v.(type) {
	case float64:
		return time.Unix(int64(t), 0), true
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			return time.Time{}, false
		}
		return time.Unix(n, 0), true
	default:
		return time.Time{}, false
	}
}
