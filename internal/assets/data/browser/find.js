(opts) => {
  const attr = opts.attr;
  let next = Number(document.documentElement.getAttribute(attr + "-next") || "1");
  const q = opts.query.toLowerCase();
  const clean = (s) => (s || "").replace(/\s+/g, " ").trim();
  const label = (el) =>
    clean(el.getAttribute("aria-label") || el.getAttribute("alt") || el.getAttribute("title") ||
      el.getAttribute("placeholder") || el.innerText || el.value || el.getAttribute("name") || "");
  let candidates = [];
  try {
    candidates = Array.from(document.querySelectorAll(opts.query));
  } catch (e) {
    // Not a CSS selector: match by visible text and labels instead.
  }
  if (candidates.length === 0) {
    candidates = Array.from(document.querySelectorAll("a, button, input, select, textarea, summary, label, [role], [onclick], h1, h2, h3, h4, h5, h6, [aria-label], [placeholder], [title]"))
      .filter((el) => label(el).toLowerCase().includes(q));
  }
  const out = [];
  for (const el of candidates) {
    if (out.length >= opts.max) break;
    let r = el.getAttribute(attr);
    if (!r) {
      r = String(next++);
      el.setAttribute(attr, r);
    }
    const name = label(el);
    out.push(`[${r}] ${el.tagName.toLowerCase()} "${name.length > opts.maxText ? name.slice(0, opts.maxText) + "…" : name}"`);
  }
  document.documentElement.setAttribute(attr + "-next", String(next));
  return { matches: out, total: candidates.length };
}
