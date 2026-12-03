(opts) => {
  const el = document.querySelector(`[${opts.attr}="${CSS.escape(opts.ref)}"]`);
  if (!el) return { found: false };
  if (el.scrollIntoView) el.scrollIntoView({ block: "center", inline: "center" });
  if (opts.focus && el.focus) el.focus();
  const r = el.getBoundingClientRect();
  const type = (el.getAttribute("type") || "").toLowerCase();
  const form = el.form || (el.closest ? el.closest("form") : null);
  return {
    found: true,
    x: r.left + r.width / 2,
    y: r.top + r.height / 2,
    tag: el.tagName.toLowerCase(),
    type,
    autocomplete: (el.getAttribute("autocomplete") || "").toLowerCase(),
    name: (el.getAttribute("name") || el.id || "").toLowerCase(),
    label: ((el.getAttribute("aria-label") || el.getAttribute("placeholder") || el.innerText || el.value || "") + "").replace(/\s+/g, " ").trim().slice(0, 200),
    submits: el.tagName === "BUTTON" ? (type === "" || type === "submit") && !!form : (type === "submit" || type === "image"),
    download: el.tagName === "A" && el.hasAttribute("download"),
    href: el.tagName === "A" ? el.href : "",
  };
}
