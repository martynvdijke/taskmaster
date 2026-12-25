// Command taskmaster runs the Taskmaster Points server.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"taskmaster/internal/api"
	"taskmaster/internal/store"
)

//go:embed all:web
var webAssets embed.FS

// Version is bumped by semantic-release.
var Version = "1.12.0"

// defaultAddr derives the listen address from PORT (default 8080).
// An explicit -addr flag overrides this.
func defaultAddr() string {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	return ":" + port
}

// defaultDBPath resolves the database path. TM_DB wins over DATABASE_PATH,
// which is supported as an alias for the homelab env-file shape.
func defaultDBPath() string {
	if v := os.Getenv("TM_DB"); v != "" {
		return v
	}
	if v := os.Getenv("DATABASE_PATH"); v != "" {
		return v
	}
	return "./taskmaster.db"
}

// backupInterval reads TM_BACKUP_INTERVAL_HOURS (default 24). A value of 0
// disables the scheduler; malformed values fall back to the default.
func backupInterval() time.Duration {
	raw := os.Getenv("TM_BACKUP_INTERVAL_HOURS")
	if raw == "" {
		raw = "24"
	}
	hours, err := strconv.Atoi(raw)
	if err != nil || hours < 0 {
		hours = 24
	}
	return time.Duration(hours) * time.Hour
}

// backupRetentionDays reads TM_BACKUP_RETENTION_DAYS (default 14).
func backupRetentionDays() int {
	raw := os.Getenv("TM_BACKUP_RETENTION_DAYS")
	if raw == "" {
		raw = "14"
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 0 {
		days = 14
	}
	return days
}

func main() {
	addr := flag.String("addr", defaultAddr(), "HTTP listen address (default from PORT, else :8080)")
	dbPath := flag.String("db", defaultDBPath(), "SQLite database path (env TM_DB, then DATABASE_PATH)")
	flag.Parse()

	api.Version = Version
	log.Printf("taskmaster %s", Version)

	password := os.Getenv("TM_ADMIN_PASSWORD")
	if password == "" {
		password = "changeme"
		log.Printf("!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!")
		log.Printf("!!! WARNING: TM_ADMIN_PASSWORD is not set.                !!!")
		log.Printf("!!! The admin password is the insecure default %q.     !!!", password)
		log.Printf("!!! Set TM_ADMIN_PASSWORD before exposing this server.   !!!")
		log.Printf("!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!")
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer st.Close()

	webRoot, err := fs.Sub(webAssets, "web")
	if err != nil {
		log.Fatalf("embed web assets: %v", err)
	}

	handler := api.New(st, password, webRoot).Handler()
	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if interval := backupInterval(); interval > 0 {
		go st.RunBackupScheduler(ctx, interval, backupRetentionDays())
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("taskmaster listening on %s (db %s)", *addr, *dbPath)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve: %v", err)
		}
	case <-ctx.Done():
		log.Printf("shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}
}
