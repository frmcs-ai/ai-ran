(() => {
  "use strict";

  const navigation = document.querySelector("[data-workspace-tabs]");
  const panels = Array.from(document.querySelectorAll("[data-workspace-panel]"));
  if (!navigation || panels.length === 0) return;

  const links = Array.from(navigation.querySelectorAll("[data-workspace-tab]"));
  const panelNames = new Set(panels.map((panel) => panel.dataset.workspacePanel));
  const fallback = panelNames.has(navigation.dataset.defaultTab)
    ? navigation.dataset.defaultTab
    : panels[0].dataset.workspacePanel;
  const hashTabs = new Map();
  for (const link of links) {
    const hash = new URL(link.href, window.location.href).hash;
    if (hash) hashTabs.set(hash, link.dataset.workspaceTab);
  }

  const select = (name) => {
    const selected = panelNames.has(name) ? name : fallback;
    for (const panel of panels) panel.hidden = panel.dataset.workspacePanel !== selected;
    for (const link of links) {
      const active = link.dataset.workspaceTab === selected;
      link.classList.toggle("active", active);
      link.setAttribute("aria-selected", String(active));
      if (active) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
    }
  };

  for (const link of links) {
    link.addEventListener("click", (event) => {
      event.preventDefault();
      const hash = new URL(link.href, window.location.href).hash;
      window.history.pushState(null, "", hash);
      select(link.dataset.workspaceTab);
    });
  }

  const selectFromLocation = () => select(hashTabs.get(window.location.hash));
  window.addEventListener("hashchange", selectFromLocation);
  window.addEventListener("popstate", selectFromLocation);
  select(hashTabs.get(window.location.hash) || fallback);
})();
