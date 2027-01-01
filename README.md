# Snappy

A small Go framework for **desktop-style apps with a web UI** — define your
app once in Go, serve a web interface from the same binary, and run it
unchanged on Linux, macOS and Windows.

```go
app := snappy.New(
    snappy.WithTitle("My App"),
    snappy.WithRoute(snappy.SimplePage("/", "Home", "<p>Hello!</p>")),
)
app.Run()
```

That's a running app: a local server, a window showing a web UI with a
sidebar, menu bar and JS↔Go bridge, and sensible lifecycle handling.
Copy [`examples/demo`](examples/demo) to get the batteries-included
starter (templated pages, forms, actions, events, custom menus).

**Design goals**

- **One binary, every platform.** Pure Go standard library — no
  dependencies, no CGO, no webview libraries to install. `CGO_ENABLED=0
  GOOS=windows go build` just works.
- **Clean, explicit API.** Routes, menus and actions are plain structs
  and functions you register. No reflection, no code generation, no
  magic files to keep in sync.
- **Sensible defaults, easy to override.** A polished app shell,
  navigation, menus, shortcuts, toasts and dark mode out of the box;
  replace the layout, add middleware, or bring your own `Window`
  driver when you need more.

## Quick start

Requires Go 1.22 or newer.

```bash
# the full starter demo
go run ./examples/demo

# the 20-line minimal app
go run ./examples/minimal
```

Or use Snappy as a library in your own module:

```bash
go get github.com/christianokabanga-del/Snappy@latest
```

## Building your app, step by step

### 1. Define the app

Functional options shape the app: title, size, window behaviour, assets,
routes, menus, actions, lifecycle hooks.

```go
app := snappy.New(
    snappy.WithTitle("Notes"),
    snappy.WithVersion("1.0.0"),
    snappy.WithSize(1100, 750),
    snappy.WithAssets(assets), // embed.FS with templates/ (and static/)
    // ...
)
```

By default Snappy listens on `127.0.0.1` with an ephemeral port and
opens your default browser. Environment variables override this at run
time — handy for CI and headless use:

| Variable | Effect |
| --- | --- |
| `SNAPPY_ADDR` | Full listen address, e.g. `0.0.0.0:8080` |
| `SNAPPY_HOST` / `SNAPPY_PORT` | Listen host/port |
| `SNAPPY_NO_BROWSER=1` | Serve only; don't open a browser |
| `SNAPPY_OPEN_BROWSER=0\|1` | Browser on/off |
| `SNAPPY_APP_MODE=1` | Prefer a Chromium app window (see *Windows*, below) |
| `SNAPPY_DEBUG=1` | Debug logging, including requests |
| `BROWSER` | Browser opener command (`%s` = URL placeholder) |

### 2. Add routes (pages and endpoints)

A `Route` is a Go 1.22 `ServeMux` pattern plus presentation metadata.
Exactly one of `Handler`, `Template`, or `Body` runs:

```go
snappy.WithRoutes(
    // Quick page: raw HTML fragment in the app shell. No template file.
    snappy.SimplePage("/about", "About", "<p>About this app.</p>"),

    // Templated page, listed in the sidebar (Nav), data as .Data:
    snappy.Route{
        Pattern: "GET /settings", Title: "Settings", Icon: "⚙",
        Nav: true, Template: "settings.html",
        Handler: func(c *snappy.Ctx) error {
            return c.Render(200, settingsData{Note: store.Note()})
        },
    },

    // Path parameters and JSON APIs use the familiar stdlib model:
    snappy.API("GET /items/{id}", func(c *snappy.Ctx) error {
        return c.JSON(200, map[string]any{"id": c.Param("id")})
    }),
)
```

Handlers receive a `*snappy.Ctx` (request, writer, app) with helpers —
`c.JSON`, `c.Text`, `c.HTML`, `c.Redirect`, `c.DecodeJSON`, `c.Param`,
`c.Query`, `c.Render` — and return an `error`. Returning
`snappy.Fail(404, "no such item")` produces that status/message; any
other error is logged and answered with a generic 500 (JSON for
`/api/…` paths, an error page in the shell otherwise).

For full control, mount any `http.Handler` (`app.Mount(pattern, h)`) —
e.g. to serve your own SPA build or files from disk — or add middleware
with `snappy.WithMiddleware(...)`. `app.Handler()` exposes the whole
handler stack without opening a window (tests, embedding).

### 3. Templates and assets

Pass an `fs.FS` (usually `embed.FS`) containing `templates/` and,
optionally, `static/` (served at `/static/`):

```go
//go:embed templates static
var assets embed.FS

snappy.WithAssets(assets)
```

Page templates are fragments that fill the shell's content block:

