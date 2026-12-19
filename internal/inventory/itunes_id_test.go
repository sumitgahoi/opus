package inventory

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"opus/internal/testdb"
)

func buildMP4WithCNID(t *testing.T, cnID int64) []byte {
	t.Helper()
	box := func(kind string, payload []byte) []byte {
		out := make([]byte, 8+len(payload))
		binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
		copy(out[4:8], kind)
		copy(out[8:], payload)
		return out
	}
	ftyp := box("ftyp", []byte("M4A \x00\x00\x00\x00M4A mp42"))
	var dataPayload [12]byte
	dataPayload[3] = 21 // integer type
	binary.BigEndian.PutUint32(dataPayload[8:12], uint32(cnID))
	cnidBox := box("cnID", box("data", dataPayload[:]))
	ilst := box("ilst", cnidBox)
	metaPayload := append([]byte{0, 0, 0, 0}, ilst...)
	moov := box("moov", box("udta", box("meta", metaPayload)))
	return append(ftyp, moov...)
}

func TestMergeMetadataEnrichesItunesTrackIDAndHandlesDuplicates(t *testing.T) {
	base := `{"title":"Kabira","artists":["Arijit Singh"],"album":"YJHD"}`
	enriched := `{"title":"Kabira","artists":["Arijit Singh"],"album":"YJHD","itunesTrackId":123456}`
	otherID := `{"title":"Kabira","artists":["Arijit Singh"],"album":"YJHD","itunesTrackId":999999}`
	diffTitle := `{"title":"Different","artists":["Arijit Singh"],"album":"YJHD","itunesTrackId":123456}`

	got, changed, err := mergeMetadata(base, enriched)
	if err != nil || !changed || extractItunesTrackID(got) != 123456 {
		t.Fatalf("enrich: got=%q changed=%v err=%v", got, changed, err)
	}
	// Duplicate copy without cnID after enrichment must keep enriched copy without error.
	got, changed, err = mergeMetadata(enriched, base)
	if err != nil || changed || got != enriched {
		t.Fatalf("duplicate without cnID: got=%q changed=%v err=%v", got, changed, err)
	}
	// Conflicting non-zero cnID must fail.
	if _, _, err := mergeMetadata(enriched, otherID); err == nil {
		t.Fatal("expected error for conflicting itunesTrackId")
	}
	// Different base metadata field must still fail.
	if _, _, err := mergeMetadata(base, diffTitle); err == nil {
		t.Fatal("expected error for changed title on unchanged bytes")
	}
}

func TestOneTimeBackfillPopulatesItunesIDAndSkipsSecondOpen(t *testing.T) {
	dir := t.TempDir()
	rel := "song.m4a"
	full := filepath.Join(dir, rel)
	data := buildMP4WithCNID(t, 777001)
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatalf("write m4a: %v", err)
	}
	info, err := os.Stat(full)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}

	store, err := Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	// Seed pre-upgrade asset: has tagged metadata and matching mtime, but no itunesTrackId and no backfill flag.
	cleaned, _ := CleanRoot(dir)
	if err := store.Apply(cleaned, []Observation{{
		Path: rel, ContentID: "hash-777", Size: info.Size(),
		Metadata: `{"title":"PreUpgrade","artists":["Artist"]}`,
		Mtime:    info.ModTime().UnixNano(), WriteMtime: true,
		ArtworkKnown: true, StoreChecked: true,
	}}); err != nil {
		t.Fatalf("seed Apply: %v", err)
	}

	opens := 0
	open := func(name string) (io.ReadCloser, error) {
		opens++
		return os.Open(name)
	}
	if err := scan(dir, store, store.skipCache, open, nil); err != nil {
		t.Fatalf("backfill scan: %v", err)
	}
	if opens != 1 {
		t.Fatalf("backfill scan opens = %d; want 1", opens)
	}

	var trackID int64
	if err := store.db.QueryRow(`SELECT itunes_track_id FROM asset_itunes_ids`).Scan(&trackID); err != nil || trackID != 777001 {
		t.Fatalf("asset_itunes_ids = %d, %v; want 777001", trackID, err)
	}
	var flag string
	if err := store.db.QueryRow(`SELECT value FROM meta WHERE key = 'itunes_id_backfilled'`).Scan(&flag); err != nil || flag != "1" {
		t.Fatalf("meta flag = %q, %v; want 1", flag, err)
	}

	// Second scan must not re-open the unchanged file.
	opens = 0
	if err := scan(dir, store, store.skipCache, open, nil); err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if opens != 0 {
		t.Fatalf("second scan opens = %d; want 0", opens)
	}
}

func TestExtractMetadataReadsCNIDFromMP4(t *testing.T) {
	data := buildMP4WithCNID(t, 424242)
	raw, _, err := extractMetadata(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("extractMetadata: %v", err)
	}
	if !strings.Contains(raw, `"itunesTrackId":424242`) {
		t.Fatalf("metadata = %s; want itunesTrackId 424242", raw)
	}
}
