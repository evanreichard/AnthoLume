// Test-only composition of the production router, with a disposable seeded catalog.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"reichard.io/antholume/api"
	"reichard.io/antholume/config"
	"reichard.io/antholume/database"
)

func main() {
	root := flag.String("root", "", "checkout containing compiled assets and templates")
	data := flag.String("data", "", "isolated synthetic data directory")
	flag.Parse()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	origin := "http://" + listener.Addr().String()
	c := &config.Config{
		Version: "browser-test", ConfigPath: *data, DataPath: *data, DBType: "sqlite", DBName: "browser",
		PublicOrigin: origin, RegistrationEnabled: true,
		CookieAuthKey: "synthetic-browser-test-cookie-auth-key-not-for-production-123456789",
	}
	c.EnsureDirectories()
	db := database.NewMgr(c)
	defer db.DB.Close()
	tx, err := db.DB.Begin()
	if err != nil {
		panic(err)
	}
	for i := 1; i <= 30; i++ {
		_, err = tx.Exec(`INSERT INTO documents (id,title,author,filepath,description,words,created_at)
			VALUES(?,?,?,?,?,?,'2020-01-01T00:00:00Z')`, fmt.Sprintf("book_%03d", i), fmt.Sprintf("Public book %02d", i),
			"Synthetic Author", "public.epub", "<script>window.__untrusted = true</script>", 10000)
		if err != nil {
			panic(err)
		}
	}
	if err = tx.Commit(); err != nil {
		panic(err)
	}
	app, err := api.NewAPI(db, c, os.DirFS(*root))
	if err != nil {
		panic(err)
	}
	// Close speculative browser connections before graceful shutdown times out.
	server := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 2 * time.Second}
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)
	failure := make(chan error, 1)
	go func() { failure <- server.Serve(listener) }()
	json.NewEncoder(os.Stdout).Encode(map[string]string{"origin": origin})
	select {
	case <-done:
	case err = <-failure:
		panic(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = server.Shutdown(ctx); err != nil {
		panic(err)
	}
	if err = app.Shutdown(ctx); err != nil {
		panic(err)
	}
}
