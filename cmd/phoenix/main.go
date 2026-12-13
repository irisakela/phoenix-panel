// Command phoenix runs the Phoenix panel.
//
//	phoenix serve     start the web server (runs pending migrations first)
//	phoenix migrate   create or adopt the database schema and exit
//	phoenix version   print the version
//
// plus the management commands in commands.go (user:make, environment:setup
// and so on; Pterodactyl's "p:" prefix is accepted too) and, on Windows, the
// service:* commands in service_windows.go. Run `phoenix help`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/config"
	"github.com/sylphiras/phoenix-panel/internal/database"
	"github.com/sylphiras/phoenix-panel/internal/eggs"
	"github.com/sylphiras/phoenix-panel/internal/server"
	"github.com/sylphiras/phoenix-panel/internal/version"

	"github.com/jmoiron/sqlx"
)

func main() {
	// Under the Windows service manager there is no console: the service
	// handler cancels the context on stop and records errors in the log.
	if isWindowsService() {
		if err := runAsService(func(ctx context.Context) error { return run(ctx, os.Args[1:]) }); err != nil {
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "phoenix:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("phoenix", flag.ContinueOnError)
	envFile := fs.String("env", ".env", "path to the .env file (a Pterodactyl .env works as is)")
	debug := fs.Bool("debug", false, "enable debug logging")
	logFile := fs.String("log", "", "write the log to this file instead of the console")
	fs.Usage = func() {
		w := fs.Output()
		fmt.Fprintln(w, "Usage: phoenix [-env file] <command> [command flags]")
		fmt.Fprintln(w, "\nCommands:")
		fmt.Fprintf(w, "  %-22s %s\n", "serve", "run migrations and start the web server")
		fmt.Fprintf(w, "  %-22s %s\n", "migrate", "create or adopt the database schema")
		fmt.Fprintf(w, "  %-22s %s\n", "version", "print the version")
		for _, c := range commands {
			fmt.Fprintf(w, "  %-22s %s\n", c.name, c.help)
		}
		fmt.Fprintln(w, "\nRun `phoenix <command> -h` for a command's flags.\n\nGlobal flags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	var out io.Writer = os.Stderr
	if *logFile != "" {
		f, err := openLogFile(*logFile)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}))

	if c := findCommand(fs.Arg(0)); c != nil {
		return c.run(ctx, &globals{envFile: *envFile, logFile: *logFile, debug: *debug}, fs.Args()[1:])
	}
	switch cmd := fs.Arg(0); cmd {
	case "help", "-h", "--help":
		fs.Usage()
		return nil
	case "version":
		fmt.Printf("phoenix %s (%s)\n", version.Version, version.Commit)
		return nil
	case "migrate":
		cfg, err := config.Load(*envFile)
		if err != nil {
			return err
		}
		return migrate(ctx, cfg, log)
	case "serve", "":
		cfg, err := config.Load(*envFile)
		if err != nil {
			log.Error("loading the configuration", "error", err)
			return err
		}
		if err := migrate(ctx, cfg, log); err != nil {
			log.Error("preparing the database", "error", err)
			return err
		}
		if err := serve(ctx, cfg, log); err != nil {
			log.Error("server stopped", "error", err)
			return err
		}
		return nil
	default:
		fs.Usage()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func migrate(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	db, err := sqlx.Open("mysql", cfg.DB.DSN(true))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("connecting to database: %w", err)
	}
	status, err := database.Migrate(ctx, db, log)
	if err != nil {
		return err
	}
	log.Info("database ready", "existing_pterodactyl", status.ExistingPterodactyl, "applied", len(status.Applied))
	// A database Phoenix just created gets Pterodactyl's default nests and
	// eggs, as `php artisan migrate --seed` does on a new panel.
	if slices.Contains(status.Applied, database.BaselineVersion) {
		res, err := eggs.Seed(ctx, db)
		if err != nil {
			return fmt.Errorf("adding the default eggs: %w", err)
		}
		log.Info("added the default nests and eggs", "nests", res.NestsCreated, "eggs", res.EggsCreated)
	}
	return nil
}

func serve(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	db, err := database.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer db.Close()

	app := server.New(cfg, db, log)
	go app.Background(ctx)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           app.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	servers := []*http.Server{srv}
	listen := []func() error{srv.ListenAndServe}
	scheme := "http"

	if cfg.TLS.Enabled() {
		tlsConfig, plain, err := builtinTLS(cfg, log, app)
		if err != nil {
			return err
		}
		scheme = "https"
		srv.TLSConfig = tlsConfig
		// The certificate comes from TLSConfig, so no file names here.
		listen[0] = func() error { return srv.ListenAndServeTLS("", "") }
		if cfg.TLS.RedirectListen != "" {
			redirect := &http.Server{
				Addr:              cfg.TLS.RedirectListen,
				Handler:           plain,
				ReadHeaderTimeout: 10 * time.Second,
				IdleTimeout:       30 * time.Second,
			}
			servers = append(servers, redirect)
			listen = append(listen, func() error {
				log.Info("redirecting http to https", "addr", redirect.Addr)
				return redirect.ListenAndServe()
			})
		}
	}

	errc := make(chan error, len(servers))
	log.Info("phoenix listening", "addr", cfg.Listen, "scheme", scheme, "version", version.Version)
	if strings.HasPrefix(cfg.AppURL, "http://") && !config.LocalURL(cfg.AppURL) {
		log.Warn("APP_URL uses http. Wings' remote:, install commands and e-mail links are built from it, and browsers block server consoles on http panels with https nodes. Set APP_URL to https:// once the panel has a certificate.", "app_url", cfg.AppURL)
	}
	for _, l := range listen {
		go func() { errc <- l() }()
	}

	shutdown := func() error {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var first error
		for _, s := range servers {
			if err := s.Shutdown(shutdownCtx); err != nil && first == nil {
				first = err
			}
		}
		return first
	}

	select {
	case err := <-errc:
		_ = shutdown()
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		log.Info("shutting down")
		return shutdown()
	}
}

// openLogFile opens path for appending. A log over 10 MB is renamed to
// path.1 first (replacing an older one), so it cannot fill the disk.
func openLogFile(path string) (*os.File, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("creating the log folder: %w", err)
		}
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > 10<<20 {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return nil, fmt.Errorf("opening the log file: %w", err)
	}
	return f, nil
}
