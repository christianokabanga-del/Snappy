# Changelog

All notable changes to Snappy are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

- Initial framework release:
  - `snappy.New` app definition with functional options and sensible
    defaults (title, size, listen address, browser handling).
  - `BrowserWindow` window driver (system browser opener per-OS,
    `$BROWSER` support, optional Chromium app mode) behind a small
    `Window` interface for native drivers.
  - Go 1.22 `ServeMux` routing: templated pages, `SimplePage` quick
    pages, `HandlerFunc`/`Ctx` helpers, JSON APIs, path parameters,
    structured errors, middleware, and `Mount` for raw handlers.
  - Menu bar model with routes, named actions, direct handlers,
    separators and keyboard shortcuts; generated defaults from routes.
  - JS↔Go bridge: `window.snappy.invoke/on/navigate/toast/theme/meta`,
    named Go actions, built-ins (`app.quit`, `app.reload`,
    `app.theme.toggle`) and SSE events via `app.Emit`.
  - Default app shell (sidebar navigation, menus, toasts, dark theme)
    with embedded CSS/JS/favicon; overridable `layout.html`.
  - Lifecycle hooks, signal-aware graceful shutdown, `SNAPPY_*`
    environment configuration.
- Examples: `examples/minimal` and the `examples/demo` starter app.
- `Makefile` targets for running, testing and cross-compiling.
