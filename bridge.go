package snappy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"time"
)

// ActionFunc handles a named action invoked from JavaScript
// (window.snappy.invoke) or from a menu item. Return a JSON-marshalable
// result, or a *HTTPError (via Fail) for a specific error response.
type ActionFunc func(*ActionCtx) (any, error)

// ActionCtx is passed to ActionFuncs.
type ActionCtx struct {
	App     *App
	Context context.Context
	Name    string
	// Payload is the raw JSON payload sent by the client (may be empty).
	Payload json.RawMessage
}

// Decode unmarshals the JSON payload into v. An empty payload is a no-op,
// so actions with no arguments need not check for nil.
func (c *ActionCtx) Decode(v any) error {
	if len(c.Payload) == 0 {
		return nil
	}
	if err := json.Unmarshal(c.Payload, v); err != nil {
		return Fail(http.StatusBadRequest, "invalid action payload: "+err.Error())
	}
	return nil
}

// Event is a server-to-browser message delivered over Server-Sent Events
// (see App.Emit and window.snappy.on in snappy.js).
type Event struct {
	Name string `json:"name"`
	Data any    `json:"data,omitempty"`
	Time string `json:"time"`
}

// built-in action names. Users may override any of them by registering
// an action with the same name.
const (
	ActionQuit        = "app.quit"
	ActionReload      = "app.reload"
	ActionThemeToggle = "app.theme.toggle"
)

// Emit broadcasts an event to every connected browser window. Clients
// receive it via window.snappy.on(name, func(data) { ... }); the name
// "toast" is special: the default UI shows data as a toast notification.
// Emit is safe for concurrent use and never blocks — slow clients may
// miss events rather than stall the app.
func (a *App) Emit(name string, data any) {
	ev := Event{Name: name, Data: data, Time: time.Now().UTC().Format(time.RFC3339)}
	a.subsMu.Lock()
	defer a.subsMu.Unlock()
	for ch := range a.subs {
		select {
		case ch <- ev:
		default: // drop for slow consumers rather than block
		}
	}
}

// Quit closes the window and shuts the app down gracefully. It is safe to
// call from handlers, actions and hooks, before or during Run.
func (a *App) Quit() {
	a.runMu.Lock()
	win, stop := a.activeWin, a.stopServer
	a.runMu.Unlock()
	if win != nil {
		_ = win.Close()
	}
	if stop != nil {
		go stop()
	}
}

// setActive records the running window/server for Quit.
func (a *App) setActive(win Window, stop func()) {
	a.runMu.Lock()
	a.activeWin, a.stopServer = win, stop
	a.runMu.Unlock()
}

func (a *App) clearActive() {
	a.runMu.Lock()
	a.activeWin, a.stopServer = nil, nil
	a.runMu.Unlock()
}

// dispatchAction runs a user action, else a built-in, else 404.
func (a *App) dispatchAction(ctx context.Context, name string, payload json.RawMessage) (any, error) {
	if fn, ok := a.actions[name]; ok {
		return fn(&ActionCtx{App: a, Context: ctx, Name: name, Payload: payload})
	}
	switch name {
	case ActionQuit:
		go func() {
			// Give the invoke response a moment to flush first.
			time.Sleep(25 * time.Millisecond)
			a.Quit()
		}()
		return map[string]any{"quitting": true}, nil
	case ActionReload:
		// Handled client-side in snappy.js; the hint also covers
		// direct invoke("app.reload") calls.
		return map[string]any{"reload": true}, nil
	case ActionThemeToggle:
		return map[string]any{"theme": "toggle"}, nil
	}
	return nil, Fail(http.StatusNotFound, fmt.Sprintf("unknown action %q", name))
}

// actionNames lists user + built-in action names, sorted.
func (a *App) actionNames() []string {
	names := []string{ActionQuit, ActionReload, ActionThemeToggle}
	for n := range a.actions {
		seen := false
		for _, b := range names {
			if b == n {
				seen = true
				break
			}
		}
		if !seen {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// ---- HTTP endpoints under /__snappy/ ---------------------------------------

type routeMeta struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
	Nav   bool   `json:"nav"`
}

type appMeta struct {
	Title     string      `json:"title"`
	Version   string      `json:"version"`
	Width     int         `json:"width"`
	Height    int         `json:"height"`
	GoVersion string      `json:"goVersion"`
	OS        string      `json:"os"`
	Arch      string      `json:"arch"`
	Routes    []routeMeta `json:"routes"`
	Menus     []Menu      `json:"menus"`
	Actions   []string    `json:"actions"`
}

func (a *App) handleMeta(w http.ResponseWriter, r *http.Request) {
	routes := make([]routeMeta, 0, len(a.routes))
	for _, rt := range a.routes {
		routes = append(routes, routeMeta{
			Path:  routePath(rt.EffectivePattern()),
			Title: rt.Title,
			Icon:  rt.Icon,
			Nav:   rt.Nav,
		})
	}
	meta := appMeta{
		Title:     a.cfg.Title,
		Version:   a.cfg.Version,
		Width:     a.cfg.Width,
		Height:    a.cfg.Height,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Routes:    routes,
		Menus:     a.effectiveMenus(),
		Actions:   a.actionNames(),
	}
	writeJSON(w, http.StatusOK, meta)
}

func (a *App) handleInvoke(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("action")
	var payload json.RawMessage
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest,
				map[string]any{"ok": false, "error": "invalid JSON payload"})
			return
		}
	}
	result, err := a.dispatchAction(r.Context(), name, payload)
	if err != nil {
		status := http.StatusInternalServerError
		msg := "internal error"
		var he *HTTPError
		if errors.As(err, &he) {
			status, msg = he.Status, he.Message
		} else {
			a.log().Error("action failed", "action", name, "err", err)
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": msg})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": result})
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch := make(chan Event, 16)
	a.subsMu.Lock()
	if a.subs == nil {
		a.subs = make(map[chan Event]struct{})
	}
	a.subs[ch] = struct{}{}
	a.subsMu.Unlock()
	defer func() {
		a.subsMu.Lock()
		delete(a.subs, ch)
		a.subsMu.Unlock()
	}()

	// initial hello so clients know the pipe is up
	fmt.Fprintf(w, "data: %s\n\n", `{"name":"ready","data":null}`)
	flusher.Flush()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-ch:
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

// writeJSON is the shared JSON responder for framework endpoints.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
