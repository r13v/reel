(() => {
  const copyText = async (text) => {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return;
    }
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    document.execCommand("copy");
    ta.remove();
  };

  document.querySelectorAll("[data-copy-target]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const target = document.getElementById(btn.dataset.copyTarget);
      if (!target) return;
      const raw = target.textContent.trim();
      try {
        await copyText(raw);
        const orig = btn.textContent;
        btn.textContent = "Copied";
        btn.classList.add("copied");
        window.setTimeout(() => {
          btn.textContent = orig;
          btn.classList.remove("copied");
        }, 1600);
      } catch {
        btn.textContent = "Copy failed";
      }
    });
  });

  const tabButtons = Array.from(document.querySelectorAll('[role="tab"]'));
  const tabPanels = Array.from(document.querySelectorAll('[role="tabpanel"]'));

  const activateTab = (selected) => {
    tabButtons.forEach((btn) => {
      const active = btn === selected;
      btn.setAttribute("aria-selected", active ? "true" : "false");
      btn.tabIndex = active ? 0 : -1;
    });
    const panelId = selected.getAttribute("aria-controls");
    tabPanels.forEach((panel) => {
      panel.hidden = panel.id !== panelId;
    });
  };

  tabButtons.forEach((btn) => {
    btn.addEventListener("click", () => activateTab(btn));
    btn.addEventListener("keydown", (ev) => {
      const idx = tabButtons.indexOf(btn);
      if (ev.key === "ArrowRight") {
        const next = tabButtons[(idx + 1) % tabButtons.length];
        activateTab(next);
        next.focus();
      } else if (ev.key === "ArrowLeft") {
        const prev = tabButtons[(idx - 1 + tabButtons.length) % tabButtons.length];
        activateTab(prev);
        prev.focus();
      }
    });
  });
})();
