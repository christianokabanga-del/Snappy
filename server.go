package snappy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// Run starts the app: it listens, runs the startup hook, opens the
// window, and blocks until the window closes or the process is
// interrupted (Ctrl+C / SIGTERM). A clean shutdown returns nil.
func (a *App) Run() error {
	ctx, stop := newSignalContext(context.Background())
	defer stop()
	return a.RunContext(ctx)
}

// RunContext is Run with a caller-supplied context: cancelling ctx shuts
// the app down. See Run for the lifecycle.
func (a *App) RunContext(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("snappy: nil context")
	}
	a.cfg = configFromEnv(normalizeConfig(a.cfg), os.Getenv)
	if err := a.cfg.validate(); err != nil {
		return err
	}

	handler, err := a.buildHandler()
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", a.cfg.Addr)
	if err != nil {
		return fmt.Errorf("snappy: listen on %s: %w", a.cfg.Addr, err)
	}
	url, err := browserURL(ln.Addr())
	if err != nil {
		_ = ln.Close()
		return err
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	a.startedAt = time.Now()
	a.setListen(ln.Addr().String(), url)
	defer a.setListen("", "")

	serveErr := make(chan error, 1)
	go func() {
		err := server.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()

	// Register quit targets before opening the window, so Quit works
	// from the startup hook onwards.
	win := a.windowInstance()
	a.setActive(win, func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	})
	defer a.clearActive()

	a.log().Info("snappy app listening", "title", a.cfg.Title, "addr", ln.Addr().String(), "url", url)

	if a.onStartup != nil {
		if err := callHook(ctx, "startup", a.onStartup, a); err != nil {
			_ = server.Close()
			<-serveErr
			return err
		}
	}

	winErr := win.Open(ctx, a.cfg, url)

	// Whatever ended the window (close, quit action, ctx…) — stop serving.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
	}
	if err := <-serveErr; err != nil {
		return err
	}

	if a.onShutdown != nil {
		if err := callHook(ctx, "shutdown", a.onShutdown, a); err != nil {
			return err
		}
	}
	if winErr != nil && !errors.Is(winErr, context.Canceled) && !errors.Is(winErr, context.DeadlineExceeded) {
		return fmt.Errorf("snappy: window: %w", winErr)
	}
	return nil
}

func (c Config) validate() error {
	if c.Width < 0 || c.Height < 0 || c.MinWidth < 0 || c.MinHeight < 0 {
		return fmt.Errorf("snappy: window sizes must be non-negative")
	}
	return nil
}

func callHook(ctx context.Context, name string, fn HookFunc, a *App) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("snappy: %s hook panicked: %v", name, r)
		}
	}()
	fn(ctx, a)
	return nil
}

// windowInstance returns the custom window or a default BrowserWindow
// wired to the app logger.
func (a *App) windowInstance() Window {
	if a.window != nil {
		if bw, ok := a.window.(*BrowserWindow); ok {
			bw.logger = a.log()
		}
		return a.window
	}
	return &BrowserWindow{logger: a.log()}
}

// Handler returns the app's HTTP handler without opening a window or
// listening. It is the seam for httptest, for embedding Snappy pages in
// your own server, and for tests. It panics if the app is misconfigured
// (e.g. a template fails to parse) — Run returns those errors instead.
func (a *App) Handler() http.Handler {
	h, err := a.buildHandler()
	if err != nil {
		panic(err)
	}
	return h
}

// buildHandler assembles (and caches) the full handler chain:
//
//	security headers → request log → recover → user middleware → mux
func (a *App) buildHandler() (http.Handler, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.built {
		return a.handler, a.handlerErr
	}
	h, err := a.buildHandlerLocked()
	a.handler, a.handlerErr, a.built = h, err, true
	return h, err
}

