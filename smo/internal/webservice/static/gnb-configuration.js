(() => {
  "use strict";
  for (const component of document.querySelectorAll("[data-configuration-fields]")) {
    const toolbar = component.querySelector("[data-config-toolbar]");
    if (!toolbar) continue;
    const input = toolbar.querySelector("[data-config-filter]");
    const visible = toolbar.querySelector("[data-config-visible]");
    const groupsRoot = component.querySelector("[data-config-groups]");
    const empty = groupsRoot.querySelector("[data-config-empty]");
    const groups = [...groupsRoot.querySelectorAll(".config-group")];

    const apply = () => {
      const query = input.value.trim().toLowerCase();
      let total = 0;
      for (const group of groups) {
        let groupCount = 0;
        for (const row of group.querySelectorAll("[data-config-row]")) {
          const match = !query || row.dataset.search.includes(query);
          row.classList.toggle("d-none", !match);
          if (match) groupCount++;
        }
        group.classList.toggle("d-none", groupCount === 0);
        group.querySelector("[data-group-count]").textContent = String(groupCount);
        if (query && groupCount > 0) group.open = true;
        total += groupCount;
      }
      visible.textContent = String(total);
      empty.classList.toggle("d-none", total !== 0);
    };
    input.addEventListener("input", apply);
    toolbar.querySelector("[data-config-expand]").addEventListener("click", () => groups.forEach((group) => { if (!group.classList.contains("d-none")) group.open = true; }));
    toolbar.querySelector("[data-config-collapse]").addEventListener("click", () => groups.forEach((group) => { group.open = false; }));
  }
})();
