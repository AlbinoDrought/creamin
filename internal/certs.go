package internal

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

type certStore struct {
	mu       sync.RWMutex
	certs    map[string]*tls.Certificate
	certsDir string
}

func newCertStore(certsDir string) *certStore {
	return &certStore{
		certs:    make(map[string]*tls.Certificate),
		certsDir: certsDir,
	}
}

func (cs *certStore) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	// prefer direct match
	if cert, ok := cs.certs[hello.ServerName]; ok {
		return cert, nil
	}
	// fallback to wildcard:
	if i := strings.IndexByte(hello.ServerName, '.'); i >= 0 {
		// if hello.ServerName = "creamy-videos2.example.com"
		// then hello.ServerName[i:] = "".example.com"
		// and wildcard = "*.example.com"
		wildcard := "*" + hello.ServerName[i:]
		if cert, ok := cs.certs[wildcard]; ok {
			return cert, nil
		}
	}
	return nil, fmt.Errorf("no certificate for %s", hello.ServerName)
}

func (cs *certStore) load() {
	certs := make(map[string]*tls.Certificate)

	filepath.WalkDir(cs.certsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".key") {
			return nil
		}

		base := strings.TrimSuffix(path, ".key")
		var certFile string
		for _, ext := range []string{".crt", ".cert", ".pem"} {
			if _, err := os.Stat(base + ext); err == nil {
				certFile = base + ext
				break
			}
		}
		if certFile == "" {
			return nil
		}

		cert, err := tls.LoadX509KeyPair(certFile, path)
		if err != nil {
			slog.Error("failed to load cert pair", "cert", certFile, "key", path, "error", err)
			return nil
		}

		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			slog.Error("failed to parse certificate", "cert", certFile, "error", err)
			return nil
		}
		cert.Leaf = leaf

		hostnames := make([]string, 0, len(leaf.DNSNames)+1)
		if leaf.Subject.CommonName != "" {
			hostnames = append(hostnames, leaf.Subject.CommonName)
		}
		// bind by dns name too, for wildcard certs :)
		hostnames = append(hostnames, leaf.DNSNames...)

		for _, hostname := range hostnames {
			if existing, ok := certs[hostname]; ok {
				if existing.Leaf.NotAfter.After(leaf.NotAfter) {
					continue
				}
			}
			certCopy := cert
			certs[hostname] = &certCopy
		}

		return nil
	})

	cs.mu.Lock()
	cs.certs = certs
	cs.mu.Unlock()
	slog.Info("loaded TLS certificates", "count", len(certs))
}

func (cs *certStore) watch(ctx context.Context) {
	cs.load()

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		slog.Error("failed to create fsnotify watcher, using polling only", "error", err)
		watcher = nil
	}

	if watcher != nil {
		filepath.WalkDir(cs.certsDir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if err := watcher.Add(path); err != nil {
					slog.Error("failed to watch directory", "path", path, "error", err)
				}
			}
			return nil
		})
		defer watcher.Close()
	}

	pollTicker := time.NewTicker(19 * time.Hour)
	defer pollTicker.Stop()

	var debounce *time.Timer

	for {
		select {
		case <-ctx.Done():
			if debounce != nil {
				debounce.Stop()
			}
			return
		case <-pollTicker.C:
			cs.load()
		case _, ok := <-watcherEvents(watcher):
			if !ok {
				watcher = nil
				continue
			}
			if debounce != nil {
				debounce.Stop()
			}
			debounce = time.AfterFunc(2*time.Second, cs.load)
		case err, ok := <-watcherErrors(watcher):
			if !ok {
				watcher = nil
				continue
			}
			slog.Error("fsnotify error", "error", err)
		}
	}
}

func watcherEvents(w *fsnotify.Watcher) <-chan fsnotify.Event {
	if w == nil {
		return nil
	}
	return w.Events
}

func watcherErrors(w *fsnotify.Watcher) <-chan error {
	if w == nil {
		return nil
	}
	return w.Errors
}
