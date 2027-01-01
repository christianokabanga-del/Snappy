package snappy

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Window is the seam between the framework and the OS. An App presents
// its UI through exactly one Window driver.
//
// Contract: Open presents the UI at url and blocks until the window is
// closed (or ctx is cancelled). Close asks the window to close, which
// unblocks Open; Close must be safe to call more than once and safe to
// call before Open. Run relies on Open returning to shut the app down.
//
// The default driver is BrowserWindow (no CGO, no dependencies). Plug in
// a native WebView driver with WithWindow to get a true OS window — see
// the "Native windows" section of the README for a worked example.
type Window interface {
	Open(ctx context.Context, cfg Config, url string) error
	Close() error
}

// BrowserWindow is the default Window driver. It opens the app URL in the
// user's default browser (or, with Config.AppMode, in a Chromium app
// window when one is available) and blocks until Close is called or the
// context is cancelled.
//
// In browser-tab mode there is no reliable "tab closed" signal, so the
// app runs until interrupted (Ctrl+C), the app.quit action fires, or
// App.Quit is called. In Chromium app mode the browser process exiting
// (window closed) shuts the app down.
type BrowserWindow struct {
	mu        sync.Mutex
	closed    chan struct{}
	closeOnce sync.Once
	cmd       *exec.Cmd    // chromium app-mode child, if any
	profile   string       // temp profile dir for app mode, if any
	launched  string       // what was launched, for logging/tests
	logger    *slog.Logger // set by App.Run when available
}

func (w *BrowserWindow) log() *slog.Logger {
	if w.logger != nil {
		return w.logger
	}
	return slog.Default()
}

// NewBrowserWindow returns a ready-to-use BrowserWindow.
func NewBrowserWindow() *BrowserWindow {
	return &BrowserWindow{closed: make(chan struct{})}
}

func (w *BrowserWindow) ensure() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed == nil {
		w.closed = make(chan struct{})
	}
}

// Open launches the browser/app window and blocks until Close or ctx done.
func (w *BrowserWindow) Open(ctx context.Context, cfg Config, url string) error {
	w.ensure()
	log := w.log()

	if !cfg.OpenBrowser {
		log.Info("serving (browser disabled)", "url", url)
	} else if cfg.AppMode {
		if w.openAppMode(cfg, url) {
			log.Info("opened app window", "url", url, "browser", w.launched)
		} else {
			log.Warn("chromium app mode unavailable, opening a browser tab instead", "url", url)
			w.openTab(cfg, url)
		}
	} else {
		w.openTab(cfg, url)
	}

	select {
	case <-w.closed:
		w.cleanup()
		return nil
	case <-ctx.Done():
		w.cleanup()
		return ctx.Err()
	}
}

// Close unblocks Open and terminates an app-mode browser child, if any.
func (w *BrowserWindow) Close() error {
	w.ensure()
	w.closeOnce.Do(func() { close(w.closed) })
	w.mu.Lock()
	cmd, profile := w.cmd, w.profile
	w.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill() // best effort; it is our own child window
	}
	if profile != "" {
		_ = os.RemoveAll(profile)
	}
	return nil
}

func (w *BrowserWindow) cleanup() {
	// Close does the heavy lifting; cleanup just ensures the same path.
	_ = w.Close()
}

// openTab tries each candidate opener in order and launches the first
// that exists. Failure is logged, not fatal: the URL is always printed
// by Run, so the app remains usable headless.
func (w *BrowserWindow) openTab(cfg Config, url string) {
	log := w.log()
	for _, c := range browserCommands(runtimeGOOS(), url, getenvBROWSER()) {
		path, err := exec.LookPath(c.Name)
		if err != nil {
			log.Debug("opener not found", "name", c.Name)
			continue
		}
		cmd := exec.Command(path, c.Args...)
		if err := cmd.Start(); err != nil {
			log.Debug("opener failed to start", "name", c.Name, "err", err)
			continue
		}
		w.launched = c.Name
		log.Debug("opened browser tab", "opener", c.Name, "url", url)
		return
	}
	log.Warn("no browser opener found; open this URL manually", "url", url)
}

