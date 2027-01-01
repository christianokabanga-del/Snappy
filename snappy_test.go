package snappy

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func testApp() *App {
	return New(
		WithTitle("Test App"),
		WithVersion("9.9.9"),
		WithRoutes(
			SimplePage("/", "Home", "<p>welcome home</p>"),
			SimplePage("/settings", "Settings", "<p>settings body</p>"),
			Route{
				Pattern: "GET /items/{id}",
				Handler: func(c *Ctx) error {
					return c.JSON(200, map[string]any{"id": c.Param("id")})
				},
			},
			API("GET /api/info", func(c *Ctx) error {
				return c.JSON(200, map[string]any{"ok": true})
			}),
			API("POST /api/echo", func(c *Ctx) error {
				var in map[string]any
				if err := c.DecodeJSON(&in); err != nil {
					return err
				}
				return c.JSON(200, in)
			}),
		),
		WithAction("echo", func(c *ActionCtx) (any, error) {
			var in map[string]any
			if err := c.Decode(&in); err != nil {
				return nil, err
			}
			return in, nil
		}),
	)
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url) //nolint:bodyclose // closed below
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func serve(t *testing.T, app *App) string {
	t.Helper()
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestHomePageShell(t *testing.T) {
	base := serve(t, testApp())
	code, body := get(t, base+"/")
	if code != 200 {
		t.Fatalf("status = %d, want 200\n%s", code, body)
	}
	for _, want := range []string{
		"Test App", "welcome home", "/__snappy/static/css/app.css",
		"/__snappy/static/js/snappy.js", "Settings", "/settings",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home page missing %q\n%s", want, body)
		}
	}
}

func TestNavActiveState(t *testing.T) {
	base := serve(t, testApp())
	_, body := get(t, base+"/settings")
	if !strings.Contains(body, `nav-item active" href="/settings"`) {
		t.Errorf("settings nav item should be active\n%s", body)
	}
	if !strings.Contains(body, "settings body") {
		t.Errorf("settings body missing")
	}
}

func TestParamRouteAndJSON(t *testing.T) {
	base := serve(t, testApp())
	code, body := get(t, base+"/items/42")
	if code != 200 || !strings.Contains(body, `"id":"42"`) {
		t.Fatalf("param route: code=%d body=%s", code, body)
	}
	code, body = get(t, base+"/api/info")
	if code != 200 || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("api/info: code=%d body=%s", code, body)
	}
}

func TestNotFoundAndMethodNotAllowed(t *testing.T) {
	base := serve(t, testApp())
	code, body := get(t, base+"/nope")
	if code != http.StatusNotFound {
		t.Fatalf("404 status = %d, want 404 (body: %s)", code, body)
	}
	if !strings.Contains(body, "Page not found") || !strings.Contains(body, "Test App") {
		t.Errorf("404 should render inside the shell: %s", body)
	}
	resp, err := http.Post(base+"/api/info", "text/plain", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("405 status = %d", resp.StatusCode)
	}
}

func TestMetaEndpoint(t *testing.T) {
	base := serve(t, testApp())
	code, body := get(t, base+"/__snappy/meta")
	if code != 200 {
		t.Fatalf("meta status = %d", code)
	}
	for _, want := range []string{`"title":"Test App"`, `"version":"9.9.9"`, `"path":"/"`, `"echo"`, "app.quit", `"label":"File"`, `"items"`} {
		if !strings.Contains(body, want) {
			t.Errorf("meta missing %s\n%s", want, body)
		}
	}
}

func TestInvokeActionAndErrors(t *testing.T) {
	base := serve(t, testApp())

	resp, err := http.Post(base+"/__snappy/invoke/echo", "application/json",
		strings.NewReader(`{"hello":"world"}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"hello":"world"`) {
		t.Fatalf("invoke echo: %d %s", resp.StatusCode, b)
	}

	code, body := get(t, base+"/__snappy/invoke/echo") // GET not allowed
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("GET invoke status=%d body=%s", code, body)
	}

	code, body = post(t, base+"/__snappy/invoke/no.such.action", `{}`)
	if code != http.StatusNotFound || !strings.Contains(body, `"ok":false`) {
		t.Fatalf("unknown action: %d %s", code, body)
	}

	// Built-in reload returns a client hint.
	code, body = post(t, base+"/__snappy/invoke/app.reload", `{}`)
	if code != 200 || !strings.Contains(body, `"reload":true`) {
		t.Fatalf("builtin reload: %d %s", code, body)
	}
}

