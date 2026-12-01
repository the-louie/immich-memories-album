# immich-memories-album

Keeps an [Immich](https://immich.app) album filled with "on this day" photos from earlier years, rebuilt every night. Add the album to [Immich Kiosk](https://github.com/damongolding/immich-kiosk), a photo frame or any Immich client, and you get a memories slideshow that just works.

> Status: in development. This README describes the agreed design; settings may still change before the first release.

## Required API key permissions

Create an API key in Immich under **Account Settings → API Keys**. Tick **exactly these 7 permissions** and nothing else:

| Permission | Why the job needs it |
|---|---|
| `album.read` | Find the target album by name |
| `album.create` | Create the album if it does not exist yet |
| `albumAsset.create` | Add photos to the album |
| `albumAsset.delete` | Remove photos that are no longer in today's date window |
| `timeline.read` | Find photos by date, including partner-shared photos and favourites, filtered by album or person |
| `asset.read` | Required by Immich (v3.4) for the timeline calls above, on top of `timeline.read` |
| `person.read` | Turn the person names in the config into ids for the include/exclude people lists |

Do **not** give the key any `asset.*` write permission (`asset.update`, `asset.delete`, `asset.upload`, ...), `album.delete` or any admin permission: the job never needs them. A key with fewer permissions than listed fails at start-up with a message naming the missing permission.

The key belongs to one Immich user. The album is created in that user's account, and only that user's photos plus photos that partners share with that user (Immich partner sharing) can be picked.

## What it does

Every night at 00:05 (local time), and once when the container starts, for each album in the config:

1. Finds the photos that match the album's date rules in **earlier years** (this year is never included):
   - `days`: today's date ±N days (N = 0 is the exact date);
   - `iso_week`: Monday to Sunday of the current ISO week number (week 53 falls back to week 52 in years without a week 53).
   Several rules in one album are merged.
2. Keeps only photos from the configured sources: include albums (empty = whole library), minus exclude albums, include/exclude people. Archived and locked photos are never included. Photos, videos or both.
3. Applies the per-year cap: favourites first, then a random fill up to the cap.
4. Makes the album contain exactly that set: adds what is missing, removes what is no longer in the set. The album may be empty on a day with no matches.

If Immich cannot be reached or answers with an error, the job retries every 10 minutes, up to 6 times, and leaves the album unchanged until a run succeeds. An album is never left half-updated.

## Configuration

Secrets come from the environment; the album rules come from a YAML file.

| Variable | Required | Example |
|---|---|---|
| `IMMICH_URL` | yes | `http://immich-server:2283` |
| `IMMICH_API_KEY` | yes | the key created above |
| `TZ` | recommended | `Europe/Stockholm` (decides when "today" starts) |
| `CONFIG_FILE` | no | default `/config/config.yaml` |

```yaml
albums:
  - name: Memories            # created if missing
    rules:
      - days: 3               # today ±3 days in earlier years
    include_albums: []        # album names or ids; empty = whole library
    exclude_albums: []
    include_people: []        # person names or ids
    exclude_people: []
    media: [photo, video]     # or [photo]
    per_year_cap: 25          # 0 = no cap
    oldest_year: 0            # ignore photos before this year (0 = no limit)
```

## Running with Docker Compose

```yaml
services:
  memories-album:
    image: ghcr.io/the-louie/immich-memories-album:latest
    restart: unless-stopped
    environment:
      IMMICH_URL: http://immich-server:2283
      IMMICH_API_KEY: ${MEMORIES_ALBUM_API_KEY}
      TZ: Europe/Stockholm
    volumes:
      - ./memories-album/config.yaml:/config/config.yaml:ro
```

Then add the album to Immich Kiosk's `albums` list, and set `memories: false` there if you only want this album's memories.

## Licence

MIT
