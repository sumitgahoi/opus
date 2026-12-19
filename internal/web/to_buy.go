package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const toBuyCSRFCookieName = "opus_to_buy_csrf"

type toBuyRow struct {
	UserID      string
	TrackID     int64
	Title       string
	Artist      string
	Album       string
	ArtworkURL  string
	MusicAppURL template.URL
	WebURL      string
}

type toBuyPageData struct {
	Items         []toBuyRow
	Users         []string
	SelectedUser  string
	ShowUserBadge bool
	Scanning      bool
	ScanError     string
	CSRFToken     string
}

var toBuyTemplate = template.Must(template.New("to-buy").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Scanning}}<meta http-equiv="refresh" content="2">{{end}}
<title>To Buy — Opus</title>
<style>
:root { color-scheme: light dark; }
body { font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", sans-serif; max-width: 780px; margin: 2rem auto; padding: 0 1rem; line-height: 1.4; }
header { display: flex; flex-wrap: wrap; gap: 1rem; align-items: center; justify-content: space-between; margin-bottom: 1.25rem; }
h1 { margin: 0; font-size: 1.6rem; }
.meta { opacity: 0.7; font-size: 0.9rem; }
.banner { padding: 0.75rem 1rem; border-radius: 10px; margin-bottom: 1rem; font-size: 0.95rem; }
.banner.running { background: rgba(0, 122, 255, 0.14); }
.banner.error { background: rgba(255, 59, 48, 0.16); }
.filters { display: flex; gap: 0.5rem; margin-bottom: 1rem; flex-wrap: wrap; }
.filters a { text-decoration: none; padding: 0.25rem 0.65rem; border-radius: 999px; border: 1px solid currentColor; opacity: 0.75; }
.filters a.active { opacity: 1; font-weight: 600; }
ul { list-style: none; padding: 0; margin: 0; }
li { display: flex; align-items: center; gap: 0.9rem; padding: 0.75rem 0; border-bottom: 1px solid rgba(128,128,128,0.22); }
img { width: 52px; height: 52px; border-radius: 8px; object-fit: cover; flex-shrink: 0; background: rgba(128,128,128,0.15); }
.placeholder { width: 52px; height: 52px; border-radius: 8px; flex-shrink: 0; background: rgba(128,128,128,0.15); }
.info { flex: 1; min-width: 0; }
.title { font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sub { opacity: 0.72; font-size: 0.9rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.actions { display: flex; align-items: center; gap: 0.5rem; flex-shrink: 0; }
button, .btn { font: inherit; font-size: 0.88rem; padding: 0.42rem 0.8rem; border-radius: 8px; border: 1px solid rgba(128,128,128,0.35); background: transparent; color: inherit; cursor: pointer; text-decoration: none; }
.btn.primary { background: #c2185b; border-color: #c2185b; color: #fff; font-weight: 600; }
button:disabled { opacity: 0.5; cursor: default; }
</style>
</head>
<body>
<header>
  <div>
    <h1>To Buy</h1>
    <div class="meta">{{len .Items}} song{{if ne (len .Items) 1}}s{{end}}</div>
  </div>
  <form method="POST" action="/to-buy/rescan">
    <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
    {{if .SelectedUser}}<input type="hidden" name="user" value="{{.SelectedUser}}">{{end}}
    <button type="submit"{{if .Scanning}} disabled{{end}}>{{if .Scanning}}Rescanning…{{else}}Rescan Library{{end}}</button>
  </form>
</header>

{{if .Scanning}}
<div class="banner running">Rescanning library… This page will refresh automatically.</div>
{{else if .ScanError}}
<div class="banner error">Last rescan failed: {{.ScanError}}</div>
{{end}}

{{if gt (len .Users) 1}}
<nav class="filters">
  <a href="/to-buy"{{if eq .SelectedUser ""}} class="active"{{end}}>All</a>
  {{range .Users}}
  <a href="/to-buy?user={{.}}"{{if eq $.SelectedUser .}} class="active"{{end}}>{{.}}</a>
  {{end}}
</nav>
{{end}}

{{if not .Items}}
<p class="meta">No songs to buy right now.</p>
{{else}}
<ul>
{{range .Items}}
  <li>
    {{if .ArtworkURL}}<img src="{{.ArtworkURL}}" alt="">{{else}}<div class="placeholder"></div>{{end}}
    <div class="info">
      <div class="title">{{.Title}}</div>
      <div class="sub">{{.Artist}}{{if .Album}} · {{.Album}}{{end}}{{if $.ShowUserBadge}} · {{.UserID}}{{end}}</div>
    </div>
    <div class="actions">
      <a class="btn primary" href="{{.MusicAppURL}}">Buy in Music</a>
      <a class="btn" href="{{.WebURL}}" target="_blank" rel="noopener noreferrer">Web</a>
      <form method="POST" action="/to-buy/remove">
        <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}">
        <input type="hidden" name="user" value="{{.UserID}}">
        <input type="hidden" name="trackId" value="{{.TrackID}}">
        {{if $.SelectedUser}}<input type="hidden" name="filterUser" value="{{$.SelectedUser}}">{{end}}
        <button type="submit">Remove</button>
      </form>
    </div>
  </li>
{{end}}
</ul>
{{end}}
</body>
</html>`))

func (h *Handler) scanStatus() (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.scanning, h.scanErr
}

func isValidCSRFToken(tok string) bool {
	if len(tok) != 64 {
		return false
	}
	_, err := hex.DecodeString(tok)
	return err == nil
}

func ensureToBuyCSRFCookie(w http.ResponseWriter, r *http.Request) (string, error) {
	if c, err := r.Cookie(toBuyCSRFCookieName); err == nil && isValidCSRFToken(c.Value) {
		return c.Value, nil
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(raw[:])
	http.SetCookie(w, &http.Cookie{
		Name:     toBuyCSRFCookieName,
		Value:    tok,
		Path:     "/to-buy",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	})
	return tok, nil
}

func verifyToBuyMutationOriginAndCSRF(r *http.Request) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && sfs != "same-origin" {
		return false
	}
	originRaw := strings.TrimSpace(r.Header.Get("Origin"))
	if originRaw == "" {
		return false
	}
	origin, err := url.Parse(originRaw)
	if err != nil || origin.Host == "" || !strings.EqualFold(origin.Host, r.Host) {
		return false
	}
	cookie, err := r.Cookie(toBuyCSRFCookieName)
	if err != nil || !isValidCSRFToken(cookie.Value) {
		return false
	}
	formTok := r.FormValue("csrf_token")
	if !isValidCSRFToken(formTok) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(formTok)) == 1
}

func musicAppURL(raw string) template.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	u.Scheme = "itmss"
	q := u.Query()
	if q.Get("app") == "" {
		q.Set("app", "itunes")
	}
	u.RawQuery = q.Encode()
	return template.URL(u.String())
}

func toBuyRedirectTarget(userFilter string) string {
	u := strings.TrimSpace(userFilter)
	if u == "" {
		return "/to-buy"
	}
	return "/to-buy?user=" + url.QueryEscape(u)
}

func (h *Handler) toBuyPage(w http.ResponseWriter, r *http.Request) {
	selectedUser := strings.TrimSpace(r.URL.Query().Get("user"))
	scanning, scanErr := h.scanStatus()
	if h.toBuyHoldBetweenReads != nil {
		h.toBuyHoldBetweenReads()
	}
	items, users, err := h.Store.ListAllWishlist(selectedUser)
	if err != nil {
		log.Printf("to-buy list: %v", err)
		http.Error(w, "wishlist could not be read", http.StatusInternalServerError)
		return
	}
	tok, err := ensureToBuyCSRFCookie(w, r)
	if err != nil {
		http.Error(w, "csrf token error", http.StatusInternalServerError)
		return
	}
	rows := make([]toBuyRow, 0, len(items))
	for _, it := range items {
		rows = append(rows, toBuyRow{
			UserID:      it.UserID,
			TrackID:     it.ItunesTrackID,
			Title:       it.Title,
			Artist:      it.Artist,
			Album:       it.Album,
			ArtworkURL:  it.ArtworkURL,
			MusicAppURL: musicAppURL(it.TrackViewURL),
			WebURL:      it.TrackViewURL,
		})
	}
	data := toBuyPageData{
		Items:         rows,
		Users:         users,
		SelectedUser:  selectedUser,
		ShowUserBadge: selectedUser == "" && len(users) > 1,
		Scanning:      scanning,
		CSRFToken:     tok,
	}
	if !scanning && scanErr != nil {
		data.ScanError = scanErr.Error()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = toBuyTemplate.Execute(w, data)
}

func (h *Handler) toBuyRemove(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || !verifyToBuyMutationOriginAndCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	trackID, err := strconv.ParseInt(r.FormValue("trackId"), 10, 64)
	user := strings.TrimSpace(r.FormValue("user"))
	if err != nil || trackID <= 0 || user == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if err := h.Store.RemoveWishlistOperator(user, trackID); err != nil {
		log.Printf("to-buy remove: %v", err)
		http.Error(w, "could not remove item", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, toBuyRedirectTarget(r.FormValue("filterUser")), http.StatusSeeOther)
}

func (h *Handler) toBuyRescan(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || !verifyToBuyMutationOriginAndCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	h.trigger()
	http.Redirect(w, r, toBuyRedirectTarget(r.FormValue("user")), http.StatusSeeOther)
}
