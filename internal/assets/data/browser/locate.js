(opts) => {
  let el = null;
  if (opts.ref) {
    el = document.querySelector(`[${opts.attr}="${CSS.escape(opts.ref)}"]`);
  } else if (opts.point) {
    el = document.elementFromPoint(opts.point.x, opts.point.y);
    if (el && el.closest) el = el.closest("a,button,input,select,textarea,label,[role=button],[role=link]") || el;
  } else {
    el = document.activeElement;
    if (el === document.body || el === document.documentElement) el = null;
  }
  if (!el) return { found: false };
  if (opts.ref && el.scrollIntoView) el.scrollIntoView({ block: "center", inline: "center" });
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
    in_form: !!form,
    download: el.tagName === "A" && el.hasAttribute("download"),
    href: el.tagName === "A" ? el.href : "",
  };
}
