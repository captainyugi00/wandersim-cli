(opts) => {
  const attr = opts.attr;
  const interactiveTags = new Set(["A", "BUTTON", "INPUT", "SELECT", "TEXTAREA", "SUMMARY", "DETAILS", "OPTION", "LABEL"]);
  const interactiveRoles = new Set(["button", "link", "checkbox", "radio", "tab", "menuitem", "option", "switch", "textbox", "combobox", "searchbox", "slider"]);
  const skipTags = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "SVG", "HEAD", "META", "LINK"]);
  const headings = { H1: 1, H2: 2, H3: 3, H4: 4, H5: 5, H6: 6 };
  let next = Number(document.documentElement.getAttribute(attr + "-next") || "1");
  const lines = [];
  let truncated = false;

  const clean = (s, n) => {
    s = (s || "").replace(/\s+/g, " ").trim();
    return s.length > n ? s.slice(0, n) + "…" : s;
  };
  const hidden = (el) => {
    if (el.hidden || el.getAttribute("aria-hidden") === "true") return true;
    const st = window.getComputedStyle ? getComputedStyle(el) : null;
    return !!st && (st.display === "none" || st.visibility === "hidden");
  };
  const interactive = (el) =>
    interactiveTags.has(el.tagName) || interactiveRoles.has(el.getAttribute("role") || "") ||
    el.hasAttribute("onclick") || el.getAttribute("contenteditable") === "true";
  const role = (el) => {
    const r = el.getAttribute("role");
    if (r) return r;
    switch (el.tagName) {
      case "A": return "link";
      case "BUTTON": case "SUMMARY": return "button";
      case "SELECT": return "combobox";
      case "TEXTAREA": return "textbox";
      case "INPUT": {
        const t = (el.getAttribute("type") || "text").toLowerCase();
        if (["button", "submit", "reset", "image"].includes(t)) return "button";
        if (["checkbox", "radio", "range"].includes(t)) return t === "range" ? "slider" : t;
        return "textbox";
      }
      default: return el.tagName.toLowerCase();
    }
  };
  const name = (el) =>
    clean(el.getAttribute("aria-label") || el.getAttribute("alt") || el.getAttribute("title") ||
      el.getAttribute("placeholder") || el.innerText || el.value || el.getAttribute("name") || "", opts.maxText);
  const ref = (el) => {
    let r = el.getAttribute(attr);
    if (!r) {
      r = String(next++);
      el.setAttribute(attr, r);
    }
    return r;
  };
  const emit = (depth, s) => {
    if (lines.length >= opts.maxNodes) {
      truncated = true;
      return false;
    }
    lines.push("  ".repeat(Math.min(depth, opts.maxDepth)) + s);
    return true;
  };
  const walk = (el, depth) => {
    if (truncated || skipTags.has(el.tagName) || hidden(el)) return;
    if (interactive(el)) {
      let s = `[${ref(el)}] ${role(el)} "${name(el)}"`;
      if (el.tagName === "A" && el.getAttribute("href")) s += ` -> ${clean(el.getAttribute("href"), opts.maxText)}`;
      if (el.tagName === "INPUT") {
        const t = (el.getAttribute("type") || "text").toLowerCase();
        s += ` type=${t}`;
        if (t === "checkbox" || t === "radio") s += el.checked ? " checked" : "";
        else if (t !== "password" && el.value) s += ` value="${clean(el.value, opts.maxText)}"`;
      }
      if (el.disabled) s += " disabled";
      emit(depth, s);
      if (el.tagName !== "SELECT" && el.tagName !== "DETAILS") return;
    } else if (headings[el.tagName]) {
      emit(depth, `heading${headings[el.tagName]} "${name(el)}"`);
      return;
    } else if (opts.filter === "all") {
      for (const n of el.childNodes) {
        if (n.nodeType === 3) {
          const t = clean(n.textContent, opts.maxText);
          if (t && !emit(depth, t)) return;
        }
      }
    }
    for (const c of el.children) walk(c, depth + 1);
  };
  walk(document.body || document.documentElement, 0);
  document.documentElement.setAttribute(attr + "-next", String(next));
  return { url: location.href, title: document.title, lines, truncated };
}
