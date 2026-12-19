package inventory

import (
	"database/sql"
	"errors"
	"net/url"
	"sort"
	"strings"
)

var (
	ErrOpConflict      = errors.New("operation conflict")
	ErrInvalidWishlist = errors.New("invalid wishlist item")
)

type WishlistItem struct {
	UserID        string `json:"-"`
	ItunesTrackID int64  `json:"itunesTrackId"`
	Title         string `json:"title"`
	Artist        string `json:"artist"`
	Album         string `json:"album"`
	ArtworkURL    string `json:"artworkUrl"`
	PreviewURL    string `json:"previewUrl"`
	TrackViewURL  string `json:"trackViewUrl"`
	Region        string `json:"region"`
	DurationMs    int64  `json:"durationMs"`
	CreatedAtMs   int64  `json:"createdAtMs"`
}

type WishlistPutInput struct {
	OpID          string
	ItunesTrackID int64
	Title         string
	Artist        string
	Album         string
	ArtworkURL    string
	PreviewURL    string
	TrackViewURL  string
	Region        string
	DurationMs    int64
}

type WishlistPutResult struct {
	AlreadyOwned bool          `json:"alreadyOwned"`
	Item         *WishlistItem `json:"item,omitempty"`
}

func validateAppleURL(raw string, allowHosts func(string) bool, required bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if required {
			return "", ErrInvalidWishlist
		}
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", ErrInvalidWishlist
	}
	if !allowHosts(strings.ToLower(u.Hostname())) {
		return "", ErrInvalidWishlist
	}
	return u.String(), nil
}

func isStoreViewHost(h string) bool {
	return h == "music.apple.com" || h == "itunes.apple.com"
}

func isArtworkHost(h string) bool {
	return h == "mzstatic.com" || strings.HasSuffix(h, ".mzstatic.com")
}

func isPreviewHost(h string) bool {
	return isArtworkHost(h) || h == "apple.com" || strings.HasSuffix(h, ".apple.com")
}

func normalizeRegion(raw string) (string, error) {
	r := strings.ToUpper(strings.TrimSpace(raw))
	if r == "" {
		return "IN", nil
	}
	if len(r) != 2 || r[0] < 'A' || r[0] > 'Z' || r[1] < 'A' || r[1] > 'Z' {
		return "", ErrInvalidWishlist
	}
	return r, nil
}

