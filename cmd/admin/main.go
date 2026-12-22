// Command admin runs one-off maintenance: migrate, purge old data, refresh the ss.com and rrr.lt codebooks and the
// CSDD inspection table.
//
//	admin migrate
//	admin purge [-older-than 720h]
//	admin ss-codebook [-only cars|flats]
//	admin rrr-codebook
//	admin csdd-inspections [-years 3] [-file path:year]
//	admin dlq list [-limit 50] <topic>
//	admin dlq replay <topic>
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/A1nar-S/advertisiment-monitoring/internal/app"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/history"
	"github.com/A1nar-S/advertisiment-monitoring/internal/listings"
	"github.com/A1nar-S/advertisiment-monitoring/internal/matching"
	"github.com/A1nar-S/advertisiment-monitoring/internal/notifications"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/config"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/db"
	"github.com/A1nar-S/advertisiment-monitoring/internal/scraping/rrr"
	"github.com/A1nar-S/advertisiment-monitoring/internal/scraping/ss"
	"github.com/A1nar-S/advertisiment-monitoring/internal/subscriptions"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	_ = godotenv.Load() // optional

	if len(os.Args) < 2 {
		return fmt.Errorf("usage: admin migrate | purge [-older-than 720h] | ss-codebook [-only cars|flats] | rrr-codebook | csdd-inspections | dlq list|replay <topic>")
	}
	cmd, args := os.Args[1], os.Args[2:]
	if cmd == "dlq" {
		return dlq(args) // needs Kafka only
	}
	if cmd == "ss-codebook" {
		return ssCodebook(args) // needs no database
	}
	if cmd == "rrr-codebook" {
		return rrrCodebook(args) // needs no database
	}
	if cmd == "csdd-inspections" {
		return csddInspections(args) // needs no database
	}

	cfg, err := config.AdminFromEnv()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	// Maintenance acts for every slice's owner: it migrates them all, and
	// each slice purges its own tables.
	reg := app.KnownSources(0, 0)
	store := listings.NewService(pool, listings.DefaultSeedWindow)
	subs := subscriptions.NewService(pool, reg, cfg.FeedCollapseAt)
	match := matching.NewService(pool, subs, reg)
	// No Notifier is needed for maintenance, only the deliveries table.
	notify := notifications.NewService(pool, 0)
	gemScans := gems.NewService(pool)
	abroad := history.NewService(pool, 0)
	for _, m := range []func(context.Context) error{store.Migrate, subs.Migrate, match.Migrate, notify.Migrate, gemScans.Migrate, abroad.Migrate} {
		if err := m(ctx); err != nil {
			return err
		}
	}

	switch cmd {
	case "migrate":
		slog.Info("migrated")
		return nil

	case "purge":
		fs := flag.NewFlagSet("purge", flag.ExitOnError)
		olderThan := fs.Duration("older-than", cfg.Retention, "delete data not seen for this long")
		_ = fs.Parse(args)

		n, err := store.Purge(ctx, *olderThan)
		if err != nil {
			return fmt.Errorf("purge listings: %w", err)
		}
		// Matches and deliveries outlive listings so a re-scraped old ad is not
		// announced twice; hence the 2x.
		m, err := match.Purge(ctx, 2**olderThan)
		if err != nil {
			return fmt.Errorf("purge matches: %w", err)
		}
		d, err := notify.PurgeDeliveries(ctx, 2**olderThan)
		if err != nil {
			return fmt.Errorf("purge deliveries: %w", err)
		}
		if err := subs.PurgeExpiredAuth(ctx); err != nil {
			return fmt.Errorf("purge logins: %w", err)
		}
		slog.Info("purged", "listings", n, "matches", m, "deliveries", d, "older_than", olderThan.Round(time.Second))
		return nil
	}
	return fmt.Errorf("unknown command %q", cmd)
}

// ssCodebook refreshes the ss.com codebook snapshots (cars, flats) from the
// live search forms: about one request per make or region, REQUEST_GAP_SECONDS
// apart.
func ssCodebook(args []string) error {
	fs := flag.NewFlagSet("ss-codebook", flag.ExitOnError)
	dir := fs.String("dir", "internal/scraping/ss/codebook", "where to write the snapshots")
	only := fs.String("only", "", "cars or flats; empty = both")
	_ = fs.Parse(args)

	sc, err := config.ScraperFromEnv()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := ss.NewClient(sc.RequestTimeout)

	builds := map[string]func(context.Context, time.Duration) (*ss.Codebook, error){
		"cars": c.BuildCarsCodebook, "flats": c.BuildFlatsCodebook,
	}
	for _, name := range []string{"cars", "flats"} {
		if *only != "" && *only != name {
			continue
		}
		cb, err := builds[name](ctx, sc.RequestGap)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		raw, err := cb.MarshalIndent()
		if err != nil {
			return err
		}
		path := filepath.Join(*dir, name+".json")
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			return err
		}
		slog.Info("wrote codebook", "file", path, "fields", len(cb.Fields), "makes", len(cb.Makes), "regions", len(cb.Regions))
	}
	return nil
}

// rrrCodebook refreshes the rrr.lt taxonomy snapshot (part categories, makes
// and models): one API request.
func rrrCodebook(args []string) error {
	fs := flag.NewFlagSet("rrr-codebook", flag.ExitOnError)
	out := fs.String("out", "internal/scraping/rrr/codebook/parts.json", "where to write the snapshot")
	timeout := fs.Duration("timeout", time.Minute, "request timeout")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cb, err := rrr.NewClient(*timeout).BuildCodebook(ctx)
	if err != nil {
		return err
	}
	raw, err := cb.MarshalIndent()
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, raw, 0o644); err != nil {
		return err
	}
	models := 0
	for _, m := range cb.Makes {
		models += len(m.Models)
	}
	slog.Info("wrote codebook", "file", *out, "categories", len(cb.Categories), "makes", len(cb.Makes), "models", models)
	return nil
}