func post(t *testing.T, url, payload string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestEventsSSE(t *testing.T) {
	app := testApp()
	base := serve(t, app)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/__snappy/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("events content-type = %q", ct)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		app.Emit("toast", "hello from go")
	}()
	lineCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lineCh <- sc.Text()
		}
	}()
	for {
		select {
		case line := <-lineCh:
			if strings.Contains(line, "hello from go") {
				return // success
			}
		case <-time.After(4 * time.Second):
			t.Fatal("timed out waiting for SSE event")
		}
	}
}

func TestUserLayoutOverride(t *testing.T) {
	assets := fstest.MapFS{
		"templates/layout.html": {Data: []byte(`{{define "layout"}}USER-SHELL[{{template "content" .}}]{{end}}`)},
		"templates/page.html":   {Data: []byte(`{{template "layout" .}}{{define "content"}}PAGE-BODY{{end}}`)},
	}
	app := New(
		WithTitle("Custom"),
		WithAssets(assets),
		WithRoute(Page("GET /x", "X", "page.html", nil)),
	)
	base := serve(t, app)
	code, body := get(t, base+"/x")
	if code != 200 {
		t.Fatalf("status=%d body=%s", code, body)
	}
	if !strings.Contains(body, "USER-SHELL[PAGE-BODY]") {
		t.Fatalf("user layout did not win:\n%s", body)
	}
}

func TestMissingTemplateRouteIs500(t *testing.T) {
	app := New(WithRoute(Route{Pattern: "GET /broken", Template: "nope.html"}))
	base := serve(t, app)
	code, _ := get(t, base+"/broken")
	if code != http.StatusInternalServerError {
		t.Fatalf("missing template status=%d, want 500", code)
	}
}

