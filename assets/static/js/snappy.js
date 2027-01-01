/* Snappy browser client. Loaded automatically by the app shell; also
   safe to use from your own pages (window.snappy is always defined when
   the shell template is used).
   API: snappy.invoke(name, payload?), snappy.on(event, cb),
        snappy.navigate(path), snappy.toast(msg), snappy.meta(),
        snappy.theme(), snappy.setTheme(name), snappy.ready */
(function () {
  "use strict";
  var metaCache = null;
  var metaPromise = null;
  var listeners = {};
  var specMenuOpen = null;

  function toast(msg, kind) {
    var box = document.getElementById("toasts");
    if (!box) return;
    if (msg && typeof msg === "object") msg = msg.message || msg.text || JSON.stringify(msg);
    var el = document.createElement("div");
    el.className = "toast" + (kind ? " toast-" + kind : "");
    el.textContent = String(msg);
    el.addEventListener("click", function () { el.remove(); });
    box.appendChild(el);
    setTimeout(function () { el.remove(); }, 4500);
  }

  function getMeta(force) {
    if (!force && metaCache) return Promise.resolve(metaCache);
    if (!force && metaPromise) return metaPromise;
    metaPromise = fetch("/__snappy/meta", { headers: { Accept: "application/json" } })
      .then(function (r) { return r.json(); })
      .then(function (m) { metaCache = m; return m; })
      .catch(function (e) { metaPromise = null; throw e; });
    return metaPromise;
  }

  function rawInvoke(name, payload) {
    return fetch("/__snappy/invoke/" + encodeURIComponent(name), {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify(payload === undefined ? {} : payload)
    }).then(function (r) {
      return r.json().catch(function () { return { ok: false, error: "bad response" }; })
        .then(function (data) {
          if (!data.ok) throw new Error(data.error || ("action " + name + " failed"));
          return data.result;
        });
    });
  }

  /* invoke() always calls the server. Built-in server actions return
     hints that are applied here: app.reload -> {reload:true} reloads the
     page, app.theme.toggle -> {theme:"toggle"} flips the theme. A user
     action registered under a built-in name overrides the built-in on
     the server and its result is used as-is (no hint handling). */
  function invoke(name, payload) {
    return rawInvoke(name, payload).then(function (result) {
      if (result && typeof result === "object") {
        if (result.reload) window.location.reload();
        if (result.theme === "toggle") setTheme(theme() === "dark" ? "light" : "dark");
        if (result.quitting) toast("Shutting down… you can close this tab.");
      }
      return result;
    }).catch(function (err) {
      toast(err.message);
      throw err;
    });
  }

  function navigate(path) { window.location.href = path; }

  function on(event, cb) {
    (listeners[event] = listeners[event] || []).push(cb);
    return api;
  }
  function off(event, cb) {
    var arr = listeners[event] || [];
    listeners[event] = cb ? arr.filter(function (f) { return f !== cb; }) : [];
    return api;
  }
  function dispatch(name, data) {
    (listeners[name] || []).slice().forEach(function (cb) {
      try { cb(data); } catch (e) { console.error(e); }
    });
    (listeners["*"] || []).slice().forEach(function (cb) {
      try { cb({ name: name, data: data }); } catch (e) { console.error(e); }
    });
  }

  /* ---- theme ---- */
  function theme() {
    var saved = null;
    try { saved = localStorage.getItem("snappy-theme"); } catch (e) {}
    if (saved === "dark" || saved === "light") return saved;
    return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  function setTheme(name) {
    document.documentElement.setAttribute("data-theme", name);
    try { localStorage.setItem("snappy-theme", name); } catch (e) {}
  }
  setTheme(theme());

  /* ---- server events (SSE) ---- */
  function connectEvents() {
    if (!window.EventSource) return;
    var es = new EventSource("/__snappy/events");
    es.onmessage = function (ev) {
      var msg;
      try { msg = JSON.parse(ev.data); } catch (e) { return; }
      if (msg.name === "toast" && typeof msg.data !== "string") {
        toast((msg.data && (msg.data.message || msg.data.text)) || "Notification");
      } else if (msg.name === "toast") {
        toast(msg.data);
      }
      dispatch(msg.name, msg.data);
    };
    /* EventSource auto-reconnects; nothing to do on error. */
  }

  /* ---- menus & shortcuts ---- */
  function closeMenus(except) {
    document.querySelectorAll(".menu.open").forEach(function (m) {
      if (m !== except) m.classList.remove("open");
    });
    if (specMenuOpen === except) specMenuOpen = null;
  }

  function runAction(name) {
    if (!name) return;
    return invoke(name).catch(function () { /* toasted already */ }).then(function () { closeMenus(); });
  }

  function normalizeKey(e) {
    var k = e.key;
    if (k === " ") k = "Space";
    if (k.length === 1) k = k.toUpperCase();
    return k;
  }
  function comboOf(e) {
    var parts = [];
    var isMac = /Mac|iPhone|iPad/.test(navigator.platform || "");
    if (isMac ? e.metaKey : e.ctrlKey) parts.push("CmdOrCtrl");
    if (e.altKey) parts.push("Alt");
    if (e.shiftKey) parts.push("Shift");
    parts.push(normalizeKey(e));
    return parts.join("+");
  }
  function installShortcuts(menus) {
    var map = {};
    (menus || []).forEach(function (menu) {
      (menu.items || []).forEach(function (item) {
        if (item.shortcut && (item.route || item.action)) map[item.shortcut] = item;
      });
    });
    document.addEventListener("keydown", function (e) {
      var item = map[comboOf(e)];
      if (!item) return;
      e.preventDefault();
      if (item.route) navigate(item.route);
      else runAction(item.action);
    });
  }

  function initMenus() {
    document.querySelectorAll(".menu-label").forEach(function (btn) {
      btn.addEventListener("click", function (ev) {
        ev.stopPropagation();
        var menu = btn.closest(".menu");
        var wasOpen = menu.classList.contains("open");
        closeMenus(menu);
        if (!wasOpen) { menu.classList.add("open"); specMenuOpen = menu; }
      });
    });
    document.addEventListener("click", function (ev) {
      var item = ev.target.closest("[data-action]");
      if (item) { runAction(item.getAttribute("data-action")); return; }
      if (!ev.target.closest(".menu")) closeMenus();
    });
    document.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape") closeMenus();
    });
    document.querySelectorAll(".menu-item[disabled]").forEach(function (el) {
      el.addEventListener("click", function (ev) { ev.preventDefault(); ev.stopPropagation(); });
    });
  }

  function init() {
    initMenus();
    connectEvents();
    getMeta().then(function (meta) {
      installShortcuts(meta.menus);
      dispatch("ready", meta);
    }).catch(function (e) { console.warn("snappy: meta unavailable", e); });
  }

  var api = {
    invoke: invoke,
    on: on,
    off: off,
    navigate: navigate,
    toast: toast,
    meta: function (force) { return getMeta(force); },
    theme: theme,
    setTheme: setTheme,
    ready: null, /* replaced below */
    /* reload is just invoke("app.reload") with a friendly name */
    reload: function () { window.location.reload(); },
    quit: function () { return invoke("app.quit"); }
  };
  api.ready = getMeta().catch(function () { return null; });
  window.snappy = api;

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
