package internal

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/docker/docker/client"
)

func Run() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	certsDir := "/certs"
	if dir := os.Getenv("CREAMIN_CERTS_DIR"); dir != "" {
		certsDir = dir
	}

	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		slog.Error("failed to create Docker client", "error", err)
		os.Exit(1)
	}
	defer cli.Close()

	certs := newCertStore(certsDir)
	go certs.watch(ctx)

	routes := newRouteTable()
	dw := newDockerWatcher(cli, routes)
	go dw.watch(ctx)

	tracker := newScaleTracker(dw, routes)
	go tracker.runStopLoop(ctx)

	httpServer := &http.Server{
		Addr:    ":80",
		Handler: redirectHandler(),
	}

	tlsConfig := &tls.Config{
		GetCertificate: certs.GetCertificate,
	}
	httpsServer := &http.Server{
		Addr:    ":443",
		Handler: proxyHandler(routes, tracker),
	}

	go func() {
		slog.Info("starting HTTP server", "addr", ":80")
		ln, err := net.Listen("tcp", ":80")
		if err != nil {
			slog.Error("failed to listen on :80", "error", err)
			cancel()
			return
		}
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP server error", "error", err)
			cancel()
		}
	}()

	go func() {
		slog.Info("starting HTTPS server", "addr", ":443")
		ln, err := net.Listen("tcp", ":443")
		if err != nil {
			slog.Error("failed to listen on :443", "error", err)
			cancel()
			return
		}
		tlsLn := tls.NewListener(ln, tlsConfig)
		if err := httpsServer.Serve(tlsLn); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTPS server error", "error", err)
			cancel()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	httpServer.Shutdown(shutdownCtx)
	httpsServer.Shutdown(shutdownCtx)

	slog.Info("bye bye :)")
}
