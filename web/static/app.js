/* BANKSAL console — progressive enhancement only.
   Every flow works without this file: forms POST/GET and pages render fully
   server-side. This adds dialogs, toasts, copy, reveal, and dirty state. */
(function () {
  "use strict";

  /* Penanda untuk CSS: kontrol yang hanya bermakna dengan skrip (mis. intip
     kata sandi) disembunyikan selama kelas ini belum ada. */
  document.documentElement.classList.add("has-js");

  var toastStack = document.getElementById("toast-stack");
  var toastTpl = document.getElementById("tpl-toast");

  function toast(text, kind) {
    if (!toastStack || !text) return;
    var node;
    if (toastTpl && toastTpl.content && toastTpl.content.firstElementChild) {
      node = toastTpl.content.firstElementChild.cloneNode(true);
    } else {
      node = document.createElement("div");
      node.className = "toast";
      node.appendChild(document.createElement("span"));
    }
    node.classList.add("toast--" + (kind || "success"));
    var slot = node.querySelector("[data-slot='text']") || node.lastElementChild;
    if (slot) slot.textContent = text;
    toastStack.appendChild(node);
    setTimeout(function () {
      node.remove();
    }, 4200);
  }

  function openDialog(dlg) {
    if (!dlg) return;
    if (dlg.matches && dlg.matches(":modal")) return;
    if (typeof dlg.showModal === "function") {
      if (dlg.open) dlg.removeAttribute("open");
      dlg.showModal();
      return;
    }
    dlg.setAttribute("open", "");
  }

  function closeDialog(dlg) {
    if (!dlg) return;
    if (typeof dlg.close === "function" && dlg.open) {
      dlg.close();
    } else {
      dlg.removeAttribute("open");
    }
  }

  /* server-rendered dialogs (?dialog=...) open on load */
  document.addEventListener("DOMContentLoaded", function () {
    document.querySelectorAll("dialog[open]").forEach(openDialog);
  });

  /* htmx swapped a dialog into the page */
  document.body.addEventListener("htmx:afterSwap", function (evt) {
    var target = evt.target;
    if (!target || !target.querySelectorAll) return;
    target.querySelectorAll("dialog.modal").forEach(openDialog);
  });

  document.addEventListener("click", function (evt) {
    var open = evt.target.closest("[data-dialog-open]");
    if (open) {
      evt.preventDefault();
      openDialog(document.querySelector(open.getAttribute("data-dialog-open")));
      return;
    }

    var closer = evt.target.closest("[data-close]");
    if (closer && closer.tagName !== "A") {
      evt.preventDefault();
      closeDialog(closer.closest("dialog"));
      return;
    }

    var copy = evt.target.closest("[data-copy]");
    if (copy) {
      evt.preventDefault();
      writeClipboard(copy.getAttribute("data-copy"), copy);
      return;
    }

    var reveal = evt.target.closest("[data-reveal]");
    if (reveal) {
      evt.preventDefault();
      toggleReveal(reveal);
      return;
    }

    var pill = evt.target.closest("[data-status-pill]");
    if (pill) {
      evt.preventDefault();
      setStatus(pill);
      return;
    }

    var sw = evt.target.closest("[data-switch]");
    if (sw) {
      evt.preventDefault();
      toggleSwitch(sw);
    }
  });

  /* click on the backdrop closes the dialog */
  document.addEventListener("click", function (evt) {
    if (evt.target && evt.target.tagName === "DIALOG" && evt.target.open) {
      var box = evt.target.getBoundingClientRect();
      var outside =
        evt.clientX < box.left ||
        evt.clientX > box.right ||
        evt.clientY < box.top ||
        evt.clientY > box.bottom;
      if (outside) closeDialog(evt.target);
    }
  });

  /* destructive forms ask for confirmation through the dialog */
  document.addEventListener(
    "submit",
    function (evt) {
      var form = evt.target;
      var selector = form.getAttribute && form.getAttribute("data-confirm");
      if (!selector) return;
      var dlg = document.querySelector(selector);
      if (!dlg) return;
      evt.preventDefault();
      fillConfirm(dlg, form);
      openDialog(dlg);
    },
    true
  );

  function fillConfirm(dlg, form) {
    var keyInput = form.querySelector("[name='key']");
    var name = dlg.querySelector("[data-cabut-name]");
    var key = dlg.querySelector("[data-cabut-key]");
    var value = keyInput ? keyInput.value.trim() : "";
    if (name) {
      var typed = form.querySelector("[name='nama']");
      var label = typed && typed.value.trim();
      if (label) {
        name.textContent = label;
        name.hidden = false;
      } else {
        name.hidden = true;
      }
    }
    if (key) key.textContent = maskKey(value);
  }

  function maskKey(value) {
    if (!value) return "";
    var prefix = "bd_live_";
    var body = value.indexOf(prefix) === 0 ? value.slice(prefix.length) : value;
    if (body.length <= 14) return value;
    return prefix + body.slice(0, 12) + "…";
  }

  function toggleReveal(btn) {
    var input = document.querySelector(btn.getAttribute("data-reveal"));
    if (!input) return;
    var revealed = input.type === "text";
    input.type = revealed ? "password" : "text";
    btn.setAttribute("aria-pressed", String(!revealed));
    var show = btn.getAttribute("data-label-show") || "Tampilkan Password Key";
    var hide = btn.getAttribute("data-label-hide") || "Sembunyikan Password Key";
    btn.setAttribute("aria-label", revealed ? show : hide);
  }

  function setStatus(pill) {
    var group = pill.closest(".segmented");
    if (!group) return;
    group.querySelectorAll("[data-status-pill]").forEach(function (item) {
      item.setAttribute("aria-checked", item === pill ? "true" : "false");
    });
    var form = group.closest("form");
    var hidden = form && form.querySelector("[data-status-input]");
    if (hidden) hidden.value = pill.getAttribute("data-status-pill");
  }

  function toggleSwitch(sw) {
    var on = sw.getAttribute("aria-checked") !== "true";
    sw.setAttribute("aria-checked", String(on));
    var row = sw.closest("[data-unlimited-row]");
    if (!row) return;
    row.setAttribute("data-on", String(on));
    var input = row.querySelector("[data-unlimited-input]");
    if (input) input.value = on ? "1" : "0";
    var note = row.querySelector("[data-unlimited-note]");
    if (note) {
      note.textContent = on ? note.getAttribute("data-on") : note.getAttribute("data-off");
    }
    row.querySelectorAll("input[type='number']").forEach(function (field) {
      field.readOnly = on;
    });
  }

  /* "belum tersimpan" feedback on the settings form */
  document.addEventListener("DOMContentLoaded", function () {
    document.querySelectorAll("[data-dirty-form]").forEach(function (form) {
      var banner = document.getElementById("settings-dirty");
      if (!banner) return;
      form.addEventListener("input", function () {
        if (form.dataset.dirty === "1") return;
        form.dataset.dirty = "1";
        banner.hidden = false;
      });
      form.addEventListener("submit", function () {
        banner.hidden = true;
      });
    });
  });

  function writeClipboard(value, origin) {
    if (!value) return;
    var done = function () {
      toast("API key disalin", "success");
      if (origin) origin.setAttribute("aria-label", "API key tersalin");
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(value).then(done, function () {
        legacyCopy(value, done);
      });
      return;
    }
    legacyCopy(value, done);
  }

  /* "Pilih semua" pada tabel penjelajah storage: satu checkbox induk
     menyalakan semua checkbox baris di form yang sama. Tanpa JS, tombol
     "Indeks semua yang belum" tetap bekerja karena server yang memperluas. */
  var checkAll = document.querySelector("[data-check-all]");
  if (checkAll) {
    checkAll.addEventListener("change", function () {
      var form = checkAll.closest("form");
      if (!form) return;
      form.querySelectorAll('input[name="key"]').forEach(function (box) {
        box.checked = checkAll.checked;
      });
    });
  }

  function legacyCopy(value, done) {
    var area = document.createElement("textarea");
    area.value = value;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    try {
      document.execCommand("copy");
      done();
    } catch (err) {
      toast("Gagal menyalin. Salin manual.", "error");
    }
    area.remove();
  }
})();