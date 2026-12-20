import { deviceName, endpointName, orderedDevices, semanticTagName } from "./app.mjs";

const editor = globalThis.document?.querySelector("#binding-editor");
const list = globalThis.document?.querySelector("#instances");
const notice = globalThis.document?.querySelector("#automations-error");
const counts = globalThis.document?.querySelector("#counts");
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
    if (!b.device) {
      row.append(el("strong", "", b.role.replaceAll("_", " ")), el("span", "binding-error", "Unbound"));
      group.append(row);
      continue;
    }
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
  article.tabIndex = -1;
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
  if (item.bindings?.length) {
    const edit = el("button", "text-button", "Edit bindings");
    edit.setAttribute("aria-label", "Edit bindings for " + item.name);
    edit.addEventListener("click", () => editBindings(item));
    footer.append(edit);
  }
  article.append(footer);
  return article;
}

function render(items) {
  const fingerprint = JSON.stringify(items);
  if (fingerprint === previous) return;
  const focused = document.activeElement;
  const active = focused?.closest("article");
  const position = active ? [...active.querySelectorAll("a, button")].indexOf(focused) : -1;
  const footerButton = focused?.closest("footer") ? focused.getAttribute("aria-label") : null;
  const issues = items.filter(item => ["degraded", "failed"].includes(item.status)).length;
  counts.textContent = `${items.length} configured · ${issues} ${issues === 1 ? "needs" : "need"} attention`;
  list.replaceChildren(...items.map(card));
  if (!items.length) list.append(el("p", "notice", "No automations yet. Add one to connect a trigger to your devices."));
  if (active) {
    const controls = [...(document.getElementById(active.id)?.querySelectorAll("a, button") || [])];
    const target = footerButton ? controls.find(b => b.getAttribute("aria-label") === footerButton) || controls[position] : controls[position];
    (target || controls.at(-1))?.focus({ preventScroll: true });
  }
  if (!previous && location.hash) document.getElementById(location.hash.slice(1))?.scrollIntoView();
  previous = fingerprint;
}

