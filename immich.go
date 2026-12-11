package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// RequiredPermissions are the API key permissions the job needs. Keep this
// list and the README table identical.
var RequiredPermissions = []string{
	"album.read", "album.create", "albumAsset.create", "albumAsset.delete",
	"timeline.read", "asset.read", "person.read",
}

// PermissionError means the key lacks a permission; retrying cannot help.
type PermissionError struct{ Missing []string }

func (e *PermissionError) Error() string {
	return "the API key lacks permission(s): " + strings.Join(e.Missing, ", ") +
		" (see Required API key permissions in the README)"
}

var missingPermRE = regexp.MustCompile(`Missing required permission: ([A-Za-z.]+)`)

// Client talks to the Immich REST API with one API key.
type Client struct {
	base *url.URL
	key  string
	http *http.Client
}

func NewClient(base *url.URL, key string) *Client {
	return &Client{base: base, key: key, http: &http.Client{
		Timeout: 60 * time.Second,
		// Go keeps custom headers such as x-api-key on a redirect to another
		// host (it strips only Authorization and Cookie), so a proxy that
		// redirects to a login page would receive the key. Refuse instead.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Host != via[0].URL.Host {
				return fmt.Errorf("refusing redirect from %s to %s: the API key would go with it", via[0].URL.Host, req.URL.Host)
			}
			if len(via) >= 10 {
				return fmt.Errorf("stopped after %d redirects", len(via))
			}
			return nil
		},
	}}
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, into any) error {
	u := *c.base
	u.Path = c.base.Path + "/api" + path
	u.RawQuery = q.Encode()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if m := missingPermRE.FindSubmatch(msg); m != nil {
			return &PermissionError{Missing: []string{string(m[1])}}
		}
		return fmt.Errorf("%s %s: Immich answered %s: %s", method, path, resp.Status, strings.TrimSpace(string(msg)))
	}
	if into == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}

// CheckPermissions compares the key's permissions with RequiredPermissions.
// A key with "all" passes. If Immich does not report permissions, the check
// is skipped and missing ones surface on the first call that needs them.
func (c *Client) CheckPermissions(ctx context.Context) error {
	var me struct {
		Permissions []string `json:"permissions"`
	}
	if err := c.do(ctx, http.MethodGet, "/api-keys/me", nil, nil, &me); err != nil {
		var pe *PermissionError
		if errors.As(err, &pe) {
			return nil
		}
		return err
	}
	if me.Permissions == nil || contains(me.Permissions, "all") {
		return nil
	}
	var missing []string
	for _, p := range RequiredPermissions {
		if !contains(me.Permissions, p) {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		return &PermissionError{Missing: missing}
	}
	return nil
}

// Asset is one timeline item, as much of it as the selection needs.
type Asset struct {
	ID       string
	Date     Date // local calendar date the photo was taken
	Favorite bool
	Image    bool
	Owner    string
}

// Source selects one timeline: the library (with partners), an album, or a person.
type Source struct {
	Param string // "", "albumId" or "personId"
	ID    string
}

func (s Source) String() string {
	if s.Param == "" {
		return "the whole library"
	}
	return s.Param + " " + s.ID
}

func (s Source) query() url.Values {
	q := url.Values{}
	if s.Param == "" {
		q.Set("withPartners", "true")
		q.Set("visibility", "timeline")
	} else {
		q.Set(s.Param, s.ID)
	}
	return q
}

// Buckets lists the months ("YYYY-MM-01") that have assets in the source.
func (c *Client) Buckets(ctx context.Context, s Source) ([]string, error) {
	var b []struct {
		TimeBucket string `json:"timeBucket"`
	}
	if err := c.do(ctx, http.MethodGet, "/timeline/buckets", s.query(), nil, &b); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(b))
	for _, x := range b {
		out = append(out, x.TimeBucket[:min(10, len(x.TimeBucket))])
	}
	return out, nil
}

