CREATE TABLE IF NOT EXISTS asset_itunes_ids (
	asset_id        TEXT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
	itunes_track_id BIGINT NOT NULL CHECK (itunes_track_id > 0)
);

CREATE INDEX IF NOT EXISTS asset_itunes_ids_track
	ON asset_itunes_ids (itunes_track_id);

CREATE TABLE IF NOT EXISTS wishlist_items (
	user_id         TEXT NOT NULL,
	itunes_track_id BIGINT NOT NULL,
	title           TEXT NOT NULL,
	artist          TEXT NOT NULL,
	album           TEXT NOT NULL DEFAULT '',
	artwork_url     TEXT NOT NULL DEFAULT '',
	preview_url     TEXT NOT NULL DEFAULT '',
	track_view_url  TEXT NOT NULL,
	region          TEXT NOT NULL DEFAULT 'IN',
	duration_ms     BIGINT NOT NULL DEFAULT 0,
	created_at_ms   BIGINT NOT NULL,
	PRIMARY KEY (user_id, itunes_track_id)
);

CREATE INDEX IF NOT EXISTS wishlist_items_user_created
	ON wishlist_items (user_id, created_at_ms DESC, itunes_track_id DESC);

CREATE INDEX IF NOT EXISTS wishlist_items_track_id
	ON wishlist_items (itunes_track_id);

CREATE TABLE IF NOT EXISTS wishlist_ops (
	user_id         TEXT NOT NULL,
	op_id           TEXT NOT NULL,
	itunes_track_id BIGINT NOT NULL,
	op              TEXT NOT NULL CHECK (op IN ('put', 'delete')),
	received_at_ms  BIGINT NOT NULL,
	PRIMARY KEY (user_id, op_id)
);
