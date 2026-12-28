// Exemplar is a self-hosted place to write.
package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/navanchauhan/exemplar-public/internal/porter"
	"github.com/navanchauhan/exemplar-public/internal/server"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

var version = "dev"

const usage = `Usage: exemplar <command>

  serve                 run the server
  login-link            print a one-time link that signs a browser in as the author
  import <zip>          import an Outline export or a folder of Markdown
  archive <file.zip>    save everything to one file
  restore <file.zip>    fill empty storage from an archive

Settings come from the environment:
  EXEMPLAR_URL                 address people use, such as https://write.example.net
  EXEMPLAR_ADDR                address to listen on (default 127.0.0.1:8090)
  EXEMPLAR_DATA                where to keep everything (default ./data)
  EXEMPLAR_OWNER_EMAIL         the author's email in Pocket ID
  EXEMPLAR_OIDC_ISSUER         Pocket ID address
  EXEMPLAR_OIDC_CLIENT_ID
  EXEMPLAR_OIDC_CLIENT_SECRET
  EXEMPLAR_OWNER_TOKEN         optional bearer token with the author's full access
  EXEMPLAR_ANTHROPIC_KEY       optional, lets shared pages ask a model
  EXEMPLAR_MODEL               optional, the model they ask
  EXEMPLAR_LIVE_CLIENTS        browsers that may show live work (see README), or none
`

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "exemplar:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	cfg := server.Config{
		Addr: env("EXEMPLAR_ADDR", "127.0.0.1:8090"), Data: env("EXEMPLAR_DATA", "data"), Version: version,
		EventTwin: os.Getenv("EXEMPLAR_EVENT_TWIN"), LiveClients: env("EXEMPLAR_LIVE_CLIENTS", server.DefaultLiveClients),
		OwnerToken: os.Getenv("EXEMPLAR_OWNER_TOKEN"), OwnerEmail: os.Getenv("EXEMPLAR_OWNER_EMAIL"),
		Issuer: os.Getenv("EXEMPLAR_OIDC_ISSUER"), ClientID: os.Getenv("EXEMPLAR_OIDC_CLIENT_ID"), Secret: os.Getenv("EXEMPLAR_OIDC_CLIENT_SECRET"),
		AnthropicKey: os.Getenv("EXEMPLAR_ANTHROPIC_KEY"), AnthropicURL: os.Getenv("EXEMPLAR_ANTHROPIC_URL"), SampleModel: env("EXEMPLAR_MODEL", "claude-opus-5-6"),
	}
	cfg.URL = strings.TrimRight(env("EXEMPLAR_URL", "http://"+cfg.Addr), "/")
	if cfg.OwnerToken != "" && len(cfg.OwnerToken) < 24 {
		return errors.New("EXEMPLAR_OWNER_TOKEN must be at least 24 characters")
	}
	st, err := store.Open(cfg.Data)
	if err != nil {
		return err
	}
	defer st.Close()
	need := func() (string, error) {
		if len(args) != 2 {
			return "", fmt.Errorf("%s needs one file name", args[0])
		}
		return args[1], nil
	}
	switch args[0] {
	case "serve":
		return serve(cfg, st)
	case "login-link":
		c, err := st.NewCode()
		if err == nil {
			fmt.Println(cfg.URL + "/auth/once/" + c)
		}
		return err
	case "restore", "import":
		name, err := need()
		if err != nil {
			return err
		}
		z, err := zip.OpenReader(name)
		if err != nil {
			return err
		}
		defer z.Close()
		if args[0] == "restore" {
			n, err := st.Restore(&z.Reader)
			if err == nil {
				fmt.Printf("Restored %d documents. Share links and agent tokens are not part of an archive; make new ones. Shared pages are private until you open them again.\n", n)
			}
			return err
		}
		r, err := porter.Import(st, store.OwnerPrincipal("Author"), &z.Reader)
		if err != nil {
			return err
		}
		fmt.Printf("%d documents: %d new, %d updated, %d unchanged. %d files, %d links kept.\n", r.Documents, r.Created, r.Updated, r.Unchanged, r.Assets, r.Links)
		for _, w := range r.Warnings {
			fmt.Println("  " + w)
		}
		return nil
	case "archive":
		name, err := need()
		if err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(name), ".exemplar-archive-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if err := st.Archive(f); err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
		return os.Rename(f.Name(), name)
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
}

func serve(cfg server.Config, st *store.Store) error {
	h, err := server.New(cfg, st)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: cfg.Addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, BaseContext: func(net.Listener) context.Context { return ctx }}
	l, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	slog.Info("writing at", "url", cfg.URL, "listen", cfg.Addr, "data", cfg.Data, "version", version)
	delivered := make(chan struct{})
	go func() { defer close(delivered); h.RunDeliveries(ctx) }()
	defer func() { stop(); <-delivered }()
	fail := make(chan error, 1)
	go func() { fail <- srv.Serve(l) }()
	select {
	case err := <-fail:
		return err
	case <-ctx.Done():
	}
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if srv.Shutdown(c) != nil {
		srv.Close()
	}
	return nil
}
