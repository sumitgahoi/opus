package web

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http/httptest"
	"opus/internal/auth"
	"strings"
	"testing"
)

type outageIdentityStore struct{}

func (outageIdentityStore) LookupOIDCIdentity(string, string) (string, bool, error) {
	return "", false, errors.New("password=do-not-log-this")
}
func (outageIdentityStore) BindOIDCIdentity(string, string, string) error { return nil }

type acceptedVerifier struct{}

func (acceptedVerifier) Verify(context.Context, string) (auth.AccessTokenClaims, error) {
	return auth.AccessTokenClaims{Issuer: "https://id.example.com", Subject: "person"}, nil
}

func TestIdentityDatabaseFailureIsUnavailableWithoutSecretLeak(t *testing.T) {
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)
	svc := auth.New(auth.Config{AuthorizedUsers: map[string]struct{}{"ada": {}}}, outageIdentityStore{})
	svc.Verifier = acceptedVerifier{}
	h := New(t.TempDir(), nil, svc).Routes()
	for _, c := range []struct{ method, path string }{{"POST", "/auth/session"}, {"GET", "/snapshot.json"}, {"GET", "/actions"}, {"POST", "/actions"}, {"GET", "/songs/absent"}, {"GET", "/artwork/absent"}} {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Header.Set("Authorization", "Bearer fake")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != 503 {
			t.Fatalf("%s %s = %d", c.method, c.path, res.Code)
		}
		if strings.Contains(res.Body.String(), "do-not-log-this") {
			t.Fatal("response leaked a secret")
		}
	}
	if output.Len() == 0 || strings.Contains(output.String(), "do-not-log-this") {
		t.Fatal("unsafe or missing infrastructure log")
	}
}
func TestInventoryOnlyRejectsAllUserRoutes(t *testing.T) {
	h := New(t.TempDir(), nil, nil).Routes()
	for _, c := range []struct{ method, path string }{{"POST", "/auth/session"}, {"GET", "/snapshot.json"}, {"GET", "/actions"}, {"POST", "/actions"}, {"GET", "/songs/absent"}, {"GET", "/artwork/absent"}} {
		req := httptest.NewRequest(c.method, c.path, nil)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != 401 {
			t.Fatalf("%s %s = %d", c.method, c.path, res.Code)
		}
	}
}
