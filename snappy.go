// Package snappy is a tiny framework for building desktop-style applications
// with a Go backend and a web-based user interface.
//
// You define an App, register routes (pages and API endpoints), menus and
// named actions, then call Run. Snappy starts a local HTTP server, opens a
// window showing your UI, and serves the two from one binary on Linux,
// macOS and Windows — with no third-party dependencies and no CGO.
//
// Minimal example:
//
//	app := snappy.New(
//	    snappy.WithTitle("My App"),
//	    snappy.WithRoute(snappy.SimplePage("/", "Home", "<p>Hello!</p>")),
//	)
//	if err := app.Run(); err != nil {
//	    log.Fatal(err)
//	}
//
// See the README and the examples/ directory for a fuller starter app.
package snappy

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"
)

// Version is the framework version. It is shown in the default UI footer
// and returned by the /__snappy/meta endpoint.
const Version = "0.1.0"

// HookFunc is a lifecycle hook. It runs on the application goroutine, so
// it may safely call app.Quit, app.Emit and friends.
type HookFunc func(ctx context.Context, app *App)

// Middleware wraps an http.Handler. Middleware added with WithMiddleware
// wraps user routes (built-in logging and panic recovery stay outermost).
type Middleware func(http.Handler) http.Handler

// mount is a raw http.Handler registration (App.Mount).
type mount struct {
	pattern string
	handler http.Handler
}

// App is a Snappy application: configuration, routes, menus, actions and
// the window it presents itself in. Create one with New.
type App struct {
	cfg    Config
	assets fs.FS // user asset root (templates/ and optionally static/), may be nil
	window Window

	routes  []Route
	mounts  []mount
	actions map[string]ActionFunc
	// patterns is every registered mux pattern (method prefix kept),
	// collected at handler build time for 405-vs-404 decisions.
	patterns []string
	menus    []Menu
	menusSet bool
	mw       []Middleware

	logger       *slog.Logger
	loggerCustom bool

	onStartup  HookFunc
	onShutdown HookFunc

	startedAt time.Time

	// actual listen address/URL while running (set by RunContext)
	addrMu     sync.RWMutex
	listenURL  string
	listenAddr string

	// handler cache, invalidated whenever routes/menus/actions change
	mu         sync.Mutex
	built      bool
	handler    http.Handler
	handlerErr error
	tmpl       *template.Template
	clones     map[string]*template.Template

	cloneMu sync.Mutex

	// SSE subscribers (bridge.go)
	subsMu sync.Mutex
	subs   map[chan Event]struct{}

	// set while Run/RunContext is active
	runMu      sync.Mutex
	activeWin  Window
	stopServer func()
}

// Option configures an App. Options are functions applied by New
// (and may also be applied by hand before Run).
type Option func(*App)

// New creates an App with sensible defaults, then applies opts.
func New(opts ...Option) *App {
	a := &App{
		cfg:     defaultConfig(),
		actions: make(map[string]ActionFunc),
		subs:    make(map[chan Event]struct{}),
		clones:  make(map[string]*template.Template),
	}
	for _, opt := range opts {
		opt(a)
	}
	a.cfg = normalizeConfig(a.cfg)
	return a
}

// ---- functional options ----------------------------------------------------

// WithTitle sets the window / application title shown in the UI shell.
func WithTitle(title string) Option {
	return func(a *App) { a.cfg.Title = title }
}

// WithVersion sets the application version shown in the UI shell and meta.
func WithVersion(v string) Option {
	return func(a *App) { a.cfg.Version = v }
}

// WithSize sets the initial window size. In a plain browser tab this is
// advisory; with WithAppMode(true) or a native window it sets the real
// window size.
func WithSize(width, height int) Option {
	return func(a *App) { a.cfg.Width, a.cfg.Height = width, height }
}

// WithMinSize sets the minimum window size (advisory for browser windows,
// honoured by native window drivers).
func WithMinSize(width, height int) Option {
	return func(a *App) { a.cfg.MinWidth, a.cfg.MinHeight = width, height }
}

// WithAddr sets the listen address, e.g. "127.0.0.1:0" (port 0 = pick a
// free port, the default) or "127.0.0.1:8080".
func WithAddr(addr string) Option {
	return func(a *App) { a.cfg.Addr = addr }
}

// WithOpenBrowser controls whether a browser window is opened on startup.
// Set it to false to run as a plain local server (useful for CI, tests and
// headless environments). The SNAPPY_NO_BROWSER=1 environment variable
// overrides this at Run time.
func WithOpenBrowser(open bool) Option {
	return func(a *App) { a.cfg.OpenBrowser = open }
}

// WithAppMode asks the default BrowserWindow to open the UI as a
// Chromium "app window" (--app=...) instead of a normal browser tab,
// where a Chromium-based browser is available. It degrades gracefully
// to a normal tab. See Window / BrowserWindow docs.
func WithAppMode(appMode bool) Option {
	return func(a *App) { a.cfg.AppMode = appMode }
}

// WithDebug enables debug logging (request logs, browser-open details).
func WithDebug(debug bool) Option {
	return func(a *App) {
		a.cfg.Debug = debug
		if !a.loggerCustom {
			a.logger = nil // rebuilt lazily at the new level
		}
	}
}

