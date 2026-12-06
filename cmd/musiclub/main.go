// Command musiclub runs the music club server and its small admin subcommands.
//
//	musiclub                                    run the server
//	musiclub club add --name N [--slug S]       create a club, by default with a random slug
//	musiclub club list                          list the clubs and their links
//	musiclub club rotate --slug S               give a club a new random slug, e.g. if its link leaks
//	musiclub player add --club S --name N [--admin]
//	                                             add a player (the first admin has to come from here)
//	musiclub healthcheck                        GET /healthz (for Docker HEALTHCHECK)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"musiclub/internal/config"
	"musiclub/internal/db"
	"musiclub/internal/linkresolver"
	"musiclub/internal/media"
	"musiclub/internal/scheduler"
	"musiclub/internal/store"
	"musiclub/internal/web"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	if len(args) == 0 {
		return serve(cfg)
	}
	switch args[0] {
	case "healthcheck":
		return healthcheck(cfg)
	case "club":
		if len(args) >= 2 {
			switch args[1] {
			case "add":
				return clubAdd(cfg, args[2:])
			case "list":
				return clubList(cfg)
			case "rotate":
				return clubRotate(cfg, args[2:])
			}
		}
		return errors.New("usage: musiclub club add --name NAME [--slug SLUG] | list | rotate --slug SLUG")
	case "player":
		if len(args) >= 2 && args[1] == "add" {
			return playerAdd(cfg, args[2:])
		}
		return errors.New("usage: musiclub player add --club SLUG --name NAME [--admin]")
	default:
		return fmt.Errorf("unknown command %q (try: club add, club list, club rotate, player add, healthcheck)", args[0])
	}
}

func serve(cfg config.Config) error {
	if err := cfg.RequireSecret(); err != nil {
		return err
	}
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer database.Close()

	// Link matching is optional: without headers, players paste their own links.
	var provider linkresolver.Provider
	if cfg.YTMusicHeadersJSON != "" {
		if err := linkresolver.SetupYTMusic(cfg.YTMusicHeadersJSON); err != nil {
			return err
		}
		provider = linkresolver.NewYTMusicProvider()
	} else {
		slog.Info("YTMUSIC_HEADERS_JSON not set; link matching is disabled")
	}
	resolver := linkresolver.NewResolver(store.NewLinkCache(database), cfg.LinkCacheTTL, provider)

	var webOpts []web.Option
	if cfg.DownloadsEnabled {
		webOpts = append(webOpts, web.WithAudioDir(cfg.AudioDir))
	}
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           web.NewServer(database, cfg.CookieSecret, cfg.Location, resolver, webOpts...).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Bind the port first, so a second instance fails here rather than after it
	// has cleared the first one's download temp files.
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()

	// The worker is stopped and waited for on every way out of serve, before the
	// deferred database.Close above runs: it must not write to a closed database,
	// and its yt-dlp child must not outlive us.
	var worker sync.WaitGroup
	workerCtx, stopWorker := context.WithCancel(ctx)
	defer func() { stopWorker(); worker.Wait() }()

	// Audio downloads are optional: players can always listen from the link they
	// submitted. When enabled, problems with the setup stop startup instead of
	// leaving an app that looks healthy but never downloads.
	if cfg.DownloadsEnabled {
		yt, err := media.NewYTDLP(cfg.YTDLPPath, cfg.FFmpegPath)
		if err != nil {
			return err
		}
		if err := yt.Check(ctx); err != nil {
			return err
		}
		if err := media.Prepare(cfg.AudioDir); err != nil {
			return err
		}
		w := media.NewWorker(store.NewMedia(database), yt, cfg.AudioDir)
		worker.Go(func() { w.Run(workerCtx) })
		slog.Info("audio download worker started", "dir", cfg.AudioDir)
	} else {
		slog.Info("DOWNLOADS_ENABLED not set; audio downloads are disabled")
	}

	go scheduler.Run(ctx, store.NewRounds(database), 10*time.Minute)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	slog.Info("listening", "addr", srv.Addr, "db", cfg.DBPath)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func clubAdd(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("club add", flag.ContinueOnError)
	slug := fs.String("slug", "", "URL slug; anyone who knows it can use the club (default random)")
	name := fs.String("name", "", "display name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *slug == "" {
		*slug = store.NewSlug()
	}

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer database.Close()

	club, err := store.NewClubs(database).Create(context.Background(), *slug, *name)
	if err != nil {
		return err
	}
	fmt.Printf("created club %q at /c/%s\n", club.Name, club.Slug)
	return nil
}

func clubList(cfg config.Config) error {
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer database.Close()

	clubs, err := store.NewClubs(database).List(context.Background())
	if err != nil {
		return err
	}
	for _, c := range clubs {
		fmt.Printf("%s\t/c/%s\n", c.Name, c.Slug)
	}
	return nil
}

func clubRotate(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("club rotate", flag.ContinueOnError)
	slug := fs.String("slug", "", "the club's current slug")
	if err := fs.Parse(args); err != nil {
		return err
	}

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer database.Close()

	ctx := context.Background()
	clubs := store.NewClubs(database)
	club, err := clubs.BySlug(ctx, *slug)
	if err != nil {
		return fmt.Errorf("club %q: %w", *slug, err)
	}
	newSlug := store.NewSlug()
	if err := clubs.SetSlug(ctx, club.ID, newSlug); err != nil {
		return err
	}
	fmt.Printf("club %q is now at /c/%s\n", club.Name, newSlug)
	return nil
}

func playerAdd(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("player add", flag.ContinueOnError)
	slug := fs.String("club", "", "slug of the club to add the player to")
	name := fs.String("name", "", "player name")
	admin := fs.Bool("admin", false, "make the player an admin")
	if err := fs.Parse(args); err != nil {
		return err
	}

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer database.Close()

	ctx := context.Background()
	club, err := store.NewClubs(database).BySlug(ctx, *slug)
	if err != nil {
		return fmt.Errorf("club %q: %w", *slug, err)
	}
	p, err := store.NewPlayers(database).Create(ctx, club.ID, *name, *admin)
	if err != nil {
		return err
	}
	fmt.Printf("added %q to %q (admin: %t)\n", p.Name, club.Name, p.IsAdmin)
	return nil
}

func healthcheck(cfg config.Config) error {
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", cfg.Port) + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %s", resp.Status)
	}
	return nil
}
