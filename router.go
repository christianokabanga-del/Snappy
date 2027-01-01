package snappy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
)

// HandlerFunc handles a route. It receives a Ctx and may return an error:
// returning a *HTTPError (see Fail) responds with that status/message,
// any other error responds 500 without leaking internals to the client.
type HandlerFunc func(*Ctx) error

// Route is a single page or endpoint.
//
// Pattern is a Go 1.22 ServeMux pattern: "GET /", "POST /api/echo",
// "/items/{id}", "/files/{path...}", ... Path is a sugar alias used when
// Pattern is empty. Exactly one of Handler, Template or Body should be
// set; Handler wins, then Template, then Body.
//
//	// Page rendered from templates/settings.html, shown in the sidebar:
//	snappy.Route{Pattern: "GET /settings", Title: "Settings", Nav: true,
//		Template: "settings.html"}
//
//	// Quick page with no template file at all:
//	snappy.SimplePage("/about", "About", "<p>About this app.</p>")
//
//	// JSON endpoint:
//	snappy.Route{Pattern: "GET /api/info", Handler: func(c *snappy.Ctx) error {
//		return c.JSON(200, map[string]any{"ok": true})
//	}}
type Route struct {
	// Pattern is the ServeMux pattern. Method prefixes ("GET ") and
	// path parameters ("{id}") follow net/http in Go 1.22+.
	Pattern string
	// Path is an alias for Pattern, used when Pattern is empty.
	Path string
	// Title is the page title shown in the shell and sidebar.
	Title string
	// Icon is short text (a glyph or emoji) shown before Title in the
	// sidebar. It is HTML-escaped; keep it to one or two characters.
	Icon string
	// Nav shows this route in the sidebar navigation.
	Nav bool
	// Order controls sidebar ordering (lower first). Registration order
	// breaks ties.
	Order int
	// Template names a page template file from your assets'
	// templates/ directory (or the framework's). The template renders
	// inside the app shell; see the README for the {{define "content"}}
	// convention. Data is passed as .Data in the template.
	Template string
	// Data is the value passed as .Data when Template is rendered by
	// the default handler. Handlers that call c.Render override it.
	Data any
	// Body is raw HTML for a quick page with no template file. It is
	// trusted developer HTML rendered inside the shell — never feed it
	// unescaped user input. Used only when Handler and Template are unset.
	Body string
	// Handler handles the route. Nil means "render Template/Body".
	Handler HandlerFunc
}

// normalizePattern rewrites a bare "/" route pattern to the exact-root
// pattern "/{$}". In net/http, "/" alone is a catch-all subtree pattern
// that would shadow 404 handling; "/" as a *route* almost always means
// "the home page". Raw handlers registered with App.Mount keep literal
// pattern semantics, so a deliberate catch-all is still available.
func normalizePattern(p string) string {
	method, rest := "", p
	if i := strings.Index(p, " "); i >= 0 {
		method, rest = p[:i+1], p[i+1:]
	}
	if rest == "/" {
		return method + "/{$}"
	}
	return p
}

// EffectivePattern returns Pattern, or Path when Pattern is empty.
func (r Route) EffectivePattern() string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return r.Path
}

// routePath derives the display/navigation path from a pattern: the
// method prefix is dropped and parameters are truncated at the first
// "{...}" or wildcard segment. "/items/{id}" → "/items", "/" → "/".
func routePath(pattern string) string {
	p := pattern
	if i := strings.Index(p, " "); i >= 0 {
		p = p[i+1:]
	}
	if i := strings.IndexAny(p, "{*"); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return "/"
	}
	return p
}

// Page builds a navigation route rendered from a template file.
// data is available in the template as .Data.
func Page(pattern, title, templateName string, data any) Route {
	return Route{
		Pattern:  pattern,
		Title:    title,
		Nav:      true,
		Template: templateName,
		Data:     data,
	}
}

// SimplePage builds a navigation route whose body is a raw HTML fragment,
// rendered inside the app shell. No template file is needed — the fastest
// way to get a page running. body is trusted developer HTML.
func SimplePage(path, title, body string) Route {
	return Route{Pattern: path, Title: title, Nav: true, Body: body}
}

// API builds a non-navigation route from a HandlerFunc, typically a JSON
// endpoint ("GET /api/...", "POST /api/...").
func API(pattern string, h HandlerFunc) Route {
	return Route{Pattern: pattern, Handler: h}
}

// HTTPError is an error the framework turns into a specific HTTP response
// (status + message) instead of a generic 500.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

// Fail builds an HTTPError for a handler to return, e.g.
// return snappy.Fail(404, "no such item").
func Fail(status int, message string) error {
	return &HTTPError{Status: status, Message: message}
}

// Ctx is the per-request context handed to handlers. It bundles the
// request, response writer and app, plus small helpers for the common
// cases (JSON, templates, redirects, params).
type Ctx struct {
	App     *App
	Request *http.Request
	Writer  http.ResponseWriter

	route *Route
	wrote bool // a response header has been written through a helper
}

