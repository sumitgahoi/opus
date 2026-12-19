package web

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"opus/internal/inventory"
	"opus/internal/testdb"
)

func extractCSRFToken(t *testing.T, body string) string {
	t.Helper()
	re := regexp.MustCompile(`name="csrf_token" value="([0-9a-f]{64})"`)
	m := re.FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("csrf token not found in HTML:\n%s", body)
	}
	return m[1]
}

func TestToBuyPageCSRFAndAsyncRescanStatus(t *testing.T) {
	store, err := inventory.Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	_, err = store.PutWishlist("ada", inventory.WishlistPutInput{
		OpID:          "op-1",
		ItunesTrackID: 901,
		Title:         `<script>alert("x")</script> & Song`,
		Artist:        "Artist",
		Album:         "Album",
		TrackViewURL:  "https://music.apple.com/in/album/test/1?i=901",
		Region:        "IN",
	})
	if err != nil {
		t.Fatalf("PutWishlist: %v", err)
	}

	h := New(t.TempDir(), store, nil)
	blockScan := make(chan struct{})
	var scanErr error
	h.scan = func(root string, st *inventory.Store) error {
		<-blockScan
		return scanErr
	}

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// GET /to-buy renders escaped title, itmss:// link, and sets CSRF cookie.
	resp, err := noRedirect.Get(srv.URL + "/to-buy")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /to-buy = %v, %v", resp, err)
	}
	rawBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	html := string(rawBody)
	if strings.Contains(html, "<script>alert") {
		t.Fatal("HTML did not escape title")
	}
	if !strings.Contains(html, "itmss://music.apple.com/in/album/test/1?app=itunes&amp;i=901") &&
		!strings.Contains(html, "itmss://music.apple.com/in/album/test/1?i=901&amp;app=itunes") {
		t.Fatalf("missing itmss link in HTML:\n%s", html)
	}
	var csrfCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "opus_to_buy_csrf" {
			csrfCookie = c
		}
	}
	if csrfCookie == nil || !csrfCookie.HttpOnly || csrfCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("invalid CSRF cookie: %+v", csrfCookie)
	}
	token := extractCSRFToken(t, html)

	postForm := func(path string, vals url.Values, origin, fetchSite string, cookie *http.Cookie) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if fetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", fetchSite)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		r, err := noRedirect.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		return r
	}

	// Reject cross-site, missing origin, wrong origin, wrong CSRF token.
	validRemove := url.Values{"user": {"ada"}, "trackId": {"901"}, "csrf_token": {token}}
	for name, r := range map[string]*http.Response{
		"cross-site":     postForm("/to-buy/remove", validRemove, srv.URL, "cross-site", csrfCookie),
		"missing-origin": postForm("/to-buy/remove", validRemove, "", "same-origin", csrfCookie),
		"wrong-origin":   postForm("/to-buy/remove", validRemove, "http://evil.example", "same-origin", csrfCookie),
		"bad-token":      postForm("/to-buy/remove", url.Values{"user": {"ada"}, "trackId": {"901"}, "csrf_token": {strings.Repeat("0", 64)}}, srv.URL, "same-origin", csrfCookie),
	} {
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("%s = %d; want 403", name, r.StatusCode)
		}
		_ = r.Body.Close()
	}

	// Valid POST /to-buy/rescan starts async scan and redirects 303.
	r := postForm("/to-buy/rescan", url.Values{"csrf_token": {token}}, "http://"+u.Host, "same-origin", csrfCookie)
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("rescan status = %d; want 303", r.StatusCode)
	}
	_ = r.Body.Close()

	// While blocked, GET /to-buy shows running banner and meta refresh.
	resp, _ = noRedirect.Get(srv.URL + "/to-buy")
	rawBody, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(rawBody), "Rescanning library") || !strings.Contains(string(rawBody), `http-equiv="refresh"`) {
		t.Fatalf("expected running banner & refresh:\n%s", string(rawBody))
	}

	// Unblock with error -> visible failure banner, no auto-refresh.
	scanErr = errors.New("nas offline")
	close(blockScan)
	_ = h.waitForScan()
	resp, _ = noRedirect.Get(srv.URL + "/to-buy")
	rawBody, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(rawBody), "Last rescan failed") || strings.Contains(string(rawBody), `http-equiv="refresh"`) {
		t.Fatalf("expected failure banner without refresh:\n%s", string(rawBody))
	}

	// Valid POST /to-buy/remove deletes item and redirects 303.
	r = postForm("/to-buy/remove", validRemove, "http://"+u.Host, "same-origin", csrfCookie)
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("remove status = %d; want 303", r.StatusCode)
	}
	_ = r.Body.Close()
	items, _ := store.ListWishlist("ada")
	if len(items) != 0 {
		t.Fatalf("expected empty wishlist after remove, got %+v", items)
	}
}

func TestToBuyPageKeepsRefreshWhenScanFinishesBetweenStatusAndList(t *testing.T) {
	store, err := inventory.Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	_, err = store.PutWishlist("ada", inventory.WishlistPutInput{
		OpID:          "op-race",
		ItunesTrackID: 901,
		Title:         "Purchased Song",
		Artist:        "Artist",
		TrackViewURL:  "https://music.apple.com/in/album/test/1?i=901",
		Region:        "IN",
	})
	if err != nil {
		t.Fatalf("PutWishlist: %v", err)
	}

	h := New(t.TempDir(), store, nil)
	blockScan := make(chan struct{})
	h.scan = func(root string, st *inventory.Store) error {
		<-blockScan
		return st.Apply("", []inventory.Observation{{
			Path: "purchased.m4a", ContentID: "c-901", Size: 500,
			Metadata: `{"title":"Purchased Song","artists":["Artist"],"itunesTrackId":901}`,
		}})
	}

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := noRedirect.Get(srv.URL + "/to-buy")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /to-buy = %v, %v", resp, err)
	}
	rawBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	token := extractCSRFToken(t, string(rawBody))
	var csrfCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "opus_to_buy_csrf" {
			csrfCookie = c
		}
	}
	if csrfCookie == nil {
		t.Fatal("missing CSRF cookie")
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/to-buy/rescan", strings.NewReader(url.Values{"csrf_token": {token}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+u.Host)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(csrfCookie)
	r, err := noRedirect.Do(req)
	if err != nil || r.StatusCode != http.StatusSeeOther {
		t.Fatalf("rescan = %v, %v", r, err)
	}
	_ = r.Body.Close()

	h.toBuyHoldBetweenReads = func() {
		close(blockScan)
		if err := h.waitForScan(); err != nil {
			t.Errorf("scan: %v", err)
		}
		h.toBuyHoldBetweenReads = nil
	}

	resp, err = noRedirect.Get(srv.URL + "/to-buy")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /to-buy during finish = %v, %v", resp, err)
	}
	rawBody, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	html := string(rawBody)
	if !strings.Contains(html, `http-equiv="refresh"`) {
		t.Fatalf("completed status was paired with a pre-scan page; missing auto-refresh:\n%s", html)
	}
	if strings.Contains(html, "Purchased Song") {
		t.Fatalf("list was read before scan fulfillment:\n%s", html)
	}

	resp, err = noRedirect.Get(srv.URL + "/to-buy")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /to-buy after scan = %v, %v", resp, err)
	}
	rawBody, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	html = string(rawBody)
	if strings.Contains(html, "Purchased Song") || strings.Contains(html, `http-equiv="refresh"`) {
		t.Fatalf("expected fulfilled list without refresh after scan:\n%s", html)
	}
}
