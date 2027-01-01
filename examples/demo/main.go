// Snappy Demo — the starter app.
//
//	go run ./examples/demo
//
// Shows the pieces a real app needs: templated pages inside the app
// shell, a JSON API route, named actions callable from JavaScript,
// server-sent events (toasts), and a custom menu bar. The app itself
// lives in ./app (package app) so it can also be hosted as a plain
// HTTP server — see cmd/server and the README's Vercel section. Copy
// this directory as the starting point for your own app.
package main

import (
	"log"

	"github.com/christianokabanga-del/Snappy/examples/demo/app"
)

func main() {
	if err := app.New().Run(); err != nil {
		log.Fatal(err)
	}
}
