package authtest

import (
	"crypto/rand"
	"crypto/rsa"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"opus/internal/auth"
)

var (
	keyOnce sync.Once
	key     *rsa.PrivateKey
)

func RSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	keyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		key = k
	})
	return key
}

func Settings() auth.OIDCSettings {
	return auth.OIDCSettings{
		Issuer:             "https://id.example.com",
		Audience:           "https://opus.example.com",
		RequiredPermission: "opus:access",
		JWKSCacheSeconds:   60,
	}
}

func Mint(t *testing.T, claims map[string]any) string {
	t.Helper()
	return MintWithKey(t, RSAKey(t), claims)
}

func MintWithKey(t *testing.T, privateKey *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	if claims == nil {
		claims = map[string]any{}
	}
	now := time.Now().Unix()
	if _, ok := claims["iat"]; !ok {
		claims["iat"] = now
	}
	if _, ok := claims["exp"]; !ok {
		claims["exp"] = now + 3600
	}
	if _, ok := claims["iss"]; !ok {
		claims["iss"] = Settings().Issuer
	}
	if _, ok := claims["aud"]; !ok {
		claims["aud"] = []string{Settings().Audience}
	}
	if _, ok := claims["scope"]; !ok {
		claims["scope"] = "openid profile email offline_access opus:access"
	}
	if _, ok := claims["scp"]; !ok {
		claims["scp"] = []string{"openid", "profile", "email", "offline_access", "opus:access"}
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims(claims))
	if _, ok := token.Header["kid"]; !ok {
		token.Header["kid"] = "test-kid"
	}
	signed, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func Verifier(t *testing.T) auth.StaticKeyTokenVerifier {
	t.Helper()
	return auth.StaticKeyTokenVerifier{
		PublicKey:  &RSAKey(t).PublicKey,
		Settings:   Settings(),
		Algorithms: map[string]struct{}{"RS256": {}},
	}
}

// MemoryIdentities is an in-memory auth.IdentityStore.
type MemoryIdentities struct {
	mu     sync.Mutex
	bySub  map[string]string
	byUser map[string]string
}

func NewMemoryIdentities() *MemoryIdentities {
	return &MemoryIdentities{
		bySub:  make(map[string]string),
		byUser: make(map[string]string),
	}
}

func (m *MemoryIdentities) LookupOIDCIdentity(issuer, subject string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	userID, ok := m.bySub[issuer+"\x00"+subject]
	return userID, ok, nil
}

func (m *MemoryIdentities) BindOIDCIdentity(issuer, subject, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.bySub[issuer+"\x00"+subject]; ok && existing != userID {
		return errConflict("subject already bound to another user")
	}
	if existing, ok := m.byUser[issuer+"\x00"+userID]; ok && existing != subject {
		return errConflict("user already has another subject for this issuer")
	}
	m.bySub[issuer+"\x00"+subject] = userID
	m.byUser[issuer+"\x00"+userID] = subject
	return nil
}

type errConflict string

func (e errConflict) Error() string { return string(e) }

func TestConfig() auth.Config {
	return auth.Config{
		OIDC: Settings(),
		AuthorizedUsers: map[string]struct{}{
			"ada": {},
			"bea": {},
		},
	}
}

func Service(t *testing.T, identities auth.IdentityStore) *auth.Service {
	t.Helper()
	if identities == nil {
		identities = NewMemoryIdentities()
	}
	svc := auth.New(TestConfig(), identities)
	svc.Verifier = Verifier(t)
	return svc
}