// Bucket returns the usable assets of one month: on the timeline (not
// archived, locked or hidden) and not trashed.
func (c *Client) Bucket(ctx context.Context, s Source, month string) ([]Asset, error) {
	q := s.query()
	q.Set("timeBucket", month)
	var col struct {
		ID               []string  `json:"id"`
		FileCreatedAt    []string  `json:"fileCreatedAt"`
		LocalOffsetHours []float64 `json:"localOffsetHours"`
		IsFavorite       []bool    `json:"isFavorite"`
		IsImage          []bool    `json:"isImage"`
		IsTrashed        []bool    `json:"isTrashed"`
		Visibility       []string  `json:"visibility"`
		OwnerID          []string  `json:"ownerId"`
	}
	if err := c.do(ctx, http.MethodGet, "/timeline/bucket", q, nil, &col); err != nil {
		return nil, err
	}
	n := len(col.ID)
	if len(col.FileCreatedAt) != n || len(col.IsImage) != n || len(col.IsFavorite) != n {
		return nil, fmt.Errorf("timeline bucket %s: columns of different lengths", month)
	}
	out := make([]Asset, 0, n)
	for i := 0; i < n; i++ {
		if i < len(col.IsTrashed) && col.IsTrashed[i] {
			continue
		}
		if i < len(col.Visibility) && col.Visibility[i] != "timeline" {
			continue
		}
		t, err := parseUTC(col.FileCreatedAt[i])
		if err != nil {
			return nil, fmt.Errorf("timeline bucket %s: asset %s: %w", month, col.ID[i], err)
		}
		if i < len(col.LocalOffsetHours) {
			t = t.Add(time.Duration(col.LocalOffsetHours[i] * float64(time.Hour)))
		}
		a := Asset{ID: col.ID[i], Date: dateOf(t.UTC()), Favorite: col.IsFavorite[i], Image: col.IsImage[i]}
		if i < len(col.OwnerID) {
			a.Owner = col.OwnerID[i]
		}
		out = append(out, a)
	}
	return out, nil
}

// bucketIDs returns every asset id in one month of a source, unfiltered.
func (c *Client) bucketIDs(ctx context.Context, s Source, month string) ([]string, error) {
	q := s.query()
	q.Set("timeBucket", month)
	var col struct {
		ID []string `json:"id"`
	}
	return col.ID, c.do(ctx, http.MethodGet, "/timeline/bucket", q, nil, &col)
}

// AlbumRef is an album the key can see.
type AlbumRef struct {
	ID          string `json:"id"`
	Name        string `json:"albumName"`
	OwnerID     string `json:"ownerId"`
	Description string `json:"description"`
	AssetCount  int    `json:"assetCount"`
}

// ManagedMarker is written into the description of every album the job
// creates. Only albums carrying it (or empty ones) are adopted by name.
const ManagedMarker = "Managed by immich-memories-album: its contents are replaced every night."

// Albums lists the albums the key's user owns (shared=false) or that are
// shared with it (shared=true).
func (c *Client) Albums(ctx context.Context, shared bool) ([]AlbumRef, error) {
	var a []AlbumRef
	q := url.Values{"shared": {fmt.Sprint(shared)}}
	return a, c.do(ctx, http.MethodGet, "/albums", q, nil, &a)
}

func (c *Client) CreateAlbum(ctx context.Context, name string) (AlbumRef, error) {
	var a AlbumRef
	return a, c.do(ctx, http.MethodPost, "/albums", nil, map[string]any{"albumName": name, "description": ManagedMarker}, &a)
}

// AddToAlbum and RemoveFromAlbum send ids in chunks; Immich answers per id.
func (c *Client) AddToAlbum(ctx context.Context, album string, ids []string) error {
	return c.albumAssets(ctx, http.MethodPut, album, ids)
}

func (c *Client) RemoveFromAlbum(ctx context.Context, album string, ids []string) error {
	return c.albumAssets(ctx, http.MethodDelete, album, ids)
}

func (c *Client) albumAssets(ctx context.Context, method, album string, ids []string) error {
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		var res []struct {
			ID      string `json:"id"`
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if err := c.do(ctx, method, "/albums/"+url.PathEscape(album)+"/assets", nil,
			map[string]any{"ids": chunk}, &res); err != nil {
			return err
		}
		for _, r := range res {
			// "duplicate" on add and "not_found" on remove mean the album
			// already is as wanted.
			if !r.Success && r.Error != "duplicate" && r.Error != "not_found" {
				return fmt.Errorf("%s album asset %s: %s", method, r.ID, r.Error)
			}
		}
	}
	return nil
}

// Person is a named person from face recognition.
type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// People lists every person, including hidden ones, page by page.
func (c *Client) People(ctx context.Context) ([]Person, error) {
	var out []Person
	for page := 1; page < 1000; page++ {
		var r struct {
			People      []Person `json:"people"`
			HasNextPage bool     `json:"hasNextPage"`
		}
		q := url.Values{"withHidden": {"true"}, "page": {fmt.Sprint(page)}, "size": {"500"}}
		if err := c.do(ctx, http.MethodGet, "/people", q, nil, &r); err != nil {
			return nil, err
		}
		out = append(out, r.People...)
		if !r.HasNextPage {
			break
		}
	}
	return out, nil
}

// parseUTC reads a timeline timestamp. Immich v3.4 sends UTC without a zone
// suffix ("2025-06-30T15:14:06.783"); older versions send RFC 3339.
func parseUTC(v string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t.UTC(), nil
	}
	return time.ParseInLocation("2006-01-02T15:04:05.999999999", v, time.UTC)
}
