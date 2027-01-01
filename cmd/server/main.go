// Command server runs the Snappy Demo as a plain HTTP server.
//
// It is the entrypoint Vercel's Go framework preset looks for
// (cmd/server/main.go) — see vercel.json at the repo root — and it
// follows the hosted-server contract: listen on the PORT environment
// variable, bound to all interfaces, and never open a browser window.
//
// Run it anywhere:
//
//	PORT=8080 go run ./cmd/server
//
// Replace the demo app with your own snappy.New(...) app to host a
// real Snappy application the same way.
package main

import (
	"log"
	"net"
	"os"

	"github.com/christianokabanga-del/Snappy"
	"github.com/christianokabanga-del/Snappy/examples/demo/app"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	host := os.Getenv("SNAPPY_HOST")
	addr := net.JoinHostPort(host, port) // host "" → ":port" (all interfaces)

	a := app.New(
		snappy.WithAddr(addr),
		snappy.WithOpenBrowser(false),
	)
	if err := a.Run(); err != nil {
		log.Fatal(err)
	}
}
