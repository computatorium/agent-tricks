package dash

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/usage"
)

//go:embed web/*
var webAssets embed.FS

// RunWeb serves the dashboard at a loopback URL until ctx ends. The caller
// owns the usage session. ready receives the URL once the listener is bound.
func RunWeb(ctx context.Context, o Options, ready func(string)) (err error) {
	o.Device = nil
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m, err := newModel(ctx, o.withDefaults())
	if err != nil {
		return err
	}
	m.cancel = cancel
	if o.OpenUsage {
		m.screen = screenOverview
	} else if m.cfg.UsesDefault("dash.screen") {
		m.screen = screenAgents
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return failure.New("start the web dashboard", failure.Explain(err)).WithHint("ax dash")
	}
	defer listener.Close()
	handler, err := newWebHandler(m, listener.Addr().String())
	if err != nil {
		return err
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.guard(func() { m.refreshLoop(ctx) })
	}()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		handler.adoptRefreshes(ctx)
	}()
	defer func() {
		cancel()
		m.wg.Wait()
		err = errors.Join(err, m.failed())
	}()

	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	stopped := make(chan error, 1)
	go func() {
		stopped <- server.Serve(listener)
	}()
	if ready != nil {
		ready(handler.origin + "/#" + handler.token)
	}
	select {
	case err := <-stopped:
		return webServeError(err)
	case <-ctx.Done():
		deadline, release := context.WithTimeout(context.Background(), 3*time.Second)
		defer release()
		shutdown := server.Shutdown(deadline)
		if shutdown != nil {
			shutdown = errors.Join(shutdown, server.Close())
		}
		return errors.Join(webServeError(<-stopped), shutdown)
	}
}

func webServeError(err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("serve the web dashboard: %w", err)
}

type webHandler struct {
	m      *model
	host   string
	origin string
	token  string
	assets http.Handler

	changeMu sync.Mutex // separate from view computation and refresh adoption
	change   chan struct{}
	mu       sync.Mutex // adopts refresh results and owns the view and snapshot caches
	writes   sync.Mutex // keeps settings writes and reloads in order
	epoch    webEpoch
	views    map[string]webResponse
	snaps    map[string]usage.Snapshot
}

func newWebHandler(m *model, host string) (*webHandler, error) {
	assets, err := fs.Sub(webAssets, "web")
	if err != nil {
		return nil, fmt.Errorf("open the embedded dashboard: %w", err)
	}
	h := &webHandler{
		m: m, host: host, origin: "http://" + host, token: rand.Text(), assets: http.FileServerFS(assets),
	}
	m.onChange = h.signalChange
	return h, nil
}

func (h *webHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setWebHeaders(w.Header())
	// Bind both the transport and Host to loopback to prevent DNS rebinding.
	if r.Host != h.host {
		webStatus(w, http.StatusForbidden, "ax: open web dashboard: the address differs from its printed loopback URL")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		h.serveAPI(w, r)
		return
	}
	h.assets.ServeHTTP(w, r)
}

func setWebHeaders(header http.Header) {
	header.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
}

func (h *webHandler) serveAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if origin := r.Header.Get("Origin"); (origin != "" && origin != h.origin) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		webStatus(w, http.StatusForbidden, "ax: access web dashboard: this request came from another site")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Ax-CSRF")), []byte(h.token)) != 1 {
		webStatus(w, http.StatusForbidden, "ax: access web dashboard: the session code is missing or invalid\nhint: open the URL printed by ax dash web")
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/view":
		h.serveView(w, r)
	case r.Method == http.MethodPost:
		h.serveWrite(w, r)
	default:
		webStatus(w, http.StatusNotFound, "ax: access web dashboard: the requested endpoint is unavailable")
	}
}

// Adopt changes when no browser is polling so posted activity never queues
// up for the lifetime of the server.
func (h *webHandler) adoptRefreshes(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			h.mu.Lock()
			h.m.applyPosted()
			h.m.pollLayout(now)
			h.mu.Unlock()
		}
	}
}

// A waiter subscribes before reading its view. A change racing the cache
// lookup therefore either appears in that response or closes the subscription.
func (h *webHandler) nextChange() <-chan struct{} {
	h.changeMu.Lock()
	defer h.changeMu.Unlock()
	if h.change == nil {
		h.change = make(chan struct{})
	}
	return h.change
}

func (h *webHandler) signalChange() {
	h.changeMu.Lock()
	defer h.changeMu.Unlock()
	if h.change != nil {
		close(h.change)
		h.change = nil
	}
}
