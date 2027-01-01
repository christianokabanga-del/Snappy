package snappy

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Config holds the user-visible application settings. Prefer the
// functional options (WithTitle, WithSize, ...) over setting fields
// directly; Config is exported so custom Window drivers and tooling can
// read the effective settings.
type Config struct {
	// Title is the application/window title shown in the UI shell.
	Title string
	// Version is the application version shown in the shell footer.
	Version string
	// Width/Height are the requested window size in pixels.
	Width, Height int
	// MinWidth/MinHeight are the requested minimum window size.
	MinWidth, MinHeight int
	// Addr is the TCP listen address, e.g. "127.0.0.1:0".
	Addr string
	// OpenBrowser opens a browser window on startup when true.
	OpenBrowser bool
	// AppMode prefers a Chromium app window over a normal browser tab.
	AppMode bool
	// Debug enables debug-level logging.
	Debug bool
}

// defaultConfig returns the starter defaults: a 1100x750 window served
// from an ephemeral loopback port.
func defaultConfig() Config {
	return Config{
		Title:       "Snappy App",
		Version:     "0.1.0",
		Width:       1100,
		Height:      750,
		MinWidth:    720,
		MinHeight:   500,
		Addr:        "127.0.0.1:0",
		OpenBrowser: true,
	}
}

// normalizeConfig fills zero fields with defaults (so functional options
// that set a zero value degrade to the default rather than breaking).
func normalizeConfig(c Config) Config {
	d := defaultConfig()
	if c.Title == "" {
		c.Title = d.Title
	}
	if c.Version == "" {
		c.Version = d.Version
	}
	if c.Width <= 0 {
		c.Width = d.Width
	}
	if c.Height <= 0 {
		c.Height = d.Height
	}
	if c.MinWidth <= 0 {
		c.MinWidth = d.MinWidth
	}
	if c.MinHeight <= 0 {
		c.MinHeight = d.MinHeight
	}
	if c.Addr == "" {
		c.Addr = d.Addr
	}
	// A minimum size larger than the window itself is meaningless
	// (and easy to hit by setting only WithSize) — clamp, don't fail.
	if c.MinWidth > c.Width {
		c.MinWidth = c.Width
	}
	if c.MinHeight > c.Height {
		c.MinHeight = c.Height
	}
	return c
}

// configFromEnv applies runtime environment overrides on top of cfg.
// It is applied at Run time only — tests and Handler() are unaffected.
//
//	SNAPPY_ADDR          full listen address, e.g. "0.0.0.0:8080"
//	SNAPPY_HOST          listen host (combined with SNAPPY_PORT)
//	SNAPPY_PORT          listen port (combined with SNAPPY_HOST, or 127.0.0.1)
//	SNAPPY_NO_BROWSER=1  disables opening a browser window
//	SNAPPY_OPEN_BROWSER=0|1  explicit browser on/off
//	SNAPPY_APP_MODE=1    prefers a Chromium app window
//	SNAPPY_DEBUG=1       enables debug logging
func configFromEnv(c Config, getenv func(string) string) Config {
	if v := strings.TrimSpace(getenv("SNAPPY_ADDR")); v != "" {
		c.Addr = v
	} else {
		host := strings.TrimSpace(getenv("SNAPPY_HOST"))
		port := strings.TrimSpace(getenv("SNAPPY_PORT"))
		switch {
		case host != "" && port != "":
			c.Addr = net.JoinHostPort(host, port)
		case port != "":
			c.Addr = net.JoinHostPort("127.0.0.1", port)
		case host != "":
			// Keep the configured port (or ephemeral port 0).
			_, p, err := net.SplitHostPort(c.Addr)
			if err != nil || p == "" {
				p = "0"
			}
			c.Addr = net.JoinHostPort(host, p)
		}
	}
	if getenv("SNAPPY_NO_BROWSER") == "1" {
		c.OpenBrowser = false
	}
	switch getenv("SNAPPY_OPEN_BROWSER") {
	case "0", "false":
		c.OpenBrowser = false
	case "1", "true":
		c.OpenBrowser = true
	}
	if getenv("SNAPPY_APP_MODE") == "1" {
		c.AppMode = true
	}
	if getenv("SNAPPY_DEBUG") == "1" {
		c.Debug = true
	}
	return normalizeConfig(c)
}

// browserURL turns the actual listen address into a URL a same-machine
// browser can open: wildcard bind addresses become 127.0.0.1.
func browserURL(listen net.Addr) (string, error) {
	tcp, ok := listen.(*net.TCPAddr)
	if !ok {
		return "", fmt.Errorf("snappy: unexpected listen address %T", listen)
	}
	host := tcp.IP.String()
	if tcp.IP == nil || tcp.IP.IsUnspecified() {
		host = "127.0.0.1"
	}
	u := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, fmt.Sprint(tcp.Port))}
	return u.String(), nil
}