func (a *App) buildHandlerLocked() (http.Handler, error) {
	// Fail fast on template errors. (buildBaseTemplates directly:
	// buildHandler already holds a.mu, which baseTemplate() would take.)
	if a.tmpl == nil {
		t, err := a.buildBaseTemplates()
		if err != nil {
			return nil, err
		}
		a.tmpl = t
	}

	mux := http.NewServeMux()
	err := registerRoutes(mux, a)
	if err != nil {
		return nil, err
	}

	var h http.Handler = mux
	for i := len(a.mw) - 1; i >= 0; i-- {
		h = a.mw[i](h)
	}
	// Outermost first: security headers, request logging (wraps the
	// ResponseWriter), then panic recovery — recovery sits inside the
	// logging wrapper so it can tell whether a header was already sent.
	h = a.recoverMiddleware(h)
	h = a.requestLogMiddleware(h)
	h = securityHeadersMiddleware(h)
	return h, nil
}

// registerRoutes wires framework endpoints and user routes into mux.
// ServeMux panics on conflicting patterns; recover turns that into an
// error so Run can report it cleanly.
func registerRoutes(mux *http.ServeMux, a *App) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("snappy: route registration: %v", r)
		}
	}()

	a.patterns = []string{
		"GET /__snappy/meta",
		"POST /__snappy/invoke/{action}",
		"GET /__snappy/events",
		"/__snappy/static/",
	}

	// Framework endpoints (reserved prefix).
	mux.HandleFunc("GET /__snappy/meta", a.handleMeta)
	mux.HandleFunc("POST /__snappy/invoke/{action}", a.handleInvoke)
	mux.HandleFunc("GET /__snappy/events", a.handleEvents)
	mux.Handle("/__snappy/static/", noCache(http.StripPrefix("/__snappy/static",
		http.FileServerFS(frameworkStatic))))

	// User static assets, if provided, at /static/.
	if us := a.userStatic(); us != nil {
		a.patterns = append(a.patterns, "/static/")
		mux.Handle("/static/", noCache(http.StripPrefix("/static",
			http.FileServerFS(us))))
	}

	// Raw mounts.
	for _, m := range a.mounts {
		a.patterns = append(a.patterns, m.pattern)
		mux.Handle(m.pattern, m.handler)
	}

	// User routes. Menu items with a direct Handler and no Action still
	// need an invoke path; register those under their label slug? No —
	// direct handlers are dispatched from menu clicks server-side via
	// synthetic actions (see menuActionName).
	a.registerMenuHandlerActions()
	for i := range a.routes {
		r := a.routes[i]
		pat := r.EffectivePattern()
		if pat == "" {
			return fmt.Errorf("snappy: route %d (%q) has no pattern", i, r.Title)
		}
		if strings.HasPrefix(routePath(pat), "/__snappy") {
			return fmt.Errorf("snappy: route pattern %q uses the reserved /__snappy prefix", pat)
		}
		a.patterns = append(a.patterns, normalizePattern(pat))
		mux.HandleFunc(normalizePattern(pat), a.routeHandler(r))
	}

	// Shell-styled 404 fallback: the least-specific "/" subtree pattern
	// catches whatever no route claimed. Skipped when the user mounted
	// their own catch-all handler (App.Mount("/", ...)).
	if !a.hasMountCatchAll() {
		mux.HandleFunc("/", a.handleNotFound)
	}
	return nil
}

// hasMountCatchAll reports whether a Mount pattern is a "/" catch-all.
func (a *App) hasMountCatchAll() bool {
	for _, m := range a.mounts {
		pat := m.pattern
		if i := strings.Index(pat, " "); i >= 0 {
			pat = pat[i+1:]
		}
		if pat == "/" {
			return true
		}
	}
	return false
}

// handleNotFound is the mux fallback for unmatched paths. The mux
// prefers this catch-all over reporting 405 for wrong-method requests,
// so the fallback itself decides: if the path matches a registered
// pattern under a different method, answer 405 (with Allow); otherwise
// render the shell 404 page.
func (a *App) handleNotFound(w http.ResponseWriter, r *http.Request) {
	c := &Ctx{App: a, Request: r, Writer: w}
	if methods := a.allowedMethods(r.URL.Path); len(methods) > 0 {
		w.Header().Set("Allow", strings.Join(methods, ", "))
		a.writeError(c, Fail(http.StatusMethodNotAllowed,
			"Method not allowed for "+r.URL.Path))
		return
	}
	route := &Route{Title: "Page not found", Body: "<p>Nothing lives at this address. Pick a destination from the sidebar, or check the URL for typos.</p>"}
	if err := c.renderSimple(http.StatusNotFound, route, nil); err != nil {
		a.log().Error("rendering 404 page failed", "err", err)
		http.Error(w, "404 page not found", http.StatusNotFound)
	}
}

