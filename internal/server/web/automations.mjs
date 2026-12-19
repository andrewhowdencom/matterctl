import { deviceName, endpointName } from "./app.mjs";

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

// Keep configured selectors in their existing order, even while offline.
// New choices use node IDs, including when names are duplicated.
export function endpointChoices(bindings, devices) {
  function choice(device, ep, value, selected, error) {
    const name = deviceName(device);
    const node = device.node_id && name !== "Node " + device.node_id ? " · node " + device.node_id : "";
    const title = endpointName(ep);
    const endpoint = "Endpoint " + ep.id;
    const label = title === endpoint ? "" : title.replace(/ · [0-9]+$/, "") + " · ";
    const text = label + name + node + " · " + endpoint + (error ? " · " + error : "");
    return { text, selected, value };
  }
  const choices = bindings.filter(b => b.device).map(b => {
    const device = devices.find(d => d.node_id === b.node_id) ||
      { node_id: b.node_id, label: b.label || (b.node_id === b.device ? "" : b.device) };
    const ep = device.endpoints?.find(ep => ep.id === b.endpoint) || { id: b.endpoint };
    return choice(device, ep, { device: b.device, endpoint: b.endpoint }, true, b.error);
  });
  for (const device of devices) {
    if (!device.available) continue;
    for (const ep of device.endpoints || []) {
      if (!ep.id || !bindings[0].capabilities.every(c => supports(ep, c))) continue;
      if (bindings.some(b => b.node_id === device.node_id && b.endpoint === ep.id)) continue;
      choices.push(choice(device, ep, { device: device.node_id, endpoint: ep.id }, false));
    }
  }
  return choices;
}

function roleField(bindings, devices, onChange) {
  const b = bindings[0];
  const name = b.role.replaceAll("_", " ");
  const field = el("fieldset", "role");
  const kind = b.source ? "Trigger" : "Target";
  const title = [kind.toLowerCase(), kind.toLowerCase() + "s"].includes(name) ? name : kind + " · " + name;
  field.append(el("legend", "", title));
  const options = el("div", "role-options");
  const choices = endpointChoices(bindings, devices);
  let selected;
  if (b.many) {
    const boxes = choices.map(choice => {
      const row = el("label", "");
      const box = el("input", "");
      box.type = "checkbox";
      box.checked = choice.selected;
      row.append(box, choice.text);
      options.append(row);
      return box;
    });
    selected = () => choices.filter((_, i) => boxes[i].checked).map(c => c.value);
  } else {
    const select = el("select", "");
    select.setAttribute("aria-label", name);
    select.add(new Option("Unbound", ""));
    choices.forEach((c, i) => select.add(new Option(c.text, String(i), false, c.selected)));
    const detail = el("p", "field-help");
    const describe = () => { detail.textContent = select.value === "" ? "" : choices[select.value].text; };
    select.addEventListener("change", describe);
    describe();
    options.append(select, detail);
    selected = () => select.value === "" ? [] : [choices[select.value].value];
  }
  if (!choices.length) options.append(el("p", "field-help", "No compatible endpoints available."));
  field.append(options);
  const initial = JSON.stringify(selected());
  const warning = el("p", "binding-error", "This role will be unbound.");
  warning.hidden = true;
  field.append(warning);
  field.onchange = () => {
    const value = selected();
    const changed = JSON.stringify(value) !== initial;
    warning.hidden = !changed || value.length !== 0;
    onChange(b.role, changed ? value : undefined);
  };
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
    if (type === "bilresa-two-button-lights") {
      if (key === "brightness") {
        Object.assign(control, { type: "number", min: "1", max: "100", placeholder: "1–100" });
      } else if (key === "kelvin") {
        control.placeholder = "4000 or warmest";
        control.pattern = "warmest|[1-9][0-9]{3}|10000";
        control.title = "Enter 1000 to 10000 kelvin or warmest";
      }
    }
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
    type.replaceChildren(...types.map(value => new Option(value.replaceAll("-", " "), value)));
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