// Context returns the request context.
func (c *Ctx) Context() context.Context { return c.Request.Context() }

// Param returns a ServeMux path parameter, e.g. c.Param("id") for the
// pattern "/items/{id}".
func (c *Ctx) Param(name string) string { return c.Request.PathValue(name) }

// Query returns a query parameter value.
func (c *Ctx) Query(name string) string { return c.Request.URL.Query().Get(name) }

// QueryDefault returns a query parameter or def when absent/empty.
func (c *Ctx) QueryDefault(name, def string) string {
	if v := c.Query(name); v != "" {
		return v
	}
	return def
}

// DecodeJSON decodes the JSON request body into v. An empty body is a
// no-op (v is left untouched), which keeps optional-payload actions terse.
func (c *Ctx) DecodeJSON(v any) error {
	return decodeJSONBody(c.Request, v)
}

func decodeJSONBody(r *http.Request, v any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &HTTPError{Status: http.StatusBadRequest, Message: "invalid JSON body: " + err.Error()}
	}
	return nil
}

// JSON writes v as a JSON response with the given status.
func (c *Ctx) JSON(status int, v any) error {
	if c.wrote {
		return nil
	}
	c.wrote = true
	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.Writer.WriteHeader(status)
	enc := json.NewEncoder(c.Writer)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// Text writes a plain-text response.
func (c *Ctx) Text(status int, s string) error {
	if c.wrote {
		return nil
	}
	c.wrote = true
	c.Writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.Writer.WriteHeader(status)
	_, err := c.Writer.Write([]byte(s))
	return err
}

// HTML writes a raw HTML response (outside the app shell).
func (c *Ctx) HTML(status int, html string) error {
	if c.wrote {
		return nil
	}
	c.wrote = true
	c.Writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.Writer.WriteHeader(status)
	_, err := c.Writer.Write([]byte(html))
	return err
}

// Redirect sends a 303 See Other redirect to path (or absolute URL).
func (c *Ctx) Redirect(path string) error {
	if c.wrote {
		return nil
	}
	c.wrote = true
	http.Redirect(c.Writer, c.Request, path, http.StatusSeeOther)
	return nil
}

// Render renders the route's page template inside the app shell.
// data is available in the template as .Data. It is an error to call
// Render on a route with no Template (and no Body).
func (c *Ctx) Render(status int, data any) error {
	if c.route != nil && c.route.Template != "" {
		return c.renderTemplate(status, c.route.Template, data)
	}
	if c.route != nil && c.route.Body != "" {
		return c.renderSimple(status, c.route, nil)
	}
	return Fail(http.StatusInternalServerError, "route has no template to render")
}

// RenderTemplate renders an arbitrary named page template (a file from
// your assets' templates/ directory, e.g. "home.html") inside the shell.
func (c *Ctx) RenderTemplate(status int, name string, data any) error {
	return c.renderTemplate(status, name, data)
}

// renderSimple renders a Body/SimplePage route through the framework's
// built-in simple-page template.
func (c *Ctx) renderSimple(status int, r *Route, _ any) error {
	heading := r.Title
	if heading == "" {
		heading = c.App.cfg.Title
	}
	data := simplePageData{Heading: heading, Body: template.HTML(r.Body)}
	return c.renderTemplateData(status, "simple.html", data)
}

func (c *Ctx) renderTemplate(status int, name string, data any) error {
	return c.renderTemplateData(status, name, data)
}

// writeError maps a handler error to a response: HTTPError keeps its
// status/message; anything else is a logged 500. JSON for /api/ paths and
// JSON clients, a shell error page otherwise.
func (a *App) writeError(c *Ctx, err error) {
	if c.wrote {
		a.log().Error("handler error after response written",
			"path", c.Request.URL.Path, "err", err)
		return
	}
	status := http.StatusInternalServerError
	message := "Internal Server Error"
	var he *HTTPError
	if errors.As(err, &he) {
		status, message = he.Status, he.Message
	} else {
		a.log().Error("handler error", "method", c.Request.Method,
			"path", c.Request.URL.Path, "err", err)
	}
	if wantsJSON(c.Request) {
		_ = c.JSON(status, map[string]any{"ok": false, "error": message})
		return
	}
	data := simplePageData{
		Heading: fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Body:    template.HTML(escapeHTML(message)),
	}
	if rerr := c.renderTemplateData(status, "simple.html", data); rerr != nil {
		a.log().Error("rendering error page failed", "err", rerr)
		http.Error(c.Writer, message, status)
	}
}

func wantsJSON(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

// escapeHTML is a tiny wrapper so router.go does not depend on ordering
// with html.EscapeString call sites elsewhere.
func escapeHTML(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;",
	)
	return r.Replace(s)
}
