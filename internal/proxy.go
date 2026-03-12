package internal

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
)

func proxyHandler(routes *routeTable, tracker *scaleTracker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hostname := stripPort(r.Host)

		rt, ok := routes.Lookup(hostname)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		tracker.Touch(hostname)

		if !rt.Running && rt.ScaleToZero {
			if err := tracker.WakeAndWait(r.Context(), rt); err != nil {
				http.Error(w, "service unavailable", http.StatusServiceUnavailable)
				return
			}
			rt, ok = routes.Lookup(hostname)
			if !ok || !rt.Running {
				http.Error(w, "service unavailable", http.StatusServiceUnavailable)
				return
			}
		}

		if !rt.Running || rt.IPAddress == "" {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}

		target := &url.URL{
			Scheme: "http",
			Host:   net.JoinHostPort(rt.IPAddress, rt.Port),
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.ServeHTTP(w, r)
	})
}

func redirectHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := fmt.Sprintf("https://%s%s", r.Host, r.RequestURI)
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})
}

func stripPort(host string) string {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		return host
	}
	return h
}
