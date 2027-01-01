// Minimal Snappy app: a title, two pages, and a JSON endpoint.
//
//	go run ./examples/minimal
//
// No templates, no assets, no build step — SimplePage bodies are raw
// HTML fragments rendered inside the framework's app shell. Grow this
// into a real app by adding templates/ (see examples/demo) or by
// registering handlers and actions of your own.
package main

import (
	"log"

	"github.com/christianokabanga-del/Snappy"
)

func main() {
	app := snappy.New(
		snappy.WithTitle("Minimal"),
		snappy.WithRoutes(
			snappy.SimplePage("/", "Home",
				`<h1>Hello from Snappy</h1>
				 <p>This page is a raw HTML fragment rendered inside the
				 framework shell — sidebar, menus and all.</p>
				 <p>Try the <a href="/api/hello">/api/hello</a> endpoint,
				 or press <strong>Quit</strong> in the top bar.</p>`),
			snappy.SimplePage("/about", "About",
				`<h1>About</h1><p>A Snappy starter app. Go backend, web UI,
				 one binary, every platform.</p>`),
			snappy.API("GET /api/hello", func(c *snappy.Ctx) error {
				return c.JSON(200, map[string]any{"hello": "world"})
			}),
		),
	)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
