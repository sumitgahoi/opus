package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"opus/internal/auth"
	"opus/internal/inventory"
	"opus/internal/web"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(2)
		}
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	configFlag := flag.String("config", "", "configuration file")
	rootFlag := flag.String("root", "", "music folder to inventory")
	dbFlag := flag.String("database-url-file", "", "file containing the PostgreSQL connection URL")
	addr := flag.String("addr", "0.0.0.0:8080", "listen address")
	scanInterval := flag.Duration("scan-interval", 15*time.Minute, "rescan period; 0 disables the timer")
	cacheFlag := flag.String("artwork-cache", "/var/lib/opus/artwork", "local artwork cache directory")
	healthFlag := flag.Bool("healthcheck", false, "check the local service and exit")
	flag.Parse()
	if *healthFlag {
		return checkHealth(*addr)
	}

	cfg, err := resolveConfig(*configFlag, *rootFlag)
	if err != nil {
		return err
	}
	root, err := inventory.CleanRoot(cfg.MusicRoot)
	if err != nil {
		return err
	}
	databaseFile := *dbFlag
	if databaseFile == "" {
		databaseFile = cfg.DatabaseURLFile
	}
	databaseURL, err := inventory.ReadConnectionFile(databaseFile)
	if err != nil {
		return err
	}
	store, err := inventory.Open(databaseURL, *cacheFlag)
	if err != nil {
		return err
	}
	defer store.Close()

	authSvc := configuredAuth(cfg, *rootFlag != "", store)

	handler := web.New(root, store, authSvc)
	handler.Start(*scanInterval)
	server := &http.Server{
		Addr:              *addr,
		Handler:           handler.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on http://%s (health at /health)", *addr)
	return server.ListenAndServe()
}

func configuredAuth(cfg fileConfig, inventoryOnly bool, identities auth.IdentityStore) *auth.Service {
	if inventoryOnly {
		return nil
	}
	return auth.New(cfg.Auth, identities)
}
func checkHealth(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get("http://" + net.JoinHostPort(host, port) + "/health")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned %d", res.StatusCode)
	}
	return nil
}
