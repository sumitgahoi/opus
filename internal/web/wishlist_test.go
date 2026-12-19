package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"opus/internal/auth"
	"opus/internal/authtest"
	"opus/internal/inventory"
	"opus/internal/testdb"
)

func TestWishlistRoutesAuthIsolationAndIdempotency(t *testing.T) {
	store, err := inventory.Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	settings := authtest.Settings()
	authSvc := auth.New(auth.Config{
		OIDC:            settings,
		AuthorizedUsers: map[string]struct{}{"ada": {}, "bea": {}},
	}, store)
	authSvc.Verifier = authtest.Verifier(t)
	if err := store.BindOIDCIdentity(settings.Issuer, "sub-ada", "ada"); err != nil {
		t.Fatalf("bind ada: %v", err)
	}
	if err := store.BindOIDCIdentity(settings.Issuer, "sub-bea", "bea"); err != nil {
		t.Fatalf("bind bea: %v", err)
	}
	tokAda := authtest.Mint(t, map[string]any{"sub": "sub-ada"})
	tokBea := authtest.Mint(t, map[string]any{"sub": "sub-bea"})

	srv := httptest.NewServer(New(t.TempDir(), store, authSvc).Routes())
	defer srv.Close()

	// Unauthenticated request gets 401.
	resp, err := http.Get(srv.URL + "/wishlist")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth GET /wishlist = %v, %v; want 401", resp, err)
	}
	_ = resp.Body.Close()

	putBody := `{"title":"Kabira","artist":"Arijit Singh","album":"YJHD","artworkUrl":"https://is1-ssl.mzstatic.com/a.jpg","previewUrl":"https://audio-ssl.itunes.apple.com/p.m4a","trackViewUrl":"https://music.apple.com/in/album/kabira/1?i=10","region":"IN","durationMs":200000}`
	doReq := func(method, path, token, opID, body string) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if opID != "" {
			req.Header.Set("X-Wishlist-Op-Id", opID)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return r
	}

	// Missing op id -> 400.
	r := doReq(http.MethodPut, "/wishlist/10", tokAda, "", putBody)
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing op id = %d; want 400", r.StatusCode)
	}
	_ = r.Body.Close()

	// Non-Apple URL -> 400.
	badBody := `{"title":"Kabira","artist":"Arijit","trackViewUrl":"https://evil.example/track"}`
	r = doReq(http.MethodPut, "/wishlist/10", tokAda, "op-bad", badBody)
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad url = %d; want 400", r.StatusCode)
	}
	_ = r.Body.Close()

	// Valid PUT for ada.
	r = doReq(http.MethodPut, "/wishlist/10", tokAda, "op-1", putBody)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("PUT = %d; want 200", r.StatusCode)
	}
	_ = r.Body.Close()

	// Bea cannot see ada's item.
	r = doReq(http.MethodGet, "/wishlist", tokBea, "", "")
	var beaDoc struct{ Items []inventory.WishlistItem }
	_ = json.NewDecoder(r.Body).Decode(&beaDoc)
	_ = r.Body.Close()
	if len(beaDoc.Items) != 0 {
		t.Fatalf("bea saw items: %+v", beaDoc.Items)
	}

	// Reusing op-1 with DELETE -> 409.
	r = doReq(http.MethodDelete, "/wishlist/10", tokAda, "op-1", "")
	if r.StatusCode != http.StatusConflict {
		t.Fatalf("conflict = %d; want 409", r.StatusCode)
	}
	_ = r.Body.Close()

	// Valid DELETE with op-2 -> 204.
	r = doReq(http.MethodDelete, "/wishlist/10", tokAda, "op-2", "")
	if r.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE = %d; want 204", r.StatusCode)
	}
	_ = r.Body.Close()
}
