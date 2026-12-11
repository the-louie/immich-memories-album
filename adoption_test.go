package main

import (
	"context"
	"strings"
	"testing"
)

const albumD = "d0000000-0000-0000-0000-000000000001"

func TestSyncRefusesToAdoptAForeignAlbumByName(t *testing.T) {
	f := newFake()
	f.assets = []fakeAsset{asset("mine", "2024-06-01T10:00:00.000Z")}
	f.albums[albumD] = "Memories"
	f.members[albumD] = map[string]struct{}{"mine": {}}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(0)}}})
	err := s.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "did not create") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "mine" {
		t.Fatalf("a hand-made album was changed: %v", got)
	}
}

func TestSyncAdoptsAnEmptyAlbumByName(t *testing.T) {
	f := newFake()
	f.assets = []fakeAsset{asset("keep", "2024-12-01T10:00:00.000Z")}
	f.albums[albumD] = "Memories"
	f.members[albumD] = map[string]struct{}{}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "keep" || f.created != 0 {
		t.Fatalf("album holds %v, created %d", got, f.created)
	}
}

func TestSyncCreatedAlbumCarriesTheMarker(t *testing.T) {
	f := newFake()
	f.assets = []fakeAsset{asset("keep", "2024-12-01T10:00:00.000Z")}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	const created = "c0000000-0000-0000-0000-000000000001"
	if f.desc[created] != ManagedMarker {
		t.Fatalf("created album description %q", f.desc[created])
	}
}

func TestSyncRefusesAnIDYouDoNotOwn(t *testing.T) {
	const theirs = "e0000000-0000-0000-0000-000000000009"
	f := newFake()
	f.assets = []fakeAsset{asset("keep", "2024-12-01T10:00:00.000Z")}
	f.sharedAlb[theirs] = "Theirs"
	f.members[theirs] = map[string]struct{}{"theirs": {}}
	s := syncer(t, f, AlbumConfig{ID: theirs, Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "not an album you own") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if len(f.members[theirs]) != 1 {
		t.Fatal("a shared album was changed")
	}
}

func TestSyncEmptyLibraryTimelineLeavesAlbumAlone(t *testing.T) {
	f := newFake()
	f.albums[albumD] = "Memories"
	f.desc[albumD] = ManagedMarker
	f.members[albumD] = map[string]struct{}{"old": {}}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "empty timeline") {
		t.Fatalf("want an error, got %v", err)
	}
	if len(f.members[albumD]) != 1 {
		t.Fatal("the album was emptied")
	}
}
