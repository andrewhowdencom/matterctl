const list = document.querySelector("#instances");
const notice = document.querySelector("#automations-error");
const counts = document.querySelector("#counts");
let changing = false;
let revision = 0;
let previous = "";

function el(tag, className, text) {
  const node = document.createElement(tag);
  node.className = className;
  if (text) node.textContent = text;
  return node;
}

async function request(path, options = {}) {
  const response = await fetch("/api/v1/automations" + path, { cache: "no-store", ...options });
  const result = await response.json();
  if (!response.ok) throw new Error(result.error || "Request failed");
  return result;
}

function bindings(title, items) {
  const group = el("div", "binding-group");
  group.append(el("h3", "eyebrow", title));
  for (const b of items) {
    const row = el("div", "binding");
    const label = b.label || (b.device === b.node_id ? "Node " + b.node_id : b.device);
    const linked = b.node_id && b.error !== "Node missing";
    const device = el(linked ? "a" : "strong", "", label);
    if (linked) device.href = "/?device=" + encodeURIComponent(b.node_id);
    const role = b.role === "targets" ? "" : b.role.replaceAll("_", " ") + " · ";
    const node = b.label && b.node_id ? "node " + b.node_id + " · " : "";
    const endpoint = role + node + "endpoint " + b.endpoint;
    row.append(device, el("small", "", endpoint));
    if (b.error) row.append(el("span", "binding-error", b.error));
    group.append(row);
  }
  return group;
}

function card(item) {
  const article = el("article", "instance");
  article.id = "instance-" + item.id;
  const heading = el("header", "");
  heading.append(el("h2", "", item.name), el("span", "health " + item.status, item.status));
  article.append(heading);
  if (item.error) article.append(el("p", "binding-error", item.error));
  if (item.bindings?.length) {
    const flow = el("div", "flow");
    flow.append(bindings("Triggers", item.bindings.filter(b => b.source)));
    const targets = item.bindings.filter(b => !b.source);
    if (targets.length) flow.append(el("span", "flow-arrow", "→"), bindings("Targets", targets));
    article.append(flow);
  }
  if (!item.id) return article;
  const footer = el("footer", "");
  const history = el("a", "text-button", "History");
  history.href = "/history?file=" + encodeURIComponent(item.id);
  const pause = el("button", "text-button", item.paused ? "Resume" : "Pause");
  pause.setAttribute("aria-label", pause.textContent + " " + item.name);
  pause.addEventListener("click", () => update(item));
  const meta = el("small", "", [item.type, item.id, item.revision].join(" · "));
  footer.append(meta, history, pause);
  article.append(footer);
  return article;
}

function render(items) {
  const fingerprint = JSON.stringify(items);
  if (fingerprint === previous) return;
  const focused = document.activeElement;
  const active = focused?.closest("article");
  const position = active ? [...active.querySelectorAll("a, button")].indexOf(focused) : -1;
  const issues = items.filter(item => ["degraded", "failed"].includes(item.status)).length;
  counts.textContent = `${items.length} configured · ${issues} ${issues === 1 ? "needs" : "need"} attention`;
  list.replaceChildren(...items.map(card));
  if (!items.length) list.append(el("p", "notice", "No instances configured. Add automations to config.yaml."));
  if (active) document.getElementById(active.id)?.querySelectorAll("a, button")[position]?.focus({ preventScroll: true });
  if (!previous && location.hash) document.getElementById(location.hash.slice(1))?.scrollIntoView();
  previous = fingerprint;
}

async function update(item) {
  if (changing) return;
  const version = ++revision;
  changing = Boolean(item);
  try {
    if (item) {
      await request("/" + encodeURIComponent(item.id) + "/pause", {
        method: "PUT", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ paused: !item.paused }),
      });
    }
    const items = await request("");
    if (version !== revision) return;
    render(items);
    notice.hidden = true;
  } catch (error) {
    if (version !== revision) return;
    notice.textContent = (item ? "Could not confirm the change. " : "Automation status may be out of date. ") + error.message;
    notice.hidden = false;
  } finally {
    if (version === revision) changing = false;
  }
}

await update();
setInterval(() => update(), 5000);
