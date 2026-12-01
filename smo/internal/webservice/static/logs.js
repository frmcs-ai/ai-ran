/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
(() => {
  const form = document.getElementById("logs-auto-filters");
  if (!form) return;

  let timer;
  const apply = (delay = 0) => {
    window.clearTimeout(timer);
    timer = window.setTimeout(() => form.requestSubmit(), delay);
  };

  form.addEventListener("change", () => apply());
  form.addEventListener("input", (event) => {
    if (event.target.matches("input[type='text'], input:not([type])")) apply(350);
  });
})();

// Server-rendered timestamps are UTC; show them in the viewer's local
// machine time, keeping the UTC instant as the cell title. The script is
// loaded ahead of the table, so the pass waits for the document.
(() => {
  const pad = (n, w = 2) => String(n).padStart(w, "0");
  const localize = () => {
    document.querySelectorAll("[data-at]").forEach((cell) => {
      const d = new Date(cell.dataset.at);
      if (Number.isNaN(d.getTime())) return;
      cell.textContent = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
    });
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", localize);
  else localize();
})();
