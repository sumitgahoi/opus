package inventory

import (
	"bytes"
	"encoding/json"
	"testing"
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
