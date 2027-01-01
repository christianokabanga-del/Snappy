package snappy

import (
	"embed"
	"io/fs"
)

// defaultAssets are the framework's built-in UI shell: layout + simple
// page templates, CSS, the JS bridge client and a favicon. They live in
// assets/ in this repository/package.
//
//go:embed assets/templates assets/static
var defaultAssets embed.FS

// frameworkTemplates is the templates/ subtree of defaultAssets.
// frameworkStatic is the static/ subtree.
var (
	frameworkTemplates, _ = fs.Sub(defaultAssets, "assets/templates")
	frameworkStatic, _    = fs.Sub(defaultAssets, "assets/static")
)

// userTemplates returns the templates/ subtree of the user's assets, or
// nil when the user provided no assets (or no templates directory).
func (a *App) userTemplates() fs.FS {
	if a.assets == nil {
		return nil
	}
	sub, err := fs.Sub(a.assets, "templates")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "."); err != nil {
		return nil
	}
	byName, _ := fs.Glob(sub, "*.html")
	if len(byName) == 0 {
		return nil
	}
	return sub
}

// userStatic returns the static/ subtree of the user's assets, or nil.
func (a *App) userStatic() fs.FS {
	if a.assets == nil {
		return nil
	}
	sub, err := fs.Sub(a.assets, "static")
	if err != nil {
		return nil
	}
	if st, err := fs.Stat(sub, "."); err != nil || !st.IsDir() {
		return nil
	}
	return sub
}
