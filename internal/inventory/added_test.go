package inventory

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestAddedAtMsIsSetOnce(t *testing.T) {
	s := newStore(t)
	var clock int64 = 1_700_000_000_000
	s.now = func() int64 { return clock }

	apply(t, s, "/music", Observation{Path: "song.mp3", ContentID: "alpha", Size: 3})
	first := mustBootstrap(t, s, "ada")
	if first.Songs[0].AddedAtMs != clock {
		t.Fatalf("addedAtMs = %d, want %d", first.Songs[0].AddedAtMs, clock)
	}
	added := first.Songs[0].AddedAtMs

	clock = 1_700_000_100_000
	apply(t, s, "/music", Observation{Path: "song.mp3", ContentID: "alpha", Size: 3, Metadata: `{"title":"A"}`})
	apply(t, s, "/music")
	apply(t, s, "/music", Observation{Path: "elsewhere.mp3", ContentID: "alpha", Size: 3, Metadata: `{"title":"A"}`})

	again := mustBootstrap(t, s, "ada")
	if again.Songs[0].AddedAtMs != added {
		t.Fatalf("addedAtMs changed to %d", again.Songs[0].AddedAtMs)
	}

	actions, err := s.ActionsAfter("ada", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) < 2 {
		t.Fatalf("actions = %+v", actions)
	}
	for _, action := range actions {
		if action.Type != "song_upsert" {
			continue
		}
		var body songUpsertBody
		if err := json.Unmarshal(action.Payload, &body); err != nil {
			t.Fatal(err)
		}
		if body.AddedAtMs != added {
			t.Fatalf("upsert addedAtMs = %d, want %d in %s", body.AddedAtMs, added, action.Payload)
		}
	}
}

func TestSchemaMigratesAddedAtMs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		PRAGMA foreign_keys = ON;
		CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE assets (
			id TEXT PRIMARY KEY,
			content_id TEXT NOT NULL UNIQUE,
			size INTEGER NOT NULL,
			metadata TEXT NOT NULL DEFAULT '{}',
			artwork_hash TEXT,
			artwork_mime TEXT,
			store_checked INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE locations (
			id INTEGER PRIMARY KEY,
			asset_id TEXT NOT NULL REFERENCES assets(id),
			path TEXT NOT NULL,
			present INTEGER NOT NULL CHECK (present IN (0, 1)),
			mtime_ns INTEGER NOT NULL DEFAULT 0,
			UNIQUE (asset_id, path)
		);
		CREATE TABLE library_state (
			singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
			library_id TEXT NOT NULL
		);
		CREATE TABLE actions (
			seq INTEGER PRIMARY KEY,
			action_id TEXT NOT NULL UNIQUE,
			user_id TEXT,
			device_id TEXT,
			song_id TEXT NOT NULL REFERENCES assets(id),
			action_type TEXT NOT NULL,
			occurred_at_ms INTEGER,
			received_at_ms INTEGER NOT NULL,
			payload BLOB NOT NULL
		);
		INSERT INTO meta (key, value) VALUES ('schema_version', '1');
		INSERT INTO library_state (singleton_id, library_id) VALUES (1, 'lib');
		INSERT INTO assets (id, content_id, size, metadata) VALUES ('song-1', 'hash-1', 1, '{}');
		INSERT INTO locations (asset_id, path, present) VALUES ('song-1', 'a.mp3', 1);
		INSERT INTO actions (action_id, song_id, action_type, received_at_ms, payload)
			VALUES ('up-1', 'song-1', 'song_upsert', 42, '{}');
	`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	var version string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "2" {
		t.Fatalf("schema_version = %q", version)
	}
	cat, err := s.Bootstrap("ada")
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Songs) != 1 || cat.Songs[0].AddedAtMs != 42 {
		t.Fatalf("songs = %+v", cat.Songs)
	}
}

func TestMetadataUpsertKeepsAddedAtMs(t *testing.T) {
	s := newStore(t)
	s.now = func() int64 { return 99 }
	apply(t, s, "/music", Observation{Path: "song.mp3", ContentID: "alpha", Size: 3, Metadata: `{}`})
	apply(t, s, "/music", Observation{Path: "song.mp3", ContentID: "alpha", Size: 3, Metadata: `{"title":"A"}`})
	actions, err := s.ActionsAfter("ada", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 2 {
		t.Fatalf("actions = %+v", actions)
	}
	if !bytes.Contains(actions[0].Payload, []byte(`"addedAtMs":99`)) {
		t.Fatalf("first = %s", actions[0].Payload)
	}
	if !bytes.Contains(actions[1].Payload, []byte(`"addedAtMs":99`)) || !bytes.Contains(actions[1].Payload, []byte(`"title":"A"`)) {
		t.Fatalf("second = %s", actions[1].Payload)
	}
}