func TestRunContextLifecycle(t *testing.T) {
	app := New(
		WithTitle("Run Test"),
		WithAddr("127.0.0.1:0"),
		WithOpenBrowser(false),
		WithRoute(SimplePage("/", "Home", "<p>running</p>")),
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.RunContext(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for app.URL() == "" {
		if time.Now().After(deadline) {
			t.Fatal("app never started listening")
		}
		time.Sleep(10 * time.Millisecond)
	}
	code, body := get(t, app.URL()+"/")
	if code != 200 || !strings.Contains(body, "running") {
		t.Fatalf("running app: %d %s", code, body)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunContext returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunContext did not shut down after cancel")
	}
	if app.URL() != "" {
		t.Error("URL() should be cleared after shutdown")
	}
}

func TestRoutePath(t *testing.T) {
	cases := map[string]string{
		"GET /":             "/",
		"/settings":         "/settings",
		"POST /api/echo":    "/api/echo",
		"GET /items/{id}":   "/items",
		"GET /files/{p...}": "/files",
		"/trailing/":        "/trailing",
	}
	for in, want := range cases {
		if got := routePath(in); got != want {
			t.Errorf("routePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBrowserCommands(t *testing.T) {
	if got := browserCommands("darwin", "http://x/", ""); len(got) != 1 || got[0].Name != "open" {
		t.Errorf("darwin opener = %+v", got)
	}
	if got := browserCommands("windows", "http://x/", ""); got[0].Name != "rundll32" {
		t.Errorf("windows opener = %+v", got)
	}
	if got := browserCommands("linux", "http://x/", ""); got[0].Name != "xdg-open" {
		t.Errorf("linux opener = %+v", got)
	}
	got := browserCommands("linux", "http://x/", "mybrowser --flag=%s")
	if got[0].Name != "mybrowser" || len(got[0].Args) != 1 || got[0].Args[0] != "--flag=http://x/" {
		t.Errorf("$BROWSER with %%s = %+v", got)
	}
	got = browserCommands("linux", "http://x/", "mybrowser")
	if len(got[0].Args) != 1 || got[0].Args[0] != "http://x/" {
		t.Errorf("$BROWSER without slot = %+v", got)
	}
}

func TestChromiumCommands(t *testing.T) {
	cfg := normalizeConfig(Config{Width: 800, Height: 600})
	win := chromiumCommands("windows", cfg, "http://127.0.0.1/a", "/tmp/prof",
		func(k string) string {
			if k == "ProgramFiles" {
				return `C:\Program Files`
			}
			return ""
		})
	if len(win) == 0 || !strings.Contains(win[0].Name, "chrome.exe") {
		t.Fatalf("windows chromium = %+v", win)
	}
	linux := chromiumCommands("linux", cfg, "http://x/", "/tmp/prof", func(string) string { return "" })
	found := false
	for _, c := range linux {
		if c.Name == "chromium" {
			found = true
			for _, a := range c.Args {
				if a == "--app=http://x/" || a == "--window-size=800,600" {
					break
				}
			}
		}
	}
	if !found {
		t.Errorf("linux chromium candidates missing chromium: %+v", linux)
	}
}

func TestConfigFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	c := configFromEnv(defaultConfig(), env(map[string]string{
		"SNAPPY_HOST": "0.0.0.0", "SNAPPY_PORT": "8080", "SNAPPY_NO_BROWSER": "1",
	}))
	if c.Addr != "0.0.0.0:8080" || c.OpenBrowser {
		t.Errorf("env addr/browser = %+v", c)
	}
	c = configFromEnv(defaultConfig(), env(map[string]string{"SNAPPY_PORT": "1234"}))
	if c.Addr != "127.0.0.1:1234" {
		t.Errorf("port-only addr = %q", c.Addr)
	}
	c = configFromEnv(defaultConfig(), env(map[string]string{"SNAPPY_ADDR": ":9000"}))
	if c.Addr != ":9000" {
		t.Errorf("SNAPPY_ADDR = %q", c.Addr)
	}
}

func TestShortcutForPlatform(t *testing.T) {
	if got := shortcutForPlatform("CmdOrCtrl+K", "darwin"); got != "Cmd+K" {
		t.Errorf("darwin = %q", got)
	}
	if got := shortcutForPlatform("CmdOrCtrl+K", "linux"); got != "Ctrl+K" {
		t.Errorf("linux = %q", got)
	}
}

func TestDefaultMenusSkipMissingPages(t *testing.T) {
	menus := defaultMenus([]Route{{Pattern: "GET /"}})
	for _, m := range menus {
		if m.Label == "Help" {
			t.Fatalf("Help menu should be omitted without /about: %+v", menus)
		}
	}
	menus = defaultMenus([]Route{{Pattern: "GET /about"}})
	found := false
	for _, m := range menus {
		if m.Label == "Help" {
			found = true
		}
	}
	if !found {
		t.Errorf("Help menu missing with /about: %+v", menus)
	}
}

func TestFrameworkStaticAssets(t *testing.T) {
	base := serve(t, testApp())
	for _, p := range []string{"/__snappy/static/css/app.css", "/__snappy/static/js/snappy.js", "/__snappy/static/favicon.svg"} {
		if code, _ := get(t, base+p); code != 200 {
			t.Errorf("%s status=%d", p, code)
		}
	}
}

func TestNormalizePattern(t *testing.T) {
	cases := map[string]string{
		"/":           "/{$}",
		"GET /":       "GET /{$}",
		"/settings":   "/settings",
		"GET /{$}":    "GET /{$}",
		"/items/{id}": "/items/{id}",
	}
	for in, want := range cases {
		if got := normalizePattern(in); got != want {
			t.Errorf("normalizePattern(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPatternMatchesPath(t *testing.T) {
	cases := []struct {
		pat, path string
		want      bool
	}{
		{"/{$}", "/", true},
		{"/{$}", "/x", false},
		{"/api/info", "/api/info", true},
		{"/api/info", "/api/info/", false},
		{"/items/{id}", "/items/42", true},
		{"/items/{id}", "/items/", false},
		{"/items/{id}", "/items/42/extra", false},
		{"/files/{path...}", "/files/a/b.txt", true},
		{"/static/", "/static/css/app.css", true},
		{"/static/", "/other", false},
		{"/__snappy/invoke/{action}", "/__snappy/invoke/app.quit", true},
	}
	for _, tc := range cases {
		if got := patternMatchesPath(tc.pat, tc.path); got != tc.want {
			t.Errorf("patternMatchesPath(%q, %q) = %v, want %v", tc.pat, tc.path, got, tc.want)
		}
	}
}

func TestNormalizeClampsMinSize(t *testing.T) {
	c := normalizeConfig(Config{Width: 400, Height: 300})
	if c.MinWidth != 400 || c.MinHeight != 300 {
		t.Errorf("min size not clamped to size: %+v", c)
	}
	if err := c.validate(); err != nil {
		t.Errorf("validate: %v", err)
	}
}
