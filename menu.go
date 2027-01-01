package snappy

import (
	"sort"
	"strings"
)

// Menu is a top-level menu in the app's menu bar, e.g. File, Edit, Help.
type Menu struct {
	Label string     `json:"label"`
	Items []MenuItem `json:"items"`
}

// MenuItem is one entry in a Menu. It either navigates (Route), invokes a
// named action (Action and/or Handler), or is a Separator. Handler, when
// set, takes precedence over Action.
type MenuItem struct {
	Label     string `json:"label,omitempty"`
	Route     string `json:"route,omitempty"`
	Action    string `json:"action,omitempty"`
	Shortcut  string `json:"shortcut,omitempty"`
	Icon      string `json:"icon,omitempty"`
	Separator bool   `json:"separator,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`

	// Handler runs directly in Go when the item is triggered from the
	// UI shortcut/action path. It is never serialised to the browser.
	Handler ActionFunc `json:"-"`
}

// Sep returns a menu separator item.
func Sep() MenuItem { return MenuItem{Separator: true} }

// NavItem is a small helper for the common "go to a page" menu entry.
func NavItem(label, route string) MenuItem {
	return MenuItem{Label: label, Route: route}
}

// ActionItem is a small helper for the common "run a named action" entry.
func ActionItem(label, action string) MenuItem {
	return MenuItem{Label: label, Action: action}
}

// effectiveMenus returns the menus to render: the user's if they set any,
// otherwise sensible defaults derived from the registered routes.
func (a *App) effectiveMenus() []Menu {
	if a.menusSet {
		return a.menus
	}
	return defaultMenus(a.routes)
}

// defaultMenus builds File / View / Help menus for the starter shell.
// Entries pointing at pages that do not exist are omitted.
func defaultMenus(routes []Route) []Menu {
	has := func(p string) bool {
		for _, r := range routes {
			if routePath(r.EffectivePattern()) == p {
				return true
			}
		}
		return false
	}

	file := Menu{Label: "File"}
	if has("/") {
		file.Items = append(file.Items, NavItem("Home", "/"))
	}
	file.Items = append(file.Items,
		MenuItem{Label: "Reload", Action: "app.reload", Shortcut: "CmdOrCtrl+R"},
		Sep(),
		MenuItem{Label: "Quit", Action: "app.quit", Shortcut: "CmdOrCtrl+Shift+Q"},
	)

	view := Menu{Label: "View", Items: []MenuItem{
		{Label: "Toggle Theme", Action: "app.theme.toggle"},
	}}

	menus := []Menu{file, view}
	if has("/about") {
		menus = append(menus, Menu{Label: "Help", Items: []MenuItem{
			NavItem("About", "/about"),
		}})
	}
	return menus
}

// sortedNavRoutes returns the navigation routes in display order.
func (a *App) sortedNavRoutes() []Route {
	var nav []Route
	for _, r := range a.routes {
		if r.Nav {
			nav = append(nav, r)
		}
	}
	sort.SliceStable(nav, func(i, j int) bool { return nav[i].Order < nav[j].Order })
	return nav
}

// shortcutForPlatform normalises a shortcut string such as
// "CmdOrCtrl+Shift+P" against a GOOS value: "CmdOrCtrl" means Cmd (⌘) on
// macOS and Ctrl elsewhere. Matching itself happens in snappy.js; this is
// used for display metadata and tests.
func shortcutForPlatform(s, goos string) string {
	parts := strings.Split(s, "+")
	for i, p := range parts {
		if strings.EqualFold(p, "CmdOrCtrl") {
			if goos == "darwin" {
				parts[i] = "Cmd"
			} else {
				parts[i] = "Ctrl"
			}
		}
	}
	return strings.Join(parts, "+")
}
