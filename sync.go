package main

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"sort"
	"strings"
	"time"
)

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Syncer runs one pass over all configured albums.
type Syncer struct {
	c      *Client
	cfg    Config
	log    *slog.Logger
	now    func() time.Time
	rnd    *rand.Rand
	byName map[string]string // album name -> id, owned and shared
	people map[string]string // lower-case person name -> id
}

// Run updates every album. It returns the first error; albums before it are
// already updated, albums after it are left as they were.
func (s *Syncer) Run(ctx context.Context) error {
	if err := s.c.CheckPermissions(ctx); err != nil {
		return err
	}
	s.byName, s.people = nil, nil
	for _, a := range s.cfg.Albums {
		if err := s.album(ctx, a); err != nil {
			return fmt.Errorf("album %q: %w", a.Label(), err)
		}
	}
	return nil
}

func (s *Syncer) album(ctx context.Context, a AlbumConfig) error {
	start := s.now()
	today := dateOf(start)
	oldest := a.OldestYear

	// 1. Candidates: the include sources (or the whole library), in the
	// months the windows touch.
	var windows []Window
	for _, r := range a.Rules {
		windows = append(windows, Windows(r, today, max(oldest, 1900))...)
	}
	include, err := s.sources(ctx, a.IncludeAlbums, a.IncludePeople)
	if err != nil {
		return err
	}
	if len(include) == 0 {
		include = []Source{{}}
	}
	cands, err := s.collect(ctx, include, windows, true)
	if err != nil {
		return err
	}
	exclude, err := s.sources(ctx, a.ExcludeAlbums, a.ExcludePeople)
	if err != nil {
		return err
	}
	excluded, err := s.collect(ctx, exclude, windows, false)
	if err != nil {
		return err
	}

	// 2. Filter and label each asset with the memory year of its window.
	byYear := map[int][]Asset{}
	for id, as := range cands {
		if _, ok := excluded[id]; ok {
			continue
		}
		if (as.Image && !a.Photos()) || (!as.Image && !a.Videos()) {
			continue
		}
		for _, w := range windows {
			if w.Contains(as.Date) {
				byYear[w.Year] = append(byYear[w.Year], as)
				break
			}
		}
	}

	// 3. Per-year cap: favourites first, then a random fill.
	want := map[string]struct{}{}
	years := make([]int, 0, len(byYear))
	for y := range byYear {
		years = append(years, y)
	}
	sort.Ints(years)
	var perYear []string
	for _, y := range years {
		picked := pick(byYear[y], a.PerYearCap, s.rnd)
		for _, as := range picked {
			want[as.ID] = struct{}{}
		}
		perYear = append(perYear, fmt.Sprintf("%d:%d/%d", y, len(picked), len(byYear[y])))
	}

	// 4. Make the album hold exactly that set.
	albumID, err := s.target(ctx, a)
	if err != nil {
		return err
	}
	have, err := s.members(ctx, albumID)
	if err != nil {
		return err
	}
	var add, remove []string
	for id := range want {
		if _, ok := have[id]; !ok {
			add = append(add, id)
		}
	}
	for id := range have {
		if _, ok := want[id]; !ok {
			remove = append(remove, id)
		}
	}
	sort.Strings(add)
	sort.Strings(remove)
	// Add first, so a failure between the two calls leaves extra photos, not a hole.
	if err := s.c.AddToAlbum(ctx, albumID, add); err != nil {
		return err
	}
	if err := s.c.RemoveFromAlbum(ctx, albumID, remove); err != nil {
		return err
	}
	s.log.Info("album updated", "album", a.Label(), "today", fmt.Sprintf("%04d-%02d-%02d", today.Y, today.M, today.D),
		"photos", len(want), "added", len(add), "removed", len(remove),
		"per_year", strings.Join(perYear, " "), "took", time.Since(start).Round(time.Millisecond).String())
	return nil
}

// pick returns at most cap assets (cap 0 = all): favourites first, each
// group shuffled, so a cap below the favourite count picks favourites at random.
func pick(as []Asset, cap int, rnd *rand.Rand) []Asset {
	var fav, rest []Asset
	for _, a := range as {
		if a.Favorite {
			fav = append(fav, a)
		} else {
			rest = append(rest, a)
		}
	}
	rnd.Shuffle(len(fav), func(i, j int) { fav[i], fav[j] = fav[j], fav[i] })
	rnd.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	all := append(fav, rest...)
	if cap > 0 && len(all) > cap {
		all = all[:cap]
	}
	return all
}

// collect reads every source in the months the windows touch and returns
// the assets that fall inside a window, by id.
//
// With requireAssets, a source whose timeline is empty is an error: an
// Immich that answers 200 with no months (during a restart or re-index)
// would otherwise empty the album until the next run.
func (s *Syncer) collect(ctx context.Context, srcs []Source, windows []Window, requireAssets bool) (map[string]Asset, error) {
	need := map[string]bool{}
	for _, w := range windows {
		for d := (Date{w.From.Y, w.From.M, 1}); !w.To.Before(d); d = dateOf(d.t().AddDate(0, 1, 0)) {
			need[fmt.Sprintf("%04d-%02d-01", d.Y, d.M)] = true
		}
	}
	out := map[string]Asset{}
	for _, src := range srcs {
		buckets, err := s.c.Buckets(ctx, src)
		if err != nil {
			return nil, err
		}
		if requireAssets && len(buckets) == 0 {
			return nil, fmt.Errorf("Immich returned an empty timeline for %s; album left unchanged", src)
		}
		for _, b := range buckets {
			if !need[b] {
				continue
			}
			as, err := s.c.Bucket(ctx, src, b)
			if err != nil {
				return nil, err
			}
			for _, a := range as {
				for _, w := range windows {
					if w.Contains(a.Date) {
						out[a.ID] = a
						break
					}
				}
			}
		}
	}
	return out, nil
}

// sources resolves album and person names (or ids) to timeline sources.
func (s *Syncer) sources(ctx context.Context, albums, people []string) ([]Source, error) {
	var out []Source
	for _, a := range albums {
		id, err := s.albumID(ctx, a)
		if err != nil {
			return nil, err
		}
		out = append(out, Source{"albumId", id})
	}
	for _, p := range people {
		id, err := s.personID(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, Source{"personId", id})
	}
	return out, nil
}

func (s *Syncer) albumID(ctx context.Context, nameOrID string) (string, error) {
	if uuidRE.MatchString(nameOrID) {
		return strings.ToLower(nameOrID), nil
	}
	if s.byName == nil {
		s.byName = map[string]string{}
		dup := map[string]bool{}
		for _, shared := range []bool{false, true} {
			list, err := s.c.Albums(ctx, shared)
			if err != nil {
				return "", err
			}
			for _, a := range list {
				if old, ok := s.byName[a.Name]; ok && old != a.ID {
					dup[a.Name] = true
				}
				s.byName[a.Name] = a.ID
			}
		}
		for n := range dup {
			s.byName[n] = "" // ambiguous: must be given by id
		}
	}
	id, ok := s.byName[nameOrID]
	switch {
	case !ok:
		return "", fmt.Errorf("no album named %q", nameOrID)
	case id == "":
		return "", fmt.Errorf("several albums are named %q; use the album id instead", nameOrID)
	}
	return id, nil
}

func (s *Syncer) personID(ctx context.Context, nameOrID string) (string, error) {
	if uuidRE.MatchString(nameOrID) {
		return strings.ToLower(nameOrID), nil
	}
	if s.people == nil {
		list, err := s.c.People(ctx)
		if err != nil {
			return "", err
		}
		s.people = map[string]string{}
		for _, p := range list {
			k := strings.ToLower(strings.TrimSpace(p.Name))
			if k == "" {
				continue
			}
			if _, ok := s.people[k]; ok {
				s.people[k] = "" // ambiguous
				continue
			}
			s.people[k] = p.ID
		}
	}
	id, ok := s.people[strings.ToLower(strings.TrimSpace(nameOrID))]
	switch {
	case !ok:
		return "", fmt.Errorf("no person named %q", nameOrID)
	case id == "":
		return "", fmt.Errorf("several people are named %q; use the person id instead", nameOrID)
	}
	return id, nil
}

// target finds the managed album (by id, or by name among the user's own
// albums) and creates it if a name is given and no such album exists.
func (s *Syncer) target(ctx context.Context, a AlbumConfig) (string, error) {
	own, err := s.c.Albums(ctx, false)
	if err != nil {
		return "", err
	}
	if a.ID != "" {
		// An explicit id is the user's consent to have that album rewritten,
		// but only an album the key's user owns.
		for _, x := range own {
			if strings.EqualFold(x.ID, a.ID) {
				return x.ID, nil
			}
		}
		return "", fmt.Errorf("album id %s is not an album you own; the job only rewrites your own albums", a.ID)
	}
	var found []AlbumRef
	for _, x := range own {
		if x.Name == a.Name {
			found = append(found, x)
		}
	}
	switch len(found) {
	case 1:
		x := found[0]
		if strings.Contains(x.Description, ManagedMarker) || x.AssetCount == 0 {
			return x.ID, nil
		}
		return "", fmt.Errorf("you already have an album named %q with %d items that this job did not create; "+
			"the job replaces an album's whole contents, so it will not take it over by name. "+
			"Pick another name, or put its id in the config to let the job manage it", a.Name, x.AssetCount)
	case 0:
		created, err := s.c.CreateAlbum(ctx, a.Name)
		if err != nil {
			return "", err
		}
		s.log.Info("album created", "album", a.Name, "id", created.ID)
		return created.ID, nil
	}
	return "", fmt.Errorf("you own %d albums named %q; give the album id instead", len(found), a.Name)
}

// members lists the asset ids in the managed album, whatever their date.
func (s *Syncer) members(ctx context.Context, albumID string) (map[string]struct{}, error) {
	src := Source{"albumId", albumID}
	buckets, err := s.c.Buckets(ctx, src)
	if err != nil {
		return nil, err
	}
	out := map[string]struct{}{}
	for _, b := range buckets {
		ids, err := s.c.bucketIDs(ctx, src, b)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			out[id] = struct{}{}
		}
	}
	return out, nil
}
