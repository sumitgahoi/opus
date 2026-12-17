package inventory

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func TestConcurrentRetriesAcrossConnectionsApplyOnce(t *testing.T) {
	s := newStore(t)
	apply(t, s, "/music", Observation{Path: "song.mp3", ContentID: "alpha", Size: 3})
	other, err := Open(s.databaseURL, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	song := mustSnapshot(t, s).Assets[0].ID
	in := Submit{ActionID: "retry", SongID: song, Type: "play", Payload: []byte(`{"listenedMs":30001}`)}
	type result struct {
		seq int64
		err error
	}
	results := make(chan result, 16)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		store := s
		if i%2 == 0 {
			store = other
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			seq, err := store.Accept("ada", "phone", in)
			results <- result{seq, err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var expected int64
	for r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		if expected == 0 {
			expected = r.seq
		}
		if r.seq != expected {
			t.Fatalf("retry sequences differ: %d and %d", r.seq, expected)
		}
	}
	var stats userAnalytics
	if err := json.Unmarshal(songByHash(t, mustBootstrap(t, s, "ada"), "alpha").Analytics, &stats); err != nil {
		t.Fatal(err)
	}
	if stats.PlayCount != 1 || stats.ListenedMs != 30001 {
		t.Fatalf("retries applied repeatedly: %+v", stats)
	}
}

func TestWriterCannotPublishPastAnUncommittedSequence(t *testing.T) {
	s := newStore(t)
	apply(t, s, "/music", Observation{Path: "song.mp3", ContentID: "alpha", Size: 3})
	song := mustSnapshot(t, s).Assets[0].ID
	base, err := s.ActionsAfter("ada", 0)
	if err != nil {
		t.Fatal(err)
	}
	cursor := base[len(base)-1].Seq
	tx, err := s.beginWrite()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var reserved int64
	if err := tx.QueryRow(`INSERT INTO actions (action_id,user_id,device_id,song_id,action_type,received_at_ms,payload) VALUES ('first','ada','phone',$1,'like',1,$2) RETURNING seq`, song, []byte(`{}`)).Scan(&reserved); err != nil {
		t.Fatal(err)
	}
	var holder int
	if err := tx.QueryRow(`SELECT pg_backend_pid()`).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	type result struct {
		seq int64
		err error
	}
	done := make(chan result, 1)
	go func() {
		seq, err := s.Accept("ada", "phone", Submit{ActionID: "second", SongID: song, Type: "unlike"})
		done <- result{seq, err}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, holder).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case r := <-done:
			t.Fatalf("writer bypassed uncommitted action: %+v", r)
		case <-ctx.Done():
			t.Fatal("writer did not reach the advisory lock")
		case <-ticker.C:
		}
	}
	actions, err := s.ActionsAfter("ada", cursor)
	if err != nil || len(actions) != 0 {
		t.Fatalf("published before commit: %+v, %v", actions, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil || r.seq <= reserved {
			t.Fatalf("later writer: %+v, reserved %d", r, reserved)
		}
	case <-ctx.Done():
		t.Fatal("writer did not finish after lock release")
	}
	actions, err = s.ActionsAfter("ada", cursor)
	if err != nil || len(actions) != 2 || actions[0].Seq != reserved || actions[1].Seq <= reserved {
		t.Fatalf("commit order: %+v, %v", actions, err)
	}
}
