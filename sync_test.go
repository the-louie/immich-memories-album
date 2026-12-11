package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeAsset struct {
	id         string
	taken      string // RFC3339 UTC
	offset     float64
	fav, video bool
	visibility string
	trashed    bool
	albums     []string
	people     []string
}

type fakeImmich struct {
	mu          sync.Mutex
	key         string
	permissions []string
	assets      []fakeAsset
	albums      map[string]string              // id -> name (owned)
	sharedAlb   map[string]string              // id -> name (shared with the user)
	members     map[string]map[string]struct{} // album id -> asset ids
	people      map[string]string              // id -> name
	desc        map[string]string              // album id -> description
	created     int
	failBuckets bool
}

func newFake() *fakeImmich {
	return &fakeImmich{
		key:         "k",
		permissions: append([]string(nil), RequiredPermissions...),
		albums:      map[string]string{"a0000000-0000-0000-0000-000000000001": "Family"},
		sharedAlb:   map[string]string{},
		members:     map[string]map[string]struct{}{},
		people:      map[string]string{"b0000000-0000-0000-0000-000000000001": "Alice"},
		desc:        map[string]string{},
	}
}

func (f *fakeImmich) inSource(a fakeAsset, q url.Values) bool {
	if id := q.Get("albumId"); id != "" {
		if m, ok := f.members[id]; ok {
			_, in := m[a.id]
			return in
		}
		return contains(a.albums, id)
	}
	if id := q.Get("personId"); id != "" {
		return contains(a.people, id)
	}
	return a.visibility == "timeline" && !a.trashed
}

func (f *fakeImmich) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("x-api-key") != f.key {
		http.Error(w, `{"message":"Invalid API key"}`, 401)
		return
	}
	need := map[string]string{
		"GET /api/timeline/buckets": "timeline.read", "GET /api/timeline/bucket": "asset.read",
		"GET /api/albums": "album.read", "POST /api/albums": "album.create", "GET /api/people": "person.read",
	}
	key := r.Method + " " + r.URL.Path
	if strings.HasSuffix(r.URL.Path, "/assets") {
		key = r.Method + " /api/albums/x/assets"
		need[key] = map[string]string{"PUT": "albumAsset.create", "DELETE": "albumAsset.delete"}[r.Method]
	}
	if p := need[key]; p != "" && !contains(f.permissions, p) {
		w.WriteHeader(403)
		fmt.Fprintf(w, `{"message":"Missing required permission: %s"}`, p)
		return
	}
	q := r.URL.Query()
	enc := json.NewEncoder(w)
	switch {
	case key == "GET /api/api-keys/me":
		_ = enc.Encode(map[string]any{"permissions": f.permissions})
	case key == "GET /api/timeline/buckets":
		if f.failBuckets {
			http.Error(w, `{"message":"boom"}`, 500)
			return
		}
		months := map[string]bool{}
		for _, a := range f.assets {
			if f.inSource(a, q) {
				months[a.taken[:7]+"-01"] = true
			}
		}
		var out []map[string]any
		for m := range months {
			out = append(out, map[string]any{"timeBucket": m, "count": 1})
		}
		_ = enc.Encode(out)
	case key == "GET /api/timeline/bucket":
		col := map[string][]any{}
		for _, a := range f.assets {
			if !f.inSource(a, q) || a.taken[:7]+"-01" != q.Get("timeBucket") {
				continue
			}
			col["id"] = append(col["id"], a.id)
			col["fileCreatedAt"] = append(col["fileCreatedAt"], a.taken)
			col["localOffsetHours"] = append(col["localOffsetHours"], a.offset)
			col["isFavorite"] = append(col["isFavorite"], a.fav)
			col["isImage"] = append(col["isImage"], !a.video)
			col["isTrashed"] = append(col["isTrashed"], a.trashed)
			col["visibility"] = append(col["visibility"], a.visibility)
			col["ownerId"] = append(col["ownerId"], "u1")
		}
		for _, k := range []string{"id", "fileCreatedAt", "localOffsetHours", "isFavorite", "isImage", "isTrashed", "visibility", "ownerId"} {
			if col[k] == nil {
				col[k] = []any{}
			}
		}
		_ = enc.Encode(col)
	case key == "GET /api/albums":
		src := f.albums
		if q.Get("shared") == "true" {
			src = f.sharedAlb
		}
		out := []map[string]any{}
		for id, n := range src {
			count := len(f.members[id])
			if f.members[id] == nil {
				for _, a := range f.assets {
					if contains(a.albums, id) {
						count++
					}
				}
			}
			out = append(out, map[string]any{"id": id, "albumName": n, "description": f.desc[id], "assetCount": count})
		}
		_ = enc.Encode(out)
	case key == "POST /api/albums":
		var b struct{ AlbumName, Description string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.created++
		id := fmt.Sprintf("c0000000-0000-0000-0000-%012d", f.created)
		f.albums[id] = b.AlbumName
		f.desc[id] = b.Description
		f.members[id] = map[string]struct{}{}
		_ = enc.Encode(map[string]string{"id": id, "albumName": b.AlbumName})
	case strings.HasSuffix(key, "/assets"):
		id := strings.Split(r.URL.Path, "/")[3]
		var b struct{ IDs []string }
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &b)
		if f.members[id] == nil {
			f.members[id] = map[string]struct{}{}
		}
		var res []map[string]any
		for _, a := range b.IDs {
			_, in := f.members[id][a]
			switch {
			case r.Method == "PUT" && in:
				res = append(res, map[string]any{"id": a, "success": false, "error": "duplicate"})
			case r.Method == "PUT":
				f.members[id][a] = struct{}{}
				res = append(res, map[string]any{"id": a, "success": true})
			case in:
				delete(f.members[id], a)
				res = append(res, map[string]any{"id": a, "success": true})
			default:
				res = append(res, map[string]any{"id": a, "success": false, "error": "not_found"})
			}
		}
		_ = enc.Encode(res)
	case key == "GET /api/people":
		var ps []map[string]string
		for id, n := range f.people {
			ps = append(ps, map[string]string{"id": id, "name": n})
		}
		_ = enc.Encode(map[string]any{"people": ps, "hasNextPage": false})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeImmich) album(name string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, n := range f.albums {
		if n == name {
			var out []string
			for a := range f.members[id] {
				out = append(out, a)
			}
			sort.Strings(out)
			return out
		}
	}
	return nil
}