// openAppMode tries to open a Chromium app window. It reports false when
// no Chromium-based browser is available so the caller can fall back to
// a tab. On success the child exiting closes the window.
func (w *BrowserWindow) openAppMode(cfg Config, url string) bool {
	log := w.log()
	tmp, err := os.MkdirTemp("", "snappy-chrome-*")
	if err != nil {
		log.Debug("app mode: no temp profile dir", "err", err)
		return false
	}
	for _, c := range chromiumCommands(runtimeGOOS(), cfg, url, tmp, os.Getenv) {
		path, err := exec.LookPath(c.Name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, c.Args...)
		if err := cmd.Start(); err != nil {
			log.Debug("app mode launch failed", "name", c.Name, "err", err)
			continue
		}
		w.mu.Lock()
		w.cmd, w.profile, w.launched = cmd, tmp, c.Name
		w.mu.Unlock()
		go func() {
			_ = cmd.Wait()
			_ = w.Close() // window closed → shut the app down
		}()
		return true
	}
	_ = os.RemoveAll(tmp)
	return false
}

// ---- opener selection (pure functions, unit-tested) ------------------------

type openCommand struct {
	Name string
	Args []string
}

// browserCommands returns the ordered opener candidates for a platform.
// An explicit $BROWSER (with optional %s placeholder) takes precedence,
// mirroring the usual Unix convention.
func browserCommands(goos, url, browserEnv string) []openCommand {
	if browserEnv != "" {
		fields := strings.Fields(browserEnv)
		args := make([]string, 0, len(fields))
		hasSlot := false
		for _, f := range fields[1:] {
			if strings.Contains(f, "%s") {
				f = strings.ReplaceAll(f, "%s", url)
				hasSlot = true
			}
			args = append(args, f)
		}
		if !hasSlot {
			args = append(args, url)
		}
		return []openCommand{{Name: fields[0], Args: args}}
	}
	switch goos {
	case "darwin":
		return []openCommand{{Name: "open", Args: []string{url}}}
	case "windows":
		return []openCommand{{Name: "rundll32", Args: []string{"url.dll,FileProtocolHandler", url}}}
	default: // linux, freebsd, ...
		return []openCommand{
			{Name: "xdg-open", Args: []string{url}},
			{Name: "gio", Args: []string{"open", url}},
			{Name: "gnome-open", Args: []string{url}},
		}
	}
}

// chromiumCommands returns app-mode candidates for a platform.
func chromiumCommands(goos string, cfg Config, url, profile string, getenv func(string) string) []openCommand {
	size := fmt.Sprintf("--window-size=%d,%d", cfg.Width, cfg.Height)
	base := []string{"--app=" + url, size, "--no-first-run", "--user-data-dir=" + profile}
	var cmds []openCommand
	switch goos {
	case "darwin":
		for _, app := range []string{"Google Chrome", "Microsoft Edge", "Brave Browser", "Chromium"} {
			args := append([]string{"-a", app, "--args"}, base...)
			cmds = append(cmds, openCommand{Name: "open", Args: args})
		}
	case "windows":
		for _, p := range windowsChromiumPaths(getenv) {
			cmds = append(cmds, openCommand{Name: p, Args: base})
		}
		cmds = append(cmds, openCommand{Name: "chrome", Args: base})
	default:
		for _, name := range []string{
			"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
			"microsoft-edge", "microsoft-edge-stable", "brave-browser", "brave",
		} {
			cmds = append(cmds, openCommand{Name: name, Args: base})
		}
	}
	return cmds
}

func windowsChromiumPaths(getenv func(string) string) []string {
	var out []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
		root := getenv(env)
		if root == "" {
			continue
		}
		out = append(out,
			filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
		)
	}
	return out
}

// runtimeGOOS/getenvBROWSER are tiny indirections so the pure command
// builders stay testable without touching the real environment in tests
// for the parts that matter (browserCommands takes its inputs directly).
func runtimeGOOS() string   { return runtime.GOOS }
func getenvBROWSER() string { return os.Getenv("BROWSER") }
