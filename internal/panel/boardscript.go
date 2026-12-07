package panel

// boardJS makes the Cards board live: it fetches the board again when the
// server says it changed (server-sent events), every minute (sessions go
// quiet without an event), and lets people who may move cards drag them.
// The board works without it: each card's page has move buttons.
const boardJS = `(() => {
  "use strict";
  // A select that submits its form when it changes (no inline handlers:
  // the panel's CSP forbids them).
  for (const el of document.querySelectorAll("select[data-autosubmit]")) {
    el.addEventListener("change", () => el.form && el.form.submit());
  }
  const board = document.querySelector("[data-board]");
  if (!board) return;
  const org = board.dataset.org, project = board.dataset.project, csrf = board.dataset.csrf;
  const canWrite = board.dataset.write === "1";
  let dragging = null, stale = false, timer = null;

  async function reload() {
    if (dragging) { stale = true; return; }
    const url = new URL(location.href);
    url.searchParams.set("project", project);
    url.searchParams.set("fragment", "board");
    try {
      const res = await fetch(url, { credentials: "same-origin", headers: { Accept: "text/html" } });
      if (res.ok && !dragging) { board.innerHTML = await res.text(); wire(); }
    } catch (_) { /* the next change or tick tries again */ }
  }
  function soon() { clearTimeout(timer); timer = setTimeout(reload, 250); }

  // below is the card the pointer is above, in a column: the drop goes before it.
  function below(list, y) {
    let best = null, gap = Infinity;
    for (const c of list.querySelectorAll(".kcard:not(.dragging)")) {
      const r = c.getBoundingClientRect(), d = y - (r.top + r.height / 2);
      if (d < 0 && -d < gap) { gap = -d; best = c; }
    }
    return best;
  }

  function wire() {
    if (!canWrite) return;
    for (const card of board.querySelectorAll(".kcard")) {
      card.draggable = true;
      card.addEventListener("dragstart", e => {
        dragging = card;
        card.classList.add("dragging");
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", card.dataset.ref);
      });
      card.addEventListener("dragend", () => {
        card.classList.remove("dragging");
        dragging = null;
        for (const c of board.querySelectorAll(".column.over")) c.classList.remove("over");
        if (stale) { stale = false; soon(); }
      });
    }
    for (const col of board.querySelectorAll(".column")) {
      const list = col.querySelector(".cards");
      col.addEventListener("dragover", e => {
        if (!dragging) return;
        e.preventDefault();
        col.classList.add("over");
        list.insertBefore(dragging, below(list, e.clientY));
      });
      col.addEventListener("dragleave", e => { if (!col.contains(e.relatedTarget)) col.classList.remove("over"); });
      col.addEventListener("drop", async e => {
        if (!dragging) return;
        e.preventDefault();
        const card = dragging, next = card.nextElementSibling;
        const body = new URLSearchParams({ csrf, action: "move", ajax: "1", column: col.dataset.column,
          before: next && next.classList.contains("kcard") ? next.dataset.ref : "" });
        try {
          const res = await fetch("/panel/o/" + encodeURIComponent(org) + "/cards/" + encodeURIComponent(card.dataset.ref),
            { method: "POST", body, credentials: "same-origin" });
          if (!res.ok) alert((await res.text()) || "The card did not move.");
        } finally { soon(); }
      });
    }
  }

  wire();
  if (window.EventSource) {
    const es = new EventSource("/panel/o/" + encodeURIComponent(org) + "/cards/live?project=" + encodeURIComponent(project));
    es.addEventListener("change", soon);
  }
  setInterval(soon, 60000);
})();
`
