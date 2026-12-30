// Command whatsapp-go is a single lightweight binary: an embedded OAuth 2.0
// authorization server, an MCP endpoint with WhatsApp tools (whatsmeow), a
// SQLite FTS5 message mirror, and owner-only web pages for setup and QR
// pairing. It runs as one small container behind a TLS-terminating proxy.
package main

import (
	"bufio"
	"context"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	_ "time/tzdata" // embed the timezone DB so any base image has America/Sao_Paulo

	"github.com/FernandoWahl/whatsapp-go/internal/backup"
	"github.com/FernandoWahl/whatsapp-go/internal/mcp"
	"github.com/FernandoWahl/whatsapp-go/internal/oauth"
	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/version"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
	"github.com/FernandoWahl/whatsapp-go/internal/web"
)

func main() {
	issuer := strings.TrimRight(env("ISSUER", "http://localhost:9200"), "/")
	dbPath := env("DB_PATH", "/data/wa.db")
	addr := env("ADDR", "0.0.0.0:9200")

	db, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("store: %v", err)
	}

	if len(os.Args) > 1 && os.Args[1] == "set-password" {
		setPassword(db)
		return
	}

	n, err := db.CountMessages()
	if err != nil {
		log.Fatalf("banco ilegível: %v", err)
	}
	log.Printf("banco aberto: %d mensagens", n)

	ow := owner.New(db)
	oa := oauth.NewServer(db, ow, issuer)

	waClient, err := wa.New(db)
	if err != nil {
		log.Fatalf("whatsapp: %v", err)
	}
	waClient.MediaDir = filepath.Join(filepath.Dir(dbPath), "media")
	bg, stop := context.WithCancel(context.Background())
	defer stop()
	waClient.TranscriberURL = strings.TrimRight(env("TRANSCRIBER_URL", ""), "/")
	go waClient.RunArchive(bg)
	go waClient.RunTranscription(bg)
	go waClient.RunSchedule(bg)
	if err := waClient.Start(bg); err != nil {
		log.Printf("whatsapp start (segue servindo p/ parear): %v", err)
	}

	backups := backup.New(db, waClient, filepath.Join(filepath.Dir(dbPath), "backups"))
	go backups.Run(bg)

	webUI := web.New(db, ow, waClient, oa, backups, issuer)
	oa.LoggedIn = webUI.LoggedIn
	oa.KnownDevice = webUI.KnownDevice

	mux := http.NewServeMux()
	oa.Routes(mux) // /authorize, /token, /register, /.well-known/*, /revoke
	mux.Handle("/mcp", oa.RequireToken(mcp.NewHandler(db, waClient, issuer)))
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	webUI.Routes(mux) // /login, /logout and the owner-gated pages

	srv := &http.Server{Addr: addr, Handler: secure(mux), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("whatsapp-go %s ouvindo em %s (issuer %s)", version.Version, addr, issuer)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http: %v", err)
		}
	}()

	// Graceful shutdown: flush the WAL into the main DB file so a restart never
	// risks losing recent writes.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	stop()
	log.Println("encerrando: checkpoint do WAL e fechando")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	waClient.Disconnect()
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		log.Printf("checkpoint: %v", err)
	}
	_ = db.Close()
}

// setPassword handles "whatsapp-go set-password", reading the new password from
// the first line of stdin so it never shows up in the process list.
func setPassword(db *store.DB) {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		log.Fatalf("ler a senha: %v", err)
	}
	if err := owner.New(db).Reset(strings.TrimRight(line, "\r\n")); err != nil {
		log.Fatalf("redefinir a senha: %v", err)
	}
	log.Print("senha redefinida; sessões, aplicativos autorizados e o token fixo foram cortados")
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// secure rejects state-changing requests sent by other sites and keeps the
// pages out of frames. Referrer-Policy must not be no-referrer: that would
// blank the Origin header the cross-origin check relies on over plain HTTP.
func secure(next http.Handler) http.Handler {
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	}))
}
