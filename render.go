package snappy

import (
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"runtime"
	"strings"
	"time"
)

// Template convention
// --------------------
// The framework owns the app shell (sidebar, menu bar, toasts). A page
// template is a fragment that fills the shell's {{block "content"}}:
//
//	{{template "layout" .}}
//	{{define "content"}}
//	  <h1>Hello {{.Data.Name}}</h1>
//	{{end}}
//
// Rendering executes the page file's root template, which invokes
// "layout"; the layout in turn invokes "content". Because Go templates
// share one namespace per set, the framework clones the base set per
// page file behind the scenes — you just write fragments.
//
// Provide your own templates/layout.html to replace the shell entirely.
// Your page data is available as .Data; shell fields (.Title, .Nav,
// .Menus, .Version, ...) are documented on viewModel.

// simplePageData is the .Data for the built-in simple-page template.
type simplePageData struct {
	Heading string
	Body    template.HTML
}

// navEntry is one sidebar entry for the shell template.
type navEntry struct {
	Path   string
	Title  string
	Icon   string
	Active bool
}

// menuView / menuItemView are Menu/MenuItem prepared for templates:
// Handler funcs are resolved to effective action names (see above).
type menuView struct {
	Label string
	Items []menuItemView
}

type menuItemView struct {
	Label     string
	Route     string
	Action    string
	Shortcut  string
	Icon      string
	Separator bool
	Disabled  bool
}

func (a *App) menuViews() []menuView {
	src := a.effectiveMenus()
	out := make([]menuView, 0, len(src))
	for mi, m := range src {
		mv := menuView{Label: m.Label}
		for ii, item := range m.Items {
			iv := menuItemView{
				Label: item.Label, Route: item.Route, Action: item.Action,
				Shortcut: item.Shortcut, Icon: item.Icon,
				Separator: item.Separator, Disabled: item.Disabled,
			}
			if iv.Action == "" && item.Handler != nil {
				iv.Action = menuActionName(mi, ii)
			}
			mv.Items = append(mv.Items, iv)
		}
		out = append(out, mv)
	}
	return out
}

// viewModel is the dot value passed to layout/page templates.
type viewModel struct {
	// Title is the current page title; AppTitle is the app title.
	Title    string
	AppTitle string
	Version  string
	Year     int
	// CurrentPath is the request path being rendered.
	CurrentPath string
	// Nav is the sidebar entries (routes with Nav: true, in order).
	Nav []navEntry
	// Menus is the menu bar prepared for the shell template. Each
	// item's Action is the *effective* action: the named Action, or a
	// synthetic "__menu.<m>.<i>" name for items with a direct Handler.
	Menus []menuView
	// Data is whatever the handler/route supplied.
	Data any
	// Runtime facts, handy for About pages and footers.
	GoVersion string
	OS        string
	Arch      string
}

// buildBaseTemplates parses the framework templates, then the user's
// (user definitions win — notably a user layout.html).
func (a *App) buildBaseTemplates() (*template.Template, error) {
	t := template.New("snappy")
	var err error
	if t, err = t.ParseFS(frameworkTemplates, "*.html"); err != nil {
		return nil, fmt.Errorf("snappy: framework templates: %w", err)
	}
	if ut := a.userTemplates(); ut != nil {
		if t, err = t.ParseFS(ut, "*.html"); err != nil {
			return nil, fmt.Errorf("snappy: user templates: %w", err)
		}
	}
	return t, nil
}

// baseTemplate returns the cached base template set, building it once.
func (a *App) baseTemplate() (*template.Template, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tmpl != nil {
		return a.tmpl, nil
	}
	t, err := a.buildBaseTemplates()
	if err != nil {
		return nil, err
	}
	a.tmpl = t
	return t, nil
}

// templateClone returns (and caches) a template set for one page file:
// a clone of the base plus that file parsed on top.
func (a *App) templateClone(name string) (*template.Template, string, error) {
	name = path.Clean("/" + name)
	if strings.HasPrefix(name, "/") {
		name = name[1:]
	}
	a.cloneMu.Lock()
	defer a.cloneMu.Unlock()
	if c, ok := a.clones[name]; ok {
		return c, path.Base(name), nil
	}
	base, err := a.baseTemplate()
	if err != nil {
		return nil, "", err
	}
	clone, err := base.Clone()
	if err != nil {
		return nil, "", fmt.Errorf("snappy: clone templates: %w", err)
	}
	// Prefer the user's copy of the file, fall back to the framework's.
	parsed := false
	if ut := a.userTemplates(); ut != nil {
		if _, err := fs.Stat(ut, name); err == nil {
			if clone, err = clone.ParseFS(ut, name); err != nil {
				return nil, "", fmt.Errorf("snappy: template %s: %w", name, err)
			}
			parsed = true
		}
	}
	if !parsed {
		if _, err := fs.Stat(frameworkTemplates, name); err == nil {
			if clone, err = clone.ParseFS(frameworkTemplates, name); err != nil {
				return nil, "", fmt.Errorf("snappy: template %s: %w", name, err)
			}
			parsed = true
		}
	}
	if !parsed {
		return nil, "", Fail(http.StatusInternalServerError,
			fmt.Sprintf("template %q not found", name))
	}
	a.clones[name] = clone
	return clone, path.Base(name), nil
}

// renderTemplateData renders a page file inside the shell.
func (c *Ctx) renderTemplateData(status int, name string, data any) error {
	if c.wrote {
		return nil
	}
	tmpl, root, err := c.App.templateClone(name)
	if err != nil {
		return err
	}
	vm := c.App.viewModel(c, data)
	c.wrote = true
	c.Writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.Writer.WriteHeader(status)
	if err := tmpl.ExecuteTemplate(c.Writer, root, vm); err != nil {
		return fmt.Errorf("snappy: execute template %s: %w", name, err)
	}
	return nil
}

// viewModel builds the template dot value for this request.
func (a *App) viewModel(c *Ctx, data any) viewModel {
	title := a.cfg.Title
	if c.route != nil && c.route.Title != "" {
		title = c.route.Title
	}
	cur := strings.TrimSuffix(c.Request.URL.Path, "/")
	if cur == "" {
		cur = "/"
	}
	var nav []navEntry
	for _, r := range a.sortedNavRoutes() {
		p := routePath(r.EffectivePattern())
		active := cur == p || (p != "/" && strings.HasPrefix(cur, p+"/"))
		nav = append(nav, navEntry{Path: p, Title: r.Title, Icon: r.Icon, Active: active})
	}
	if c.route != nil && c.route.Template != "" && data == nil {
		data = c.route.Data
	}
	return viewModel{
		Title:       title,
		AppTitle:    a.cfg.Title,
		Version:     a.cfg.Version,
		Year:        time.Now().Year(),
		CurrentPath: c.Request.URL.Path,
		Nav:         nav,
		Menus:       a.menuViews(),
		Data:        data,
		GoVersion:   runtime.Version(),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
	}
}
