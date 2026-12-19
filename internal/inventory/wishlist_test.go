package inventory

import (
	"errors"
	"strconv"
	"testing"

	"opus/internal/testdb"
)

func sampleWishlistPut(opID string, trackID int64) WishlistPutInput {
	return WishlistPutInput{
		OpID:          opID,
		ItunesTrackID: trackID,
		Title:         "Kabira",
		Artist:        "Arijit Singh",
		Album:         "Yeh Jawaani Hai Deewani",
		ArtworkURL:    "https://is1-ssl.mzstatic.com/image/thumb/Music/200x200bb.jpg",
		PreviewURL:    "https://audio-ssl.itunes.apple.com/itunes-assets/preview.m4a",
		TrackViewURL:  "https://music.apple.com/in/album/kabira/123?i=456",
		Region:        "in",
		DurationMs:    223000,
	}
}

func TestWishlistIdempotencyConflictAndNoResurrection(t *testing.T) {
	store, err := Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	// Add track 500 with op-1.
	res, err := store.PutWishlist("ada", sampleWishlistPut("op-1", 500))
	if err != nil || res.AlreadyOwned || res.Item == nil || res.Item.Region != "IN" {
		t.Fatalf("PutWishlist op-1 = %+v, %v", res, err)
	}

	// Reusing op-1 with different track or op returns ErrOpConflict.
	if _, err := store.PutWishlist("ada", sampleWishlistPut("op-1", 501)); !errors.Is(err, ErrOpConflict) {
		t.Fatalf("reused op-1 diff track = %v; want ErrOpConflict", err)
	}
	if err := store.DeleteWishlist("ada", "op-1", 500); !errors.Is(err, ErrOpConflict) {
		t.Fatalf("reused op-1 as delete = %v; want ErrOpConflict", err)
	}

	// Delete remotely with op-2, then replay lost-response op-1: must NOT resurrect.
	if err := store.DeleteWishlist("ada", "op-2", 500); err != nil {
		t.Fatalf("DeleteWishlist op-2: %v", err)
	}
	if _, err := store.PutWishlist("ada", sampleWishlistPut("op-1", 500)); err != nil {
		t.Fatalf("replay PutWishlist op-1: %v", err)
	}
	items, err := store.ListWishlist("ada")
	if err != nil || len(items) != 0 {
		t.Fatalf("items after replay = %+v, %v; want empty", items, err)
	}

	// Re-adding with fresh op-3 succeeds.
	if _, err := store.PutWishlist("ada", sampleWishlistPut("op-3", 500)); err != nil {
		t.Fatalf("PutWishlist op-3: %v", err)
	}
	// Fulfill via Apply for exact cnID 500; replay op-3 must NOT resurrect.
	if err := store.Apply("", []Observation{{
		Path: "kabira.m4a", ContentID: "c-500", Size: 1000,
		Metadata: `{"title":"Kabira","artists":["Arijit Singh"],"itunesTrackId":500}`,
	}}); err != nil {
		t.Fatalf("Apply fulfill: %v", err)
	}
	if _, err := store.PutWishlist("ada", sampleWishlistPut("op-3", 500)); err != nil {
		t.Fatalf("replay op-3 after fulfill: %v", err)
	}
	items, err = store.ListWishlist("ada")
	if err != nil || len(items) != 0 {
		t.Fatalf("items after fulfill replay = %+v, %v; want empty", items, err)
	}

	// Fresh op-4 for already-owned cnID 500 returns AlreadyOwned and inserts nothing.
	res, err = store.PutWishlist("ada", sampleWishlistPut("op-4", 500))
	if err != nil || !res.AlreadyOwned || res.Item != nil {
		t.Fatalf("PutWishlist already owned = %+v, %v; want AlreadyOwned", res, err)
	}
	items, _ = store.ListWishlist("ada")
	if len(items) != 0 {
		t.Fatalf("already-owned inserted row: %+v", items)
	}
}

func TestWishlistExactCNIDFulfillmentMultiUserAndNoFuzzyMatch(t *testing.T) {
	store, err := Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	_, _ = store.PutWishlist("ada", sampleWishlistPut("a-1", 100))
	_, _ = store.PutWishlist("bea", sampleWishlistPut("b-1", 100))
	_, _ = store.PutWishlist("ada", sampleWishlistPut("a-2", 200))

	// Scan file with same title/artist but different/missing cnID must not delete track 200,
	// while exact cnID 100 deletes for both ada and bea.
	if err := store.Apply("", []Observation{
		{Path: "one.m4a", ContentID: "c1", Size: 500, Metadata: `{"title":"Kabira","artists":["Arijit Singh"],"itunesTrackId":100}`},
		{Path: "two.m4a", ContentID: "c2", Size: 500, Metadata: `{"title":"Kabira","artists":["Arijit Singh"]}`},
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	adaItems, _ := store.ListWishlist("ada")
	beaItems, _ := store.ListWishlist("bea")
	if len(adaItems) != 1 || adaItems[0].ItunesTrackID != 200 {
		t.Fatalf("adaItems = %+v; want [200]", adaItems)
	}
	if len(beaItems) != 0 {
		t.Fatalf("beaItems = %+v; want empty", beaItems)
	}
}

func TestWishlistFulfillmentDeletesManyTrackIDsInOneApply(t *testing.T) {
	store, err := Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	const keepID int64 = 9_001
	if _, err := store.PutWishlist("ada", sampleWishlistPut("keep", keepID)); err != nil {
		t.Fatalf("PutWishlist keep: %v", err)
	}
	if _, err := store.PutWishlist("bea", sampleWishlistPut("keep-b", keepID)); err != nil {
		t.Fatalf("PutWishlist keep-b: %v", err)
	}

	obs := make([]Observation, 0, 1001)
	for i := 0; i < 1001; i++ {
		trackID := int64(10_000 + i)
		id := strconv.FormatInt(trackID, 10)
		if _, err := store.PutWishlist("ada", sampleWishlistPut("batch-"+id, trackID)); err != nil {
			t.Fatalf("PutWishlist %d: %v", trackID, err)
		}
		obs = append(obs, Observation{
			Path:      "song-" + id + ".m4a",
			ContentID: "c-" + id,
			Size:      500,
			Metadata:  `{"title":"Song","artists":["Artist"],"itunesTrackId":` + id + `}`,
		})
	}
	if err := store.Apply("", obs); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	adaItems, err := store.ListWishlist("ada")
	if err != nil || len(adaItems) != 1 || adaItems[0].ItunesTrackID != keepID {
		t.Fatalf("adaItems = %+v, %v; want only %d", adaItems, err, keepID)
	}
	beaItems, err := store.ListWishlist("bea")
	if err != nil || len(beaItems) != 1 || beaItems[0].ItunesTrackID != keepID {
		t.Fatalf("beaItems = %+v, %v; want only %d", beaItems, err, keepID)
	}
}
