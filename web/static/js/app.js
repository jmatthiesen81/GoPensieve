// GoPensieve – progressive enhancements. Every view works without JavaScript;
// this only adds the theme switch and the mobile navigation.
(function () {
  "use strict";
  var root = document.documentElement;
  var KEY = "gopensieve-theme";
  var order = ["system", "light", "dark"];

  function apply(theme) {
    if (theme === "light" || theme === "dark") root.setAttribute("data-theme", theme);
    else root.removeAttribute("data-theme");
  }
  var stored = null;
  try { stored = localStorage.getItem(KEY); } catch (e) {}
  apply(stored);

  document.addEventListener("DOMContentLoaded", function () {
    var btn = document.querySelector("[data-theme-toggle]");
    if (btn) {
      var update = function (t) {
        btn.setAttribute("data-current", t);
        var label = btn.getAttribute("data-label-" + t);
        if (label) { btn.setAttribute("aria-label", label); btn.setAttribute("title", label); }
      };
      update(stored || "system");
      btn.hidden = false;
      btn.addEventListener("click", function () {
        var cur = btn.getAttribute("data-current") || "system";
        var next = order[(order.indexOf(cur) + 1) % order.length];
        try { localStorage.setItem(KEY, next); } catch (e) {}
        apply(next);
        update(next);
      });
    }
    var menu = document.querySelector("[data-menu-toggle]");
    if (menu) {
      menu.addEventListener("click", function () {
        var open = document.body.classList.toggle("nav-open");
        menu.setAttribute("aria-expanded", open ? "true" : "false");
      });
    }
    document.querySelectorAll("[data-autosubmit]").forEach(function (el) {
      el.addEventListener("change", function () { if (el.form) el.form.submit(); });
    });
    // Pending exports: refresh only the list, without reloading the page or
    // moving the focus; announced through the live region of the list.
    var poll = document.querySelector("[data-poll]");
    if (poll && window.fetch && window.DOMParser) {
      var tries = 0;
      var tick = function () {
        if (++tries > 200) return;
        fetch(location.pathname, { credentials: "same-origin", headers: { "Accept": "text/html" } })
          .then(function (r) { return r.ok ? r.text() : Promise.reject(r.status); })
          .then(function (html) {
            var next = new DOMParser().parseFromString(html, "text/html").getElementById(poll.id);
            if (!next) return;
            poll.innerHTML = next.innerHTML;
            if (next.hasAttribute("data-poll")) setTimeout(tick, 3000);
            else poll.removeAttribute("data-poll");
          })
          .catch(function () { setTimeout(tick, 10000); });
      };
      setTimeout(tick, 3000);
    }
  });
})();
