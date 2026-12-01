// Command immich-memories-album keeps Immich albums filled with photos
// taken around today's date in earlier years. See README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // TZ works in the distroless image, which has no zoneinfo
)

var version = "dev"

const (
	runAtHour, runAtMinute = 0, 5
	retryEvery             = 10 * time.Minute
	retries                = 6
)

func main() {
	once := flag.Bool("once", false, "run one update and exit (for cron or a manual run)")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	cfg, err := LoadConfig(os.Getenv, osReadFile)
	if err != nil {
		log.Error("configuration", "err", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	s := &Syncer{
		c:   NewClient(cfg.ImmichURL, cfg.APIKey),
		cfg: cfg, log: log, now: time.Now,
		rnd: rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
	}
	log.Info("starting", "version", version, "albums", len(cfg.Albums), "tz", time.Local.String())

	if *once {
		if err := s.Run(ctx); err != nil {
			log.Error("update failed", "err", err)
			os.Exit(1)
		}
		return
	}
	for {
		runWithRetries(ctx, s, log)
		next := nextRun(time.Now())
		log.Info("next update", "at", next.Format("2006-01-02 15:04 MST"))
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
	}
}

// runWithRetries runs an update, and on failure retries every 10 minutes up
// to 6 times. A permission error is not retried: only a new key fixes it.
func runWithRetries(ctx context.Context, s *Syncer, log *slog.Logger) {
	for attempt := 0; ; attempt++ {
		err := s.Run(ctx)
		if err == nil {
			return
		}
		var pe *PermissionError
		if errors.As(err, &pe) || attempt >= retries || ctx.Err() != nil {
			log.Error("update failed; albums not yet updated are left as they were", "err", err)
			return
		}
		log.Warn("update failed, will retry", "err", err, "retry_in", retryEvery.String(),
			"attempt", fmt.Sprintf("%d/%d", attempt+1, retries))
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryEvery):
		}
	}
}

// nextRun is the next 00:05 local time after now.
func nextRun(now time.Time) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), runAtHour, runAtMinute, 0, 0, now.Location())
	if !t.After(now) {
		t = time.Date(now.Year(), now.Month(), now.Day()+1, runAtHour, runAtMinute, 0, 0, now.Location())
	}
	return t
}
