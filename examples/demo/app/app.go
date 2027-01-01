// Package app builds the Snappy Demo application.
//
// It exists as a reusable constructor — rather than living only in a
// main package — so the same demo can be run as a desktop/browser app
// (examples/demo) or hosted as a plain HTTP server (cmd/server, used
// for the Vercel deployment). Extra snappy.Options passed to New are
// applied after the demo defaults, so callers can override settings
// such as the listen address:
//
//	app.New(snappy.WithAddr(":8080"), snappy.WithOpenBrowser(false))
package app

import (
	"embed"
	"runtime"
	"sync"
	"time"

	"github.com/christianokabanga-del/Snappy"
)

//go:embed templates
var assets embed.FS

// state is your application state — plain Go, guarded for the
// concurrent handlers/actions the framework runs.
//
// Note: this state is in-memory and per-process. It resets when the
// process restarts (including on serverless cold starts) — replace it
// with a database or other durable store for a real hosted app.
type state struct {
	mu      sync.Mutex
	counter int
	note    string
	started time.Time
}

func (s *state) bump(delta int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counter += delta
	if s.counter < 0 {
		s.counter = 0
	}
	return s.counter
}

func (s *state) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counter
}

func (s *state) saveNote(note string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note = note
	return s.note
}

func (s *state) snapshot() (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counter, s.note
}

func (s *state) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counter = 0
}

type homeData struct{ Count int }
type settingsData struct{ Note string }

// New builds the demo Snappy app. Extra options override the demo
// defaults (applied last).
func New(extra ...snappy.Option) *snappy.App {
	st := &state{started: time.Now()}

	opts := []snappy.Option{
		snappy.WithTitle("Snappy Demo"),
		snappy.WithVersion("0.1.0"),
		snappy.WithSize(1100, 750),
		snappy.WithAssets(assets),

		snappy.WithRoutes(
			snappy.Route{
				Pattern: "GET /", Title: "Home", Icon: "⌂", Nav: true, Order: 0,
				Template: "home.html",
				Handler: func(c *snappy.Ctx) error {
					return c.Render(200, homeData{Count: st.count()})
				},
			},
			snappy.Route{
				Pattern: "GET /settings", Title: "Settings", Icon: "⚙", Nav: true, Order: 1,
				Template: "settings.html",
				Handler: func(c *snappy.Ctx) error {
					_, note := st.snapshot()
					return c.Render(200, settingsData{Note: note})
				},
			},
			snappy.Route{
				Pattern: "GET /about", Title: "About", Icon: "ⓘ", Nav: true, Order: 2,
				Template: "about.html",
			},

			// A plain JSON API route — same handlers you'd write anywhere.
			snappy.API("GET /api/info", func(c *snappy.Ctx) error {
				count, note := st.snapshot()
				return c.JSON(200, map[string]any{
					"title":    c.App.Title(),
					"version":  c.App.Config().Version,
					"uptimeNs": time.Since(st.started).Nanoseconds(),
					"counter":  count,
					"note":     note,
					"go":       runtime.Version(),
					"os":       runtime.GOOS,
					"arch":     runtime.GOARCH,
				})
			}),
		),

		// Named actions, callable from JS via snappy.invoke("demo.…")
		// and from the Demo menu / shortcuts.
		snappy.WithAction("demo.increment", func(c *snappy.ActionCtx) (any, error) {
			n := st.bump(1)
			c.App.Emit("counter.changed", map[string]any{"count": n})
			return map[string]any{"count": n}, nil
		}),
		snappy.WithAction("demo.reset", func(c *snappy.ActionCtx) (any, error) {
			st.reset()
			c.App.Emit("counter.changed", map[string]any{"count": 0})
			return map[string]any{"count": 0}, nil
		}),
		snappy.WithAction("demo.notify", func(c *snappy.ActionCtx) (any, error) {
			c.App.Emit("toast", "Hello from Go!")
			return map[string]any{"sent": true}, nil
		}),
		snappy.WithAction("demo.saveNote", func(c *snappy.ActionCtx) (any, error) {
			var in struct {
				Note string `json:"note"`
			}
			if err := c.Decode(&in); err != nil {
				return nil, err
			}
			saved := st.saveNote(in.Note)
			c.App.Emit("note.saved", map[string]any{"note": saved})
			return map[string]any{"note": saved}, nil
		}),

		snappy.WithMenu(
			snappy.Menu{Label: "File", Items: []snappy.MenuItem{
				snappy.NavItem("Home", "/"),
				{Label: "Reload", Action: "app.reload", Shortcut: "CmdOrCtrl+R"},
				snappy.Sep(),
				{Label: "Quit", Action: "app.quit", Shortcut: "CmdOrCtrl+Shift+Q"},
			}},
			snappy.Menu{Label: "View", Items: []snappy.MenuItem{
				{Label: "Toggle Theme", Action: "app.theme.toggle"},
			}},
			snappy.Menu{Label: "Demo", Items: []snappy.MenuItem{
				{Label: "Increment Counter", Action: "demo.increment", Shortcut: "CmdOrCtrl+."},
				{Label: "Send Notification", Action: "demo.notify"},
				snappy.Sep(),
				{Label: "Reset Counter", Action: "demo.reset"},
			}},
			snappy.Menu{Label: "Help", Items: []snappy.MenuItem{
				snappy.NavItem("About", "/about"),
			}},
		),
	}
	opts = append(opts, extra...)
	return snappy.New(opts...)
}