```html
{{template "layout" .}}
{{define "content"}}
<h1>Hello {{.Data.Name}}</h1>
<p>Page title: {{.Title}} · App: {{.AppTitle}} v{{.Version}}</p>
{{end}}
```

The layout receives `.Title`, `.AppTitle`, `.Nav` (sidebar entries with
active state), `.Menus`, `.Data`, plus `.Year`, `.GoVersion`, `.OS`,
`.Arch`. Provide your own `templates/layout.html` to replace the shell
entirely. The CSS defines variables and a few utility classes
(`.card`, `.grid`, `.btn`, `.btn-primary`, `.lead`, `.muted`, …) you
can reuse in pages.

### 4. Menus, shortcuts and actions

Menus are data. Items navigate (`Route`), invoke a named action
(`Action`), run a Go handler directly (`Handler`), or separate
(`snappy.Sep()`). Shortcuts like `"CmdOrCtrl+Shift+P"` work in the
browser (`Cmd` on macOS, `Ctrl` elsewhere). If you register no menus,
Snappy builds sensible File/View/Help defaults from your routes.

```go
snappy.WithMenu(snappy.Menu{Label: "File", Items: []snappy.MenuItem{
    snappy.NavItem("Home", "/"),
    {Label: "Reload", Action: "app.reload", Shortcut: "CmdOrCtrl+R"},
    snappy.Sep(),
    {Label: "Quit", Action: "app.quit", Shortcut: "CmdOrCtrl+Shift+Q"},
}}),
```

**Actions** are your Go functions callable from JavaScript — the bridge
between the UI and app logic:

```go
snappy.WithAction("notes.save", func(c *snappy.ActionCtx) (any, error) {
    var in struct{ Text string `json:"text"` }
    if err := c.Decode(&in); err != nil { return nil, err }
    store.Save(in.Text)
    c.App.Emit("note.saved", map[string]any{"text": in.Text})
    return map[string]any{"saved": true}, nil
}),
```

Built-in actions: `app.quit` (close window, shut down), `app.reload`
(reload the page), `app.theme.toggle` — all overridable by registering
your own under the same name.

### 5. Talk between Go and JavaScript

The shell loads `window.snappy` automatically:

```js
const r = await snappy.invoke("notes.save", { text: "hi" }); // → Go action
snappy.on("note.saved", (data) => { /* pushed from Go via app.Emit */ });
snappy.on("toast", (msg) => { /* built-in toast UI */ });
snappy.navigate("/settings");
snappy.toast("Saved!");
snappy.setTheme("dark");            // also: snappy.theme()
await snappy.ready;                 // resolves with app metadata
await snappy.meta();                // {title, routes, menus, actions, …}
```

`app.Emit(name, data)` broadcasts to every open window over
Server-Sent Events. Slow clients drop events rather than blocking the
app — events are for UI updates, actions/APIs are for reliable calls.

### 6. Run it

```go
if err := app.Run(); err != nil {
    log.Fatal(err)
}
```

`Run` listens, fires `OnStartup`, opens the window, and blocks until
the window closes, `app.Quit()` is called, or the process gets
SIGINT/SIGTERM — then it shuts the server down gracefully and fires
`OnShutdown`. For embedding or tests, `RunContext(ctx)` gives you the
same lifecycle under your own context. While running, `app.URL()` and
`app.Addr()` report the actual (possibly ephemeral) address.

## Windows: browser today, native when you want it

Snappy's default `BrowserWindow` driver needs nothing beyond the Go
standard library: it opens the app URL with the OS opener (`xdg-open`,
`open`, `rundll32`) — or honors `$BROWSER`. Trade-off: in a normal
browser tab, the app runs until you quit it from in-app (menu/button)
or press Ctrl+C, since browsers don't report tab closes.

Options to get a true desktop window, in order of effort:

1. **Chromium app mode** — `snappy.WithAppMode(true)` (or
   `SNAPPY_APP_MODE=1`) opens a chromeless Chromium window
   (`--app=…`) when Chrome/Chromium/Edge/Brave is found, falling back
   to a tab otherwise. Closing that window quits the app.