// WithLogger sets the structured logger used by the framework.
func WithLogger(logger *slog.Logger) Option {
	return func(a *App) { a.logger, a.loggerCustom = logger, true }
}

// WithWindow installs a custom window driver (see the Window interface).
// The default driver is BrowserWindow.
func WithWindow(w Window) Option {
	return func(a *App) { a.window = w }
}

// WithAssets sets the user asset filesystem. It should be an fs.FS (for
// example an embed.FS) containing:
//
//	templates/   page templates (*.html)
//	static/      optional; served under /static/
//
// If templates/layout.html is present it replaces the built-in shell
// layout. See render.go and the README for the template convention.
func WithAssets(assets fs.FS) Option {
	return func(a *App) { a.assets = assets; a.invalidate() }
}

// WithRoute registers a single route.
func WithRoute(r Route) Option {
	return func(a *App) { a.AddRoute(r) }
}

// WithRoutes registers several routes at once.
func WithRoutes(routes ...Route) Option {
	return func(a *App) {
		for _, r := range routes {
			a.AddRoute(r)
		}
	}
}

// WithMenu sets the top-level application menus. Calling it (even once)
// replaces the sensible defaults entirely — include File/Help items
// yourself if you want them. Menu items point at routes, named actions,
// or direct handlers; see MenuItem.
func WithMenu(menus ...Menu) Option {
	return func(a *App) { a.menus, a.menusSet = append(a.menus, menus...), true; a.invalidate() }
}

// WithAction registers a named action callable from JavaScript via
// window.snappy.invoke("name", payload) and from menus. Built-in names
// ("app.quit", "app.reload", "app.theme.toggle") may be overridden by
// registering them here — user actions win.
func WithAction(name string, fn ActionFunc) Option {
	return func(a *App) { a.Action(name, fn) }
}

// WithMiddleware adds middleware wrapping all routes, in order.
func WithMiddleware(mw ...Middleware) Option {
	return func(a *App) { a.mw = append(a.mw, mw...); a.invalidate() }
}

// OnStartup registers a hook run after the server is listening and before
// the window opens.
func OnStartup(fn HookFunc) Option {
	return func(a *App) { a.onStartup = fn }
}

// OnShutdown registers a hook run after the server has stopped.
func OnShutdown(fn HookFunc) Option {
	return func(a *App) { a.onShutdown = fn }
}

// ---- registration methods (usable after New, before Run) -------------------

// AddRoute registers a route and returns the App for chaining.
func (a *App) AddRoute(r Route) *App {
	a.mu.Lock()
	a.routes = append(a.routes, r)
	a.mu.Unlock()
	a.invalidate()
	return a
}

// Mount registers a raw http.Handler under a ServeMux pattern
// (e.g. "/spa/" or "GET /healthz"). Use it for full control — serving a
// single-page app, proxying, files from disk, and so on.
func (a *App) Mount(pattern string, h http.Handler) *App {
	if h == nil {
		panic("snappy: Mount called with a nil handler")
	}
	a.mounts = append(a.mounts, mount{pattern: pattern, handler: h})
	a.invalidate()
	return a
}

// Action registers (or replaces) a named action. Returns the App.
func (a *App) Action(name string, fn ActionFunc) *App {
	if fn == nil {
		panic(fmt.Sprintf("snappy: Action %q called with a nil function", name))
	}
	a.actions[name] = fn
	a.invalidate()
	return a
}

// Routes returns a copy of the registered routes, in registration order.
func (a *App) Routes() []Route {
	out := make([]Route, len(a.routes))
	copy(out, a.routes)
	return out
}

// Config returns a copy of the application's configuration.
func (a *App) Config() Config { return a.cfg }

// Title is a shortcut for Config().Title.
func (a *App) Title() string { return a.cfg.Title }

// URL returns the browser URL the app is serving on while running
// (e.g. "http://127.0.0.1:54321"). It is empty before Run and after
// shutdown. Startup hooks may use it — e.g. to open the UI themselves
// with a custom Window driver.
func (a *App) URL() string {
	a.addrMu.RLock()
	defer a.addrMu.RUnlock()
	return a.listenURL
}

// Addr returns the actual TCP address the app is listening on while
// running (unlike Config().Addr, which may contain port 0).
func (a *App) Addr() string {
	a.addrMu.RLock()
	defer a.addrMu.RUnlock()
	return a.listenAddr
}

func (a *App) setListen(addr, url string) {
	a.addrMu.Lock()
	a.listenAddr, a.listenURL = addr, url
	a.addrMu.Unlock()
}

// log returns the application logger, building the default one lazily.
func (a *App) log() *slog.Logger {
	if a.logger != nil {
		return a.logger
	}
	level := slog.LevelInfo
	if a.cfg.Debug {
		level = slog.LevelDebug
	}
	a.logger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	return a.logger
}

// invalidate drops the cached handler so the next build picks up changes.
func (a *App) invalidate() {
	a.mu.Lock()
	a.built = false
	a.handler = nil
	a.handlerErr = nil
	a.tmpl = nil
	a.mu.Unlock()
	a.cloneMu.Lock()
	a.clones = make(map[string]*template.Template)
	a.cloneMu.Unlock()
}
