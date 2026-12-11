# immich-memories-album

Keeps an [Immich](https://immich.app) album filled with "on this day" photos from earlier years, rebuilt every night. Add the album to [Immich Kiosk](https://github.com/damongolding/immich-kiosk), a photo frame or any Immich client, and you get a memories slideshow that just works.

> Status: first version, tested against Immich v3.4.2. Settings may still change before 1.0.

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

Do **not** give the key any `asset.*` write permission (`asset.update`, `asset.delete`, `asset.upload`, ...), `album.delete` or any admin permission: the job never needs them. A key with fewer permissions than listed is reported at start-up with a message naming the missing permission; in daemon mode the job then waits for the next night instead of exiting.

The key belongs to one Immich user. The album is created in that user's account, and only that user's photos plus photos that partners share with that user (Immich partner sharing) can be picked.

## What it does

Every night at 00:05 (local time), and once when the container starts, for each album in the config:

1. Finds the photos that match the album's date rules in **earlier years** (this year is not included, except that a window crossing New Year, such as 30 December ±3 days, also takes 1–2 January of the current year as part of last year's window):
   - `days`: today's date ±N days (N = 0 is the exact date);
   - `iso_week`: Monday to Sunday of the current ISO week number (week 53 falls back to week 52 in years without a week 53).
   Several rules in one album are merged.
2. Keeps only photos from the configured sources. With no `include_albums` and no `include_people`, the source is the whole library of the key's user plus partner-shared photos; otherwise it is every photo in any of the listed albums or with any of the listed people. Photos in an `exclude_albums` album or with an `exclude_people` person are then removed. Archived, locked and trashed photos are never included. Photos, videos or both.
3. Applies the per-year cap: favourites first, then a random fill up to the cap.
4. Makes the album contain exactly that set: adds what is missing, removes what is no longer in the set. The album may be empty on a day with no matches.

**The job owns the album's contents.** Anything you add to it by hand is removed on the next run. To protect albums you made yourself, the job only takes over an album **by name** if it created that album (it writes a note in the album's description) or the album is empty. If you already have a non-empty album with the configured name, the job stops with an error instead: pick another name, or put that album's `id` in the config, which tells the job it may rewrite it. An `id` must be an album the key's user owns; albums shared with you are never touched.

Upgrading from 0.1.0: albums created by 0.1.0 carry no description note, so a run by name stops with the error above. Put the album's `id` in the config (or add the note from the error text to its description) once.

If Immich cannot be reached or answers with an error, the job retries every 10 minutes, up to 6 times, and leaves the album as it was until a run succeeds. An update adds the new photos before it removes the old ones, so a failure in between leaves extra photos, never a gap. If Immich answers but reports an empty timeline for a source (which can happen while it restarts or re-indexes), the run fails and the album is left as it was. A missing permission is not retried: the log names it, and only a new key fixes it.

"Earlier years" and "today" use the photo's own local date (the time zone it was taken in), and `TZ` decides when today starts.

## Configuration

Secrets come from the environment; the album rules come from a YAML file.

| Variable | Required | Example |
|---|---|---|
| `IMMICH_URL` | yes | `http://immich-server:2283` |
| `IMMICH_API_KEY` | yes (or `IMMICH_API_KEY_FILE`) | the key created above |
| `IMMICH_API_KEY_FILE` | no | a file holding the key, e.g. a Docker secret |
| `TZ` | recommended | `Europe/Stockholm` (decides when "today" starts) |
| `CONFIG_FILE` | no | default `/config/config.yaml` |

Copy [`config.example.yaml`](config.example.yaml); every key is explained there:

```yaml
# immich-memories-album: one block per album. See README.md.
albums:
  - name: Memories            # found by name among your own albums; created if missing
    # id: 00000000-0000-0000-0000-000000000000   # or give the album id instead
    rules:                    # several rules are merged
      - days: 3               # today ±3 days in earlier years (0 = the exact date)
      # - iso_week: true      # Monday-Sunday of this ISO week in earlier years
    include_albums: []        # album names or ids; empty = whole library (+ partner shares)
    exclude_albums: []
    include_people: []        # person names or ids
    exclude_people: []
    media: [photo, video]     # or [photo] / [video]
    per_year_cap: 25          # favourites first, then random; 0 = no cap
    oldest_year: 0            # ignore photos dated before this year; 0 = no limit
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

## Running it once

`immich-memories-album -once` runs one update and exits (exit code 1 on failure), for cron or to try a config.

## Licence

MIT