func syncer(t *testing.T, f *fakeImmich, albums ...AlbumConfig) *Syncer {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	for i := range albums {
		if err := albums[i].normalise(); err != nil {
			t.Fatal(err)
		}
	}
	return &Syncer{
		c:   NewClient(u, "k"),
		cfg: Config{Albums: albums},
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		now: func() time.Time { return time.Date(2026, 12, 1, 0, 5, 0, 0, time.UTC) },
		rnd: rand.New(rand.NewPCG(1, 2)),
	}
}

func asset(id, taken string) fakeAsset {
	return fakeAsset{id: id, taken: taken, visibility: "timeline"}
}

func TestSyncCreatesAlbumAndPicksEarlierYearsInWindow(t *testing.T) {
	f := newFake()
	f.assets = []fakeAsset{
		asset("in-2025", "2025-11-29T12:00:00.000Z"),
		asset("in-2019", "2019-12-04T08:00:00.000Z"),
		asset("edge-out", "2025-12-05T12:00:00.000Z"),
		asset("this-year", "2026-11-30T12:00:00.000Z"),
		asset("other-month", "2025-06-01T12:00:00.000Z"),
	}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "in-2019,in-2025" {
		t.Fatalf("album holds %v", got)
	}
}

func TestSyncUsesLocalDateFromOffset(t *testing.T) {
	f := newFake()
	// 2025-11-27 23:30 UTC is 2025-11-28 01:30 at +2h: inside the window.
	a := asset("late", "2025-11-27T23:30:00.000") // v3.4: UTC without a zone suffix
	a.offset = 2
	f.assets = []fakeAsset{a}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); len(got) != 1 {
		t.Fatalf("album holds %v", got)
	}
}

func TestSyncReplacesStaleMembersAndKeepsCurrentOnes(t *testing.T) {
	f := newFake()
	f.assets = []fakeAsset{asset("keep", "2024-12-01T10:00:00.000Z"), asset("stale", "2024-06-01T10:00:00.000Z")}
	f.albums["d0000000-0000-0000-0000-000000000001"] = "Memories"
	f.desc["d0000000-0000-0000-0000-000000000001"] = ManagedMarker
	f.members["d0000000-0000-0000-0000-000000000001"] = map[string]struct{}{"keep": {}, "stale": {}}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "keep" {
		t.Fatalf("album holds %v", got)
	}
	if f.created != 0 {
		t.Fatal("created a second album")
	}
}

func TestSyncSkipsArchivedTrashedAndFiltersMedia(t *testing.T) {
	f := newFake()
	arch := asset("archived", "2025-12-01T10:00:00.000Z")
	arch.visibility = "archive"
	locked := asset("locked", "2025-12-01T10:00:00.000Z")
	locked.visibility = "locked"
	trash := asset("trashed", "2025-12-01T10:00:00.000Z")
	trash.trashed = true
	vid := asset("video", "2025-12-01T10:00:00.000Z")
	vid.video = true
	f.assets = []fakeAsset{arch, locked, trash, vid, asset("photo", "2025-12-01T10:00:00.000Z")}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}, Media: []string{"photo"}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "photo" {
		t.Fatalf("album holds %v", got)
	}
}