// allowedMethods returns the sorted methods registered for path,
// ignoring method-less patterns (which the mux would have matched).
func (a *App) allowedMethods(reqPath string) []string {
	seen := map[string]bool{}
	var out []string
	for _, pat := range a.patterns {
		method, p := splitPattern(pat)
		if method == "" || seen[method] {
			continue
		}
		if patternMatchesPath(p, reqPath) {
			seen[method] = true
			out = append(out, method)
		}
	}
	sort.Strings(out)
	return out
}

// splitPattern splits "GET /x/{id}" into ("GET", "/x/{id}").
func splitPattern(pat string) (method, path string) {
	if i := strings.Index(pat, " "); i >= 0 {
		return pat[:i], pat[i+1:]
	}
	return "", pat
}

// patternMatchesPath reports whether a ServeMux path pattern (no method)
// matches a concrete request path. It covers literals, {param} segments,
// {param...} wildcards, the exact-root {$} segment, and trailing-slash
// subtree patterns — enough for the framework's own bookkeeping.
func patternMatchesPath(pat, reqPath string) bool {
	if strings.HasSuffix(pat, "/") && !strings.Contains(pat, "{") {
		return strings.HasPrefix(reqPath, pat)
	}
	pSegs := strings.Split(pat, "/")
	rSegs := strings.Split(reqPath, "/")
	for i, seg := range pSegs {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "...}") {
			return len(rSegs) > i // wildcard consumes the rest (may be empty-ish)
		}
		if i >= len(rSegs) {
			return false
		}
		switch {
		case seg == "{$}":
			if rSegs[i] != "" {
				return false
			}
		case strings.HasPrefix(seg, "{"):
			if rSegs[i] == "" {
				return false
			}
		case seg != rSegs[i]:
			return false
		}
	}
	return len(pSegs) == len(rSegs)
}

// menuActionName is the synthetic action name for a menu item with a
// direct Handler but no named Action. The layout template's JS calls
// invoke with this name for such items (data-action is rendered
// server-side in render.go's menu handling — see server.go's
// registerMenuHandlerActions).
func menuActionName(menuIdx, itemIdx int) string {
	return fmt.Sprintf("__menu.%d.%d", menuIdx, itemIdx)
}

// registerMenuHandlerActions exposes menu items that carry a direct
// Handler (and no named action) as synthetic invoke actions, so menu
// clicks in the browser can reach them.
func (a *App) registerMenuHandlerActions() {
	for mi, m := range a.effectiveMenus() {
		for ii, item := range m.Items {
			if item.Handler == nil {
				continue
			}
			name := menuActionName(mi, ii)
			handler := item.Handler
			a.actions[name] = func(c *ActionCtx) (any, error) {
				return handler(c)
			}
		}
	}
}

// routeHandler adapts a Route to an http.HandlerFunc with error mapping.
func (a *App) routeHandler(r Route) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		c := &Ctx{App: a, Request: req, Writer: w, route: &r}
		var err error
		switch {
		case r.Handler != nil:
			err = r.Handler(c)
		case r.Template != "":
			err = c.renderTemplate(http.StatusOK, r.Template, r.Data)
		case r.Body != "":
			err = c.renderSimple(http.StatusOK, &r, nil)
		default:
			err = Fail(http.StatusInternalServerError,
				"route has no handler, template, or body")
		}
		if err != nil {
			a.writeError(c, err)
		}
	}
}

// ---- middleware --------------------------------------------------------------

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.status, w.wrote = status, true
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush implements http.Flusher (needed for SSE through the middleware).
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (a *App) requestLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(sw, r)
		if a.cfg.Debug {
			a.log().Debug("request",
				"method", r.Method, "path", r.URL.Path,
				"status", sw.status, "dur_ms", time.Since(start).Milliseconds())
		}
	})
}

func (a *App) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				a.log().Error("panic recovered", "path", r.URL.Path, "panic", rec)
				// If the handler already wrote a header (e.g. SSE),
				// there is nothing sensible left to send.
				if sw, ok := w.(*statusWriter); ok && sw.wrote {
					return
				}
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}