func (s *Store) ListWishlist(userID string) ([]WishlistItem, error) {
	if err := validateUserID(userID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
		SELECT user_id, itunes_track_id, title, artist, album, artwork_url, preview_url, track_view_url, region, duration_ms, created_at_ms
		FROM wishlist_items
		WHERE user_id = $1
		ORDER BY created_at_ms DESC, itunes_track_id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WishlistItem{}
	for rows.Next() {
		var item WishlistItem
		if err := rows.Scan(&item.UserID, &item.ItunesTrackID, &item.Title, &item.Artist, &item.Album, &item.ArtworkURL, &item.PreviewURL, &item.TrackViewURL, &item.Region, &item.DurationMs, &item.CreatedAtMs); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListAllWishlist(userFilter string) ([]WishlistItem, []string, error) {
	userRows, err := s.db.Query(`SELECT DISTINCT user_id FROM wishlist_items ORDER BY user_id ASC`)
	if err != nil {
		return nil, nil, err
	}
	var users []string
	for userRows.Next() {
		var u string
		if err := userRows.Scan(&u); err != nil {
			userRows.Close()
			return nil, nil, err
		}
		users = append(users, u)
	}
	if err := userRows.Err(); err != nil {
		userRows.Close()
		return nil, nil, err
	}
	userRows.Close()

	var rows *sql.Rows
	if strings.TrimSpace(userFilter) != "" {
		rows, err = s.db.Query(`
			SELECT user_id, itunes_track_id, title, artist, album, artwork_url, preview_url, track_view_url, region, duration_ms, created_at_ms
			FROM wishlist_items
			WHERE user_id = $1
			ORDER BY created_at_ms DESC, itunes_track_id DESC`, userFilter)
	} else {
		rows, err = s.db.Query(`
			SELECT user_id, itunes_track_id, title, artist, album, artwork_url, preview_url, track_view_url, region, duration_ms, created_at_ms
			FROM wishlist_items
			ORDER BY created_at_ms DESC, itunes_track_id DESC`)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := []WishlistItem{}
	for rows.Next() {
		var item WishlistItem
		if err := rows.Scan(&item.UserID, &item.ItunesTrackID, &item.Title, &item.Artist, &item.Album, &item.ArtworkURL, &item.PreviewURL, &item.TrackViewURL, &item.Region, &item.DurationMs, &item.CreatedAtMs); err != nil {
			return nil, nil, err
		}
		items = append(items, item)
	}
	return items, users, rows.Err()
}

func (s *Store) PutWishlist(userID string, in WishlistPutInput) (WishlistPutResult, error) {
	if err := validateUserID(userID); err != nil {
		return WishlistPutResult{}, err
	}
	if err := validateActionID(in.OpID); err != nil || in.ItunesTrackID <= 0 || in.DurationMs < 0 {
		return WishlistPutResult{}, ErrInvalidWishlist
	}
	title := strings.TrimSpace(in.Title)
	artist := strings.TrimSpace(in.Artist)
	album := strings.TrimSpace(in.Album)
	if title == "" || artist == "" || len(title) > 500 || len(artist) > 500 || len(album) > 500 {
		return WishlistPutResult{}, ErrInvalidWishlist
	}
	trackViewURL, err := validateAppleURL(in.TrackViewURL, isStoreViewHost, true)
	if err != nil {
		return WishlistPutResult{}, err
	}
	artworkURL, err := validateAppleURL(in.ArtworkURL, isArtworkHost, false)
	if err != nil {
		return WishlistPutResult{}, err
	}
	previewURL, err := validateAppleURL(in.PreviewURL, isPreviewHost, false)
	if err != nil {
		return WishlistPutResult{}, err
	}
	region, err := normalizeRegion(in.Region)
	if err != nil {
		return WishlistPutResult{}, err
	}

	tx, err := s.beginWrite()
	if err != nil {
		return WishlistPutResult{}, err
	}
	defer tx.Rollback()

	var existingTrack int64
	var existingOp string
	err = tx.QueryRow(`SELECT itunes_track_id, op FROM wishlist_ops WHERE user_id = $1 AND op_id = $2`, userID, in.OpID).
		Scan(&existingTrack, &existingOp)
	if err == nil {
		if existingTrack != in.ItunesTrackID || existingOp != "put" {
			return WishlistPutResult{}, ErrOpConflict
		}
		owned, err := isTrackOwned(tx, in.ItunesTrackID)
		if err != nil {
			return WishlistPutResult{}, err
		}
		item, err := loadWishlistItem(tx, userID, in.ItunesTrackID)
		if err != nil {
			return WishlistPutResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return WishlistPutResult{}, err
		}
		return WishlistPutResult{AlreadyOwned: owned, Item: item}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return WishlistPutResult{}, err
	}

	now := s.nowMS()
	if _, err := tx.Exec(`
		INSERT INTO wishlist_ops (user_id, op_id, itunes_track_id, op, received_at_ms)
		VALUES ($1, $2, $3, 'put', $4)`,
		userID, in.OpID, in.ItunesTrackID, now); err != nil {
		return WishlistPutResult{}, err
	}

	owned, err := isTrackOwned(tx, in.ItunesTrackID)
	if err != nil {
		return WishlistPutResult{}, err
	}
	if owned {
		if _, err := tx.Exec(`DELETE FROM wishlist_items WHERE user_id = $1 AND itunes_track_id = $2`, userID, in.ItunesTrackID); err != nil {
			return WishlistPutResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return WishlistPutResult{}, err
		}
		return WishlistPutResult{AlreadyOwned: true}, nil
	}

	var stored WishlistItem
	err = tx.QueryRow(`
		INSERT INTO wishlist_items (
			user_id, itunes_track_id, title, artist, album, artwork_url, preview_url, track_view_url, region, duration_ms, created_at_ms
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (user_id, itunes_track_id) DO UPDATE SET
			title = EXCLUDED.title,
			artist = EXCLUDED.artist,
			album = EXCLUDED.album,
			artwork_url = EXCLUDED.artwork_url,
			preview_url = EXCLUDED.preview_url,
			track_view_url = EXCLUDED.track_view_url,
			region = EXCLUDED.region,
			duration_ms = EXCLUDED.duration_ms
		RETURNING user_id, itunes_track_id, title, artist, album, artwork_url, preview_url, track_view_url, region, duration_ms, created_at_ms`,
		userID, in.ItunesTrackID, title, artist, album, artworkURL, previewURL, trackViewURL, region, in.DurationMs, now).
		Scan(&stored.UserID, &stored.ItunesTrackID, &stored.Title, &stored.Artist, &stored.Album, &stored.ArtworkURL, &stored.PreviewURL, &stored.TrackViewURL, &stored.Region, &stored.DurationMs, &stored.CreatedAtMs)
	if err != nil {
		return WishlistPutResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return WishlistPutResult{}, err
	}
	return WishlistPutResult{AlreadyOwned: false, Item: &stored}, nil
}

func (s *Store) DeleteWishlist(userID, opID string, trackID int64) error {
	if err := validateUserID(userID); err != nil {
		return err
	}
	if err := validateActionID(opID); err != nil || trackID <= 0 {
		return ErrInvalidWishlist
	}
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var existingTrack int64
	var existingOp string
	err = tx.QueryRow(`SELECT itunes_track_id, op FROM wishlist_ops WHERE user_id = $1 AND op_id = $2`, userID, opID).
		Scan(&existingTrack, &existingOp)
	if err == nil {
		if existingTrack != trackID || existingOp != "delete" {
			return ErrOpConflict
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO wishlist_ops (user_id, op_id, itunes_track_id, op, received_at_ms)
		VALUES ($1, $2, $3, 'delete', $4)`,
		userID, opID, trackID, s.nowMS()); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM wishlist_items WHERE user_id = $1 AND itunes_track_id = $2`, userID, trackID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RemoveWishlistOperator(userID string, trackID int64) error {
	if strings.TrimSpace(userID) == "" || trackID <= 0 {
		return ErrInvalidWishlist
	}
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM wishlist_items WHERE user_id = $1 AND itunes_track_id = $2`, userID, trackID); err != nil {
		return err
	}
	return tx.Commit()
}

func isTrackOwned(tx *sql.Tx, trackID int64) (bool, error) {
	var one int
	err := tx.QueryRow(`
		SELECT 1
		FROM asset_itunes_ids ai
		JOIN locations l ON l.asset_id = ai.asset_id AND l.present = 1
		WHERE ai.itunes_track_id = $1
		LIMIT 1`, trackID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func loadWishlistItem(tx *sql.Tx, userID string, trackID int64) (*WishlistItem, error) {
	var item WishlistItem
	err := tx.QueryRow(`
		SELECT user_id, itunes_track_id, title, artist, album, artwork_url, preview_url, track_view_url, region, duration_ms, created_at_ms
		FROM wishlist_items
		WHERE user_id = $1 AND itunes_track_id = $2`, userID, trackID).
		Scan(&item.UserID, &item.ItunesTrackID, &item.Title, &item.Artist, &item.Album, &item.ArtworkURL, &item.PreviewURL, &item.TrackViewURL, &item.Region, &item.DurationMs, &item.CreatedAtMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func fulfillWishlist(tx *sql.Tx, before, after map[string]deviceView) error {
	seen := map[int64]struct{}{}
	for id, next := range after {
		if !next.available {
			continue
		}
		nextTrack := extractItunesTrackID(next.metadata)
		if nextTrack <= 0 {
			continue
		}
		prev, had := before[id]
		if !had || !prev.available || extractItunesTrackID(prev.metadata) != nextTrack {
			seen[nextTrack] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	trackIDs := make([]int64, 0, len(seen))
	for id := range seen {
		trackIDs = append(trackIDs, id)
	}
	sort.Slice(trackIDs, func(i, j int) bool { return trackIDs[i] < trackIDs[j] })
	const batchSize = 1000
	for start := 0; start < len(trackIDs); start += batchSize {
		end := start + batchSize
		if end > len(trackIDs) {
			end = len(trackIDs)
		}
		if _, err := tx.Exec(`DELETE FROM wishlist_items WHERE itunes_track_id = ANY($1)`, trackIDs[start:end]); err != nil {
			return err
		}
	}
	return nil
}