func TestSyncIncludeAndExcludeSources(t *testing.T) {
	f := newFake()
	family := "a0000000-0000-0000-0000-000000000001"
	alice := "b0000000-0000-0000-0000-000000000001"
	inAlbum := asset("in-album", "2025-12-01T10:00:00.000Z")
	inAlbum.albums = []string{family}
	inAlbumWithAlice := asset("in-album-alice", "2025-12-01T10:00:00.000Z")
	inAlbumWithAlice.albums = []string{family}
	inAlbumWithAlice.people = []string{alice}
	f.assets = []fakeAsset{inAlbum, inAlbumWithAlice, asset("not-in-album", "2025-12-01T10:00:00.000Z")}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}},
		IncludeAlbums: []string{"Family"}, ExcludePeople: []string{"alice"}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "in-album" {
		t.Fatalf("album holds %v", got)
	}
}

func TestSyncPerYearCapPrefersFavourites(t *testing.T) {
	f := newFake()
	for i := 0; i < 10; i++ {
		a := asset(fmt.Sprintf("p%02d", i), "2025-12-01T10:00:00.000Z")
		a.fav = i < 2
		f.assets = append(f.assets, a)
	}
	f.assets = append(f.assets, asset("y2024", "2024-12-01T10:00:00.000Z"))
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}, PerYearCap: 3})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := f.album("Memories")
	if len(got) != 4 || !contains(got, "p00") || !contains(got, "p01") || !contains(got, "y2024") {
		t.Fatalf("album holds %v; want both favourites, 1 random fill and the 2024 photo", got)
	}
}

func TestSyncMergedRules(t *testing.T) {
	f := newFake()
	// 2026-12-01 is ISO week 49; week 49 of 2025 is 2025-12-01..07.
	f.assets = []fakeAsset{asset("week-only", "2025-12-07T10:00:00.000Z"), asset("days-only", "2025-11-28T10:00:00.000Z")}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}, {ISOWeek: true}}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "days-only,week-only" {
		t.Fatalf("album holds %v", got)
	}
}

func TestSyncEmptyResultEmptiesAlbum(t *testing.T) {
	f := newFake()
	f.assets = []fakeAsset{asset("old", "2024-06-01T10:00:00.000Z")}
	f.albums["d0000000-0000-0000-0000-000000000001"] = "Memories"
	f.desc["d0000000-0000-0000-0000-000000000001"] = ManagedMarker
	f.members["d0000000-0000-0000-0000-000000000001"] = map[string]struct{}{"old": {}}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(0)}}})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.album("Memories"); len(got) != 0 {
		t.Fatalf("album holds %v", got)
	}
}

func TestSyncMissingPermissionIsNamed(t *testing.T) {
	f := newFake()
	f.permissions = []string{"album.read", "album.create", "albumAsset.create", "timeline.read", "person.read"}
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	err := s.Run(context.Background())
	var pe *PermissionError
	if !errors.As(err, &pe) || strings.Join(pe.Missing, ",") != "albumAsset.delete,asset.read" {
		t.Fatalf("got %v", err)
	}
}

func TestSyncErrorLeavesAlbumUnchanged(t *testing.T) {
	f := newFake()
	f.assets = []fakeAsset{asset("new", "2025-12-01T10:00:00.000Z")}
	f.albums["d0000000-0000-0000-0000-000000000001"] = "Memories"
	f.desc["d0000000-0000-0000-0000-000000000001"] = ManagedMarker
	f.members["d0000000-0000-0000-0000-000000000001"] = map[string]struct{}{"old": {}}
	f.failBuckets = true
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}})
	if err := s.Run(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if got := f.album("Memories"); strings.Join(got, ",") != "old" {
		t.Fatalf("album holds %v", got)
	}
}

func TestSyncAmbiguousAlbumName(t *testing.T) {
	f := newFake()
	f.sharedAlb["e0000000-0000-0000-0000-000000000001"] = "Family"
	s := syncer(t, f, AlbumConfig{Name: "Memories", Rules: []Rule{{Days: days(3)}}, IncludeAlbums: []string{"Family"}})
	if err := s.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "use the album id") {
		t.Fatalf("got %v", err)
	}
}

func TestNextRun(t *testing.T) {
	loc := time.FixedZone("x", 3600)
	for now, want := range map[time.Time]time.Time{
		time.Date(2026, 12, 1, 0, 4, 0, 0, loc):   time.Date(2026, 12, 1, 0, 5, 0, 0, loc),
		time.Date(2026, 12, 1, 0, 5, 0, 0, loc):   time.Date(2026, 12, 2, 0, 5, 0, 0, loc),
		time.Date(2026, 12, 31, 23, 0, 0, 0, loc): time.Date(2027, 1, 1, 0, 5, 0, 0, loc),
	} {
		if got := nextRun(now); !got.Equal(want) {
			t.Errorf("nextRun(%v) = %v, want %v", now, got, want)
		}
	}
}