async function update(item) {
  if (changing || editor.open) return;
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

function supports(endpoint, capability) {
  if (capability === "switch" || capability === "occupancy") {
    return endpoint.server_clusters?.some(c => c.id === (capability === "switch" ? 59 : 1030));
  }
  return endpoint.capabilities?.includes(capability);
}

const capabilityNames = {
  switch: "switch events", occupancy: "occupancy sensing",
  "power.on": "power on", "power.off": "power off", "power.toggle": "power toggle",
  "brightness.set": "brightness", "color.temperature": "colour temperature",
  "color.hue_saturation": "hue and saturation",
};

function bindingKey(b) {
  return b.node_id || "saved:" + b.device;
}

function endpointText(ep) {
  const title = endpointName(ep);
  if (title === "Endpoint " + ep.id) return title;
  const label = title.replace(/ · [0-9]+$/, "");
  const action = ep.tags?.find(tag => tag.namespace === 67 && (tag.tag === 0 || tag.tag === 1));
  const hint = action && semanticTagName(action);
  return ep.id + " · " + label + (hint && hint !== label ? " (" + hint + ")" : "");
}

// Keep saved selectors even if a node disappeared or no longer supports the role.
// New assignments always use node IDs, including when names are duplicated.
export function deviceChoices(bindings, devices) {
  const required = bindings[0].capabilities;
  const choices = new Map();
  const excluded = [];
  for (const device of orderedDevices(devices)) {
    const key = device.node_id;
    const name = deviceName(device);
    const node = name === "Node " + key ? "" : " · node " + key;
    const text = name + node;
    const endpoints = [];
    const candidates = (device.endpoints || []).filter(ep => ep.id);
    for (const ep of candidates) {
      if (!required.every(c => supports(ep, c))) continue;
      endpoints.push({ id: ep.id, text: endpointText(ep), value: { device: key, endpoint: ep.id } });
    }
    if (endpoints.length) {
      choices.set(key, { text, endpoints, offline: !device.available });
    } else {
      const missing = required.filter(c => !candidates.some(ep => supports(ep, c)));
      const reason = !candidates.length ? "No application endpoints" : missing.length
        ? "Missing " + missing.map(c => capabilityNames[c] || c).join(", ")
        : "No single endpoint supports all required capabilities";
      excluded.push({ text, reason });
    }
  }
  for (const b of bindings) {
    if (!b.device) continue;
    const key = bindingKey(b);
    if (!choices.has(key)) {
      const name = b.label || (b.node_id === b.device ? "Node " + b.device : b.device);
      const node = b.node_id && name !== "Node " + b.node_id ? " · node " + b.node_id : "";
      choices.set(key, { text: name + node, endpoints: [] });
    }
    const group = choices.get(key);
    let ep = group.endpoints.find(ep => ep.id === b.endpoint);
    if (!ep) {
      ep = { id: b.endpoint, text: "Endpoint " + b.endpoint };
      group.endpoints.push(ep);
    }
    ep.value = { device: b.device, endpoint: b.endpoint };
    ep.error = b.error;
  }
  return { choices, excluded };
}

function roleField(bindings, devices, onChange) {
  const b = bindings[0];
  const name = b.role.replaceAll("_", " ");
  const field = el("fieldset", "role");
  const kind = b.source ? "Trigger" : "Target";
  const title = [kind.toLowerCase(), kind.toLowerCase() + "s"].includes(name) ? name : kind + " · " + name;
  field.append(el("legend", "", title));
  const { choices, excluded } = deviceChoices(bindings, devices);
  const rows = el("div", "role-options");
  const add = el("button", "text-button", "Add " + kind.toLowerCase());
  add.type = "button";
  const warning = el("p", "binding-error", "This role will be unbound.");
  const saved = bindings.filter(b => b.device);
  const initial = JSON.stringify(saved.map(({ device, endpoint }) => ({ device, endpoint })));
  const controls = [];

  function refresh() {
    const selected = new Set(controls.map(row => row.selection()).filter(Boolean));
    const used = ep => selected.has(ep);
    for (const { device, endpoint, remove, detail, selection } of controls) {
      const group = choices.get(device.value);
      const current = selection();
      for (const option of device.options) {
        if (option.value) option.disabled = !option.selected && choices.get(option.value).endpoints.every(used);
      }
      group?.endpoints.forEach((ep, i) => {
        endpoint.options[i + 1].disabled = current !== ep && used(ep);
      });
      remove.hidden = controls.length === 1;
      remove.setAttribute("aria-label", "Remove " + (group?.text || kind.toLowerCase()) + (current ? ", " + current.text : ""));
      const issue = current?.error || (group?.offline ? "Offline" : "");
      detail.textContent = issue === "Offline" ? group.text + " is offline. You can save it now and use it once it reconnects." : issue;
      detail.hidden = !detail.textContent;
    }
    add.disabled = selected.size < controls.length || [...choices.values()].every(group => group.endpoints.every(used));
    const values = [...selected].map(ep => ep.value);
    const changed = JSON.stringify(values) !== initial;
    warning.hidden = !changed || controls.some(row => row.device.value);
    onChange(b.role, changed ? values : undefined);
  }

  function appendRow(binding) {
    const row = el("div", "binding-row");
    function select(label) {
      const wrapper = el("label", "", label);
      const control = el("select", "");
      wrapper.append(control);
      row.append(wrapper);
      return control;
    }
    const device = select("Device");
    const endpoint = select("Endpoint");
    const remove = el("button", "text-button", "Remove");
    remove.type = "button";
    const detail = el("p", "field-help");
    detail.setAttribute("role", "status");
    row.append(remove, detail);
    rows.append(row);
    device.add(new Option("Unbound", ""));
    for (const [key, group] of choices) {
      device.add(new Option((group.offline ? "Offline · " : "") + group.text, key));
    }
    if (binding) device.value = bindingKey(binding);
    function populate(id) {
      const endpoints = choices.get(device.value)?.endpoints || [];
      endpoint.disabled = !device.value;
      endpoint.required = Boolean(device.value);
      endpoint.replaceChildren(new Option(device.value ? "Choose endpoint" : "Choose a device first", ""));
      for (const ep of endpoints) endpoint.add(new Option(ep.text, String(ep.id)));
      const free = endpoints.filter(ep => !controls.some(other => other.device !== device && other.selection() === ep));
      if (id || free.length === 1) endpoint.value = String(id || free[0].id);
    }
    // The first option is the placeholder. The others follow inventory order.
    const selection = () => choices.get(device.value)?.endpoints[endpoint.selectedIndex - 1];
    const control = { device, endpoint, remove, detail, selection };
    controls.push(control);
    populate(binding?.endpoint);
    device.onchange = () => { populate(); refresh(); };
    endpoint.onchange = refresh;
    remove.onclick = () => {
      const index = controls.indexOf(control);
      controls.splice(index, 1);
      row.remove();
      refresh();
      (controls[index] || controls.at(-1)).device.focus();
    };
    return device;
  }

  field.append(rows);
  if (saved.length) saved.forEach(appendRow);
  else appendRow();
  if (b.many) {
    field.append(add);
    add.onclick = () => {
      const next = appendRow();
      refresh();
      next.focus();
    };
  }
  field.append(warning);
  if (!choices.size) field.append(el("p", "field-help", "No compatible endpoints available."));
  if (excluded.length) {
    const details = el("details", "incompatible");
    details.append(el("summary", "", "Incompatible devices (" + excluded.length + ")"));
    for (const { text, reason } of excluded) {
      const entry = el("p", "field-help");
      entry.append(el("strong", "", text), " · " + reason);
      details.append(entry);
    }
    field.append(details);
  }
  refresh();
  return field;
}

export function automationID(name) {
  return name.normalize("NFKD").replace(/\p{M}/gu, "").toLowerCase()
    .replace(/[^a-z0-9]+/g, "-").slice(0, 96).replace(/^-|-$/g, "");
}

export function parameterValue(raw) {
  const text = raw.trim();
  try {
    const value = JSON.parse(text);
    if (typeof value === "boolean" || typeof value === "string" || Number.isFinite(value)) return value;
  } catch {
    // Unquoted strings such as "warmest" are valid Starlark parameters.
  }
  return text;
}

function parameterField(type, key) {
  const label = el("label", "", key.replaceAll("_", " "));
  let control;
  if (type === "button-power" && key === "power") {
    control = el("select", "");
    control.add(new Option("On", "on"));
    control.add(new Option("Off", "off"));
  } else {
    control = el("input", "");
  }
  control.required = true;
  control.dataset.key = key;
  label.append(control);
  return label;
}

function postDraft(path, draft, signal) {
  return request(path, {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify(draft), signal,
  });
}

export function creationTypes(types) {
  // Keep the old single-hold definition available for saved instances.
  return types.filter(type => type !== "bilresa-two-button-lights" || !types.includes("bilresa-two-button"))
    .map(type => ({ type, label: type === "bilresa-two-button" ? "BILRESA two-button lights" : type.replaceAll("-", " ") }));
}

function setupDetails(form, signal) {
  const name = form.querySelector("#automation-name");
  const id = form.querySelector("#automation-id");
  const type = form.querySelector("#automation-type");
  const params = form.querySelector("#parameters");
  const save = form.querySelector(".primary-button");
  const error = form.querySelector("[role=alert]");
  let manualID = false;
  id.oninput = () => { manualID = Boolean(id.value); };
  name.oninput = () => {
    name.setCustomValidity(name.value.trim() ? "" : "Enter an automation name.");
    if (!manualID) id.value = automationID(name.value);
  };
  name.setCustomValidity("");
  let version = 0;
  type.replaceChildren(new Option("Loading types…", ""));
  params.replaceChildren();
  type.onchange = async () => {
    const current = ++version;
    params.replaceChildren();
    if (type.value === "bilresa-two-button") {
      params.append(el("p", "field-help", "Press On or Off to switch the lights. Hold On for bright light or Off for a warm night light."));
    }
    error.hidden = true;
    save.disabled = true;
    try {
      const result = await postDraft("/preview", { type: type.value }, signal);
      if (signal.aborted || current !== version) return;
      for (const key of result.missing || []) params.append(parameterField(type.value, key));
      save.disabled = false;
    } catch (e) {
      if (signal.aborted || current !== version) return;
      error.textContent = e.message;
      error.hidden = false;
    }
  };
  request("/types", { signal }).then(types => {
    if (signal.aborted) return;
    type.replaceChildren(...creationTypes(types).map(({ label, type }) => new Option(label, type)));
    return type.onchange();
  }).catch(e => {
    if (signal.aborted) return;
    error.textContent = "Could not load automation types. " + e.message;
    error.hidden = false;
  });
  return () => ({
    name: name.value.trim(), id: id.value, type: type.value,
    parameters: Object.fromEntries([...params.querySelectorAll("[data-key]")]
      .map(control => [control.dataset.key, parameterValue(control.value)])),
  });
}

async function editBindings(item) {
  if (changing || editor.open) return;
  const form = editor.querySelector("form");
  const cancel = form.querySelector("#cancel");
  const back = form.querySelector("#back");
  const save = form.querySelector(".primary-button");
  const error = form.querySelector("[role=alert]");
  const roles = form.querySelector("#roles");
  const details = form.querySelector("#details");
  const fields = form.querySelector("#parameters");
  const inputs = new Map();
  const controller = new AbortController();
  const { signal } = controller;
  let draft, createdID, selectionKey;
  ++revision;
  form.reset();
  error.hidden = true;
  save.disabled = true;
  cancel.onclick = () => editor.close();
  editor.oncancel = event => { if (changing) event.preventDefault(); };
  editor.onclose = async () => {
    controller.abort();
    await update();
    if (createdID && !editor.open) document.getElementById("instance-" + createdID)?.focus();
  };

  function showDetails(show) {
    details.hidden = !show;
    for (const control of details.querySelectorAll("input, select")) control.disabled = !show;
    roles.hidden = show;
    for (const field of roles.querySelectorAll("fieldset")) field.disabled = show;
    back.hidden = show || Boolean(item);
    form.querySelector("#edit-step").textContent = item ? "Edit bindings" : (show ? "Step 1 of 2" : "Step 2 of 2");
    form.querySelector("h2").textContent = show ? "Add automation" : (item || draft).name;
    form.querySelector("#edit-help").textContent = show ? "Choose a name and a behaviour, then select the devices."
      : item ? "Changes apply on the next trigger. Clearing a role leaves it unbound until you reconnect it."
      : "Choose the triggers and targets. You can leave roles unbound and connect them later.";
    save.textContent = show ? "Choose endpoints" : item ? "Save bindings" : "Create automation";
  }

  async function showRoles(bindings) {
    showDetails(false);
    const key = JSON.stringify([draft?.type, draft?.parameters, bindings]);
    if (key !== selectionKey) {
      selectionKey = key;
      inputs.clear();
      roles.textContent = "Loading endpoints…";
      save.disabled = true;
      let devices = [];
      try {
        const response = await fetch("/api/v1/devices", { cache: "no-store", signal });
        if (!response.ok) throw new Error();
        devices = (await response.json()).devices || [];
      } catch {
        if (signal.aborted) return;
        error.textContent = item ? "Inventory unavailable. You can still remove bindings."
          : "Inventory unavailable. You can create this automation unbound and connect devices later.";
        error.hidden = false;
      }
      if (signal.aborted) return;
      roles.replaceChildren();
      const groups = new Map();
      for (const binding of bindings) {
        if (!groups.has(binding.role)) groups.set(binding.role, []);
        groups.get(binding.role).push(binding);
      }
      for (const group of groups.values()) {
        roles.append(roleField(group, devices, (role, value) => {
          if (value === undefined) inputs.delete(role);
          else inputs.set(role, value);
          save.disabled = Boolean(item) && !inputs.size;
        }));
      }
    }
    save.disabled = Boolean(item) && !inputs.size;
    roles.querySelector("select, input")?.focus({ preventScroll: true });
  }

  back.onclick = () => {
    error.hidden = true;
    showDetails(true);
    form.querySelector("#automation-name").focus();
  };
  form.onsubmit = async event => {
    event.preventDefault();
    if (changing || save.disabled) return;
    error.hidden = true;
    if (!details.hidden) {
      draft = readDraft();
      save.disabled = back.disabled = details.inert = true;
      try {
        const result = await postDraft("/preview", draft, signal);
        if (signal.aborted) return;
        if (result.missing?.length) {
          for (const key of result.missing) fields.append(parameterField(draft.type, key));
        } else {
          await showRoles(result.bindings);
        }
      } catch (e) {
        if (signal.aborted) return;
        error.textContent = e.message;
        error.hidden = false;
      } finally {
        if (!signal.aborted) save.disabled = back.disabled = details.inert = false;
      }
      return;
    }
    changing = true;
    save.disabled = back.disabled = cancel.disabled = roles.inert = true;
    save.textContent = "Saving…";
    try {
      const assignments = Object.fromEntries(inputs);
      if (item) {
        await request("/" + encodeURIComponent(item.id) + "/bindings", {
          method: "PUT", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ revision: item.revision, inputs: assignments }),
        });
      } else {
        const created = await postDraft("", { ...draft, inputs: assignments }, signal);
        createdID = created.id;
      }
      editor.close();
    } catch (e) {
      error.textContent = "Could not confirm the change. " + e.message;
      error.hidden = false;
    } finally {
      changing = save.disabled = back.disabled = cancel.disabled = roles.inert = false;
      save.textContent = item ? "Save bindings" : "Create automation";
      if (editor.open) save.focus();
    }
  };
  back.disabled = details.inert = false;
  showDetails(!item);
  const readDraft = item ? null : setupDetails(form, signal);
  editor.showModal();
  if (item) await showRoles(item.bindings);
}

if (list) {
  document.querySelector("#add-automation").onclick = () => editBindings();
  await update();
  setInterval(() => update(), 5000);
}