2. **Your own native driver** — implement the three-method `Window`
   interface and pass it with `snappy.WithWindow(...)`. For example,
   with [`webview/webview_go`](https://github.com/webview/webview_go)
   (pin a version that matches your Go toolchain; check its README for
   platform libraries — Linux needs WebKitGTK):

   ```go
   type webViewWindow struct{ w webview.WebView }

   func (v *webViewWindow) Open(ctx context.Context, cfg snappy.Config, url string) error {
       v.w = webview.New(cfg.Debug)
       defer v.w.Destroy()
       v.w.SetTitle(cfg.Title)
       v.w.SetSize(cfg.Width, cfg.Height, webview.HintNone)
       v.w.Navigate(url)
       go func() { <-ctx.Done(); v.w.Terminate() }()
       v.w.Run() // blocks until the window is closed
       return nil
   }
   func (v *webViewWindow) Close() error {
       if v.w != nil { v.w.Terminate() }
       return nil
   }
   ```

   Frameworks like [Wails](https://wails.io) follow the same idea at
   larger scale; if you outgrow Snappy, your routes/actions model
   carries over conceptually.

## Building for distribution

Snappy apps are single static binaries — cross-compile freely:

```bash
make build        # this platform → bin/snappy-demo
make build-all    # linux/darwin/windows × amd64/arm64 → dist/
# or by hand:
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o app.exe ./examples/demo
```

Icons, installers and code-signing are packaging concerns outside the
framework: point your OS packager of choice at the binary. Because
there's no CGO in the default configuration, the cross-build above
needs nothing but Go.

## Deploying to Vercel

The demo app doubles as a hosted web app. [`cmd/server/main.go`](cmd/server/main.go)
is a plain HTTP-server entrypoint (listen on `$PORT`, no browser window),
and [`vercel.json`](vercel.json) selects Vercel's **Go framework preset**
and builds it:

```json
{
  "framework": "go",
  "buildCommand": "go build -trimpath -o server ./cmd/server"
}
```

**Deploy it:** merge/deploy from a Vercel project rooted at this repo —
in the Vercel dashboard choose *Add New → Project*, import
`christianokabanga-del/Snappy`, and deploy (no settings or environment
variables needed; Vercel detects `go.mod` + `cmd/server/main.go`). Or,
from a signed-in checkout, run:

```bash
vercel --prod   # build & deploy cmd/server
```

The same binary runs anywhere a Go HTTP server does:

```bash
PORT=8080 go run ./cmd/server   # or: make build-server && ./server
```

To host *your* app instead of the demo, replace
`examples/demo/app` in `cmd/server/main.go` with your own
`snappy.New(...)` and the same `WithAddr(":"+os.Getenv("PORT"))` +
`WithOpenBrowser(false)` wiring.

Two hosted-mode notes: demo state (counter/note) is in-memory and
resets on cold starts — swap it for a database in a real app; and the
SSE event stream (`/__snappy/events`) is best-effort behind the
platform's proxy (it reconnects automatically; actions and API
routes are unaffected).

## Project layout

```
snappy.go       App, functional options, registration API
config.go       Config, defaults, SNAPPY_* env overrides
router.go       Route, Ctx (handlers), JSON/template helpers, errors
menu.go         Menu/MenuItem, default menus, shortcuts
bridge.go       Actions, /__snappy/meta|invoke|events, app.Emit/Quit
window.go       Window interface + BrowserWindow (tab & Chromium app mode)
server.go       Run/RunContext lifecycle, handler chain, middleware
render.go       Shell/page template plumbing (per-page clones)
assets.go       Embedded default shell (templates/, static/)
assets/         Default layout, CSS, snappy.js browser client, favicon
signals_*.go    SIGINT/SIGTERM wiring (unix / windows)
examples/
  minimal/      20-line app: SimplePages + a JSON endpoint
  demo/         Starter app: templates, actions, events, menus, API
                (app definition in demo/app, shared with cmd/server)
cmd/server/     Hosted HTTP-server entrypoint (Vercel: listens on $PORT)
vercel.json     Vercel Go preset + build command for cmd/server
snappy_test.go  Test suite (handler, bridge, events, lifecycle, units)
```

## Development

```bash
make check   # gofmt check + go vet + go test ./...
make run     # demo app
```

Useful endpoints the framework reserves under `/__snappy/` (don't
register your own routes there): `meta`, `invoke/{action}`, `events`
(SSE), `static/…` (shell CSS/JS/favicon).

## FAQ

**Why a browser window instead of an embedded WebView by default?**
Zero dependencies and zero CGO means `go build`, `go test` and
cross-compilation work everywhere, instantly — including CI and
headless machines. The `Window` interface is the seam: plug in a
native driver when a frameless OS window matters more than that.

**Can I bring my own frontend (React/Vue/etc.)?**
Yes. `app.Mount("/", http.FileServerFS(...))` (or your dev-server
proxy) serves any assets; the bridge endpoints work from any page.
Styled pages written in Go templates are the built-in fast path.

**Can I embed Snappy in an existing server?**
`app.Handler()` returns the complete `http.Handler` — mount it in
`httptest`, your own `http.Server`, or another framework.

## License

MIT — see [LICENSE](LICENSE).
