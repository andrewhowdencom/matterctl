import { test } from "node:test";
import assert from "node:assert/strict";
import { relationships, applyEvent, applyInventory, beginCommission, commissionHelp, commissionOutcome, compactDeviceReadings, consumeNDJSON, deviceName, deviceOverview, deviceRole, deviceType, endpointName, endpointReadings, endpointState, orderedDevices, reconcileRemoval, saveDeviceName, semanticTagName, submitCommission, submitRemoval, switchAction, validCommissionCode, validDeviceName } from "./app.mjs";

const denLight = {
  node_id: "1",
  label: "Den Light",
  available: true,
  endpoints: [{ id: 1, power: true, device_types: [{ name: "Extended Color Light" }], server_clusters: [{ id: 6 }] }],
};

test("names, types, and endpoint states reflect reported values", () => {
  assert.equal(deviceName(denLight), "Den Light");
  assert.equal(deviceType(denLight), "Extended Color Light");
  assert.equal(deviceName({ node_id: "2", product: "Lamp" }), "Lamp");
  assert.equal(deviceName({ node_id: "3" }), "Node 3");
  assert.deepEqual(endpointState(denLight.endpoints[0]), { label: "On", kind: "on" });
  assert.deepEqual(endpointState({ ...denLight.endpoints[0], power: false }), { label: "Off", kind: "off" });
  assert.deepEqual(endpointState(denLight.endpoints[0], true), { label: "Last: On", kind: "last" });
  assert.deepEqual(endpointState({ id: 1, server_clusters: [{ id: 6 }] }), { label: "Unknown", kind: "unknown" });
  assert.deepEqual(endpointState({ id: 1, client_clusters: [{ id: 6 }] }), { label: "No on/off state", kind: "none" });
  assert.deepEqual(endpointState({ id: 1, switch_position: 2 }), { label: "Position 2", kind: "none" });
});

test("device roles and readings use Matter server metadata", () => {
  assert.equal(deviceRole(denLight), "light");
  assert.equal(deviceRole({ endpoints: [{ id: 1, server_clusters: [{ id: 59 }] }] }), "switch");
  assert.equal(deviceRole({ endpoints: [{ id: 1, states: [{ name: "occupancy", text: "occupied" }], server_clusters: [{ id: 1030 }] }] }), "sensor");
  assert.equal(endpointName({ id: 7, device_types: [{ name: "Generic Switch" }] }), "Generic Switch · 7");
  assert.equal(endpointName({ id: 7, labels: [{ name: "button", value: "Wheel up" }] }), "Wheel up");
  assert.equal(endpointName({ id: 7, tags: [{ namespace: 67, tag: 3 }] }), "Up · 7");
  assert.equal(endpointName({ id: 7, tags: [{ namespace: 8, tag: 6, label: "3" }, { namespace: 67, tag: 3 }, { namespace: 67, tag: 8, label: "rotary" }] }), "Rotary 3 Up · 7");
  assert.equal(endpointName({ id: 1, tags: [{ namespace: 8, tag: 2 }, { namespace: 67, tag: 8, label: "button 1" }] }), "Button 1 · 1");
  assert.equal(semanticTagName({ namespace: 8, tag: 0 }), "Left");
  assert.deepEqual(endpointReadings({ id: 1, states: [{ name: "occupancy", text: "occupied" }, { name: "temperature", text: "21.5°C" }] }), [
    { name: "Occupancy", value: "occupied" }, { name: "Temperature", value: "21.5°C" },
  ]);
  assert.deepEqual(endpointReadings({ id: 2, states: [{ name: "humidity", text: "46.0%" }, { name: "battery", text: "77.5%" }] }), [
    { name: "Humidity", value: "46.0%" }, { name: "Battery", value: "77.5%" },
  ]);
  assert.deepEqual(endpointReadings({ id: 1, device_types: [{ id: 67 }], states: [{ name: "boolean_state", value: false, text: "false" }, { name: "BooleanStateConfiguration.AlarmsActive", text: "0", raw: true }] }), [
    { name: "Leak", value: "Clear" },
  ]);
  assert.deepEqual(endpointReadings({ id: 1, device_types: [{ id: 21 }], states: [{ name: "boolean_state", value: false, text: "false" }] }), [
    { name: "Contact", value: "Open" },
  ]);
  assert.deepEqual(endpointReadings({ id: 1, device_types: [{ id: 773 }], states: [{ name: "PressureMeasurement.MeasuredValue", text: "1003", raw: true }] }), [
    { name: "Pressure Measurement · Measured Value (raw)", value: "1003" },
  ]);
  assert.deepEqual(compactDeviceReadings({ endpoints: [
    { id: 0, states: [{ name: "battery", text: "77.5%" }] },
    { id: 1, states: [{ name: "temperature", text: "21.5°C" }] },
    { id: 2, states: [{ name: "humidity", text: "46.0%" }] },
  ] }), [
    { name: "Temperature", value: "21.5°C" },
    { name: "Humidity", value: "46.0%" },
    { name: "Battery", value: "77.5%" },
  ]);
  assert.deepEqual(compactDeviceReadings({ endpoints: [
    { id: 1, states: [{ name: "occupancy", text: "occupied" }] },
  ] }, true), [
    { name: "Occupancy", value: "Last: occupied" },
  ]);
  assert.deepEqual(deviceOverview({ endpoints: [
    { id: 0, states: [{ name: "battery", text: "38.0%" }] },
    ...Array.from({ length: 9 }, (_, index) => ({ id: index + 1, server_clusters: [{ id: 59 }], switch_position: 0 })),
  ] }), ["9 controls", "Battery 38.0%"]);
  assert.deepEqual(deviceOverview({ endpoints: [
    { id: 0, states: [{ name: "battery", text: "77.5%" }] },
    { id: 1, states: [{ name: "temperature", text: "21.5°C" }] },
    { id: 2, states: [{ name: "humidity", text: "46.0%" }] },
  ] }), ["Temperature 21.5°C", "Humidity 46.0%", "Battery 77.5%"]);
  assert.deepEqual(orderedDevices([{ node_id: "2", label: "Zulu" }, { node_id: "1", label: "Alpha" }]).map((device) => device.node_id), ["1", "2"]);
  assert.equal(switchAction({ event_name: "multi_press_complete", data: { numberOfPressesCounted: 2 } }), "2 presses");
  let state = applyInventory({}, { ready: true, connection: { state: "connected" }, devices: [{ node_id: "2" }] });
  state = applyEvent(state, { type: "node_event", node_id: "2", observed_at: "2026-11-04T12:00:00Z", data: { endpoint_id: 7, cluster_id: 59, event_name: "short_release" } });
  assert.equal(state.lastActions["2/7"].label, "Released");
});

test("snapshot and events add, update, and remove distinct devices", () => {
  let state = applyInventory({}, { ready: true, connection: { state: "connected" }, devices: [denLight] });
  assert.equal(state.status, "ready");
  state = applyEvent(state, { type: "node_added", data: { node_id: "2", label: "Other lamp", endpoints: [] } });
  assert.equal(state.inventory.devices.length, 2);
  state = applyEvent(state, { type: "attribute_updated", data: { device: { ...denLight, label: "Renamed", endpoints: [{ id: 1, power: false }] } } });
  assert.equal(state.inventory.devices[0].label, "Renamed");
  assert.equal(state.inventory.devices[0].endpoints[0].power, false);
  state = applyEvent(state, { type: "endpoint_added", data: { device: { ...denLight, endpoints: [{ id: 1, power: true }, { id: 2, power: false }] } } });
  assert.equal(state.inventory.devices[0].endpoints.length, 2);
  state = applyEvent(state, { type: "node_removed", data: { node_id: "2" } });
  assert.deepEqual(state.inventory.devices.map((device) => device.node_id), ["1"]);
  state = applyEvent(state, { type: "connection", data: { connection: { state: "disconnected" }, ready: false } });
  assert.equal(state.status, "stale");
  assert.equal(state.inventory.devices.length, 1);
  state = applyEvent(state, { type: "inventory", data: { ready: true, connection: { state: "connected" }, devices: [] } });
  assert.equal(state.status, "ready");
  assert.deepEqual(state.inventory.devices, []);
});

test("NDJSON stream handles split frames and reports interruption", async () => {
  const encoder = new TextEncoder();
  const seen = [];
  const stream = new ReadableStream({
    start(controller) {
      controller.enqueue(encoder.encode('{"type":"inventory","data":{"ready":true}}\n{"type":"node_'));
      controller.enqueue(encoder.encode('added","data":{"node_id":"2"}}\n'));
      controller.close();
    },
  });
  await assert.rejects(consumeNDJSON(stream, (event) => seen.push(event)), /ended/);
  assert.deepEqual(seen.map((event) => event.type), ["inventory", "node_added"]);

  const interrupted = new ReadableStream({
    start(controller) {
      controller.enqueue(encoder.encode('{"type":"stream_error","data":{}}\n'));
      controller.close();
    },
  });
  await assert.rejects(consumeNDJSON(interrupted, () => {}), /interrupted/);
});

test("commission codes accept supported shapes without validating their checksum", () => {
  for (const code of ["35325335079", "3532-533-5079", "  3532 533 5079  ", "123456789012345678901", "MT:ABC123.-"]) {
    assert.equal(validCommissionCode(code), true, code);
  }
  for (const code of ["", "3532533507", "3532533507x", "mt:ABC123", "MT:", "MT:abc", "1".repeat(1025)]) {
    assert.equal(validCommissionCode(code), false, code);
  }
});

test("optional device names follow Matter label limits", () => {
  for (const name of ["", "Den Light", "é".repeat(16)]) assert.equal(validDeviceName(name), true, name);
  for (const name of [" Den Light", "Den Light ", "line\nbreak", "é".repeat(17)]) assert.equal(validDeviceName(name), false, name);
});

test("rename targets the exact node once, including when clearing a name", async () => {
  const nodeID = "18446744069414584320";
  const calls = [];
  const fetchImpl = async (path, options) => {
    assert.equal(path, "/api/v1/devices/label");
    assert.equal(options.method, "POST");
    assert.equal(options.redirect, "error");
    assert.equal(options.credentials, "same-origin");
    assert.equal(options.keepalive, true);
    const body = JSON.parse(options.body);
    calls.push(body);
    return { status: 200, json: async () => ({ node_id: nodeID, endpoint: 0, label: body.label }) };
  };
  for (const name of ["Doorway Light", ""]) {
    assert.deepEqual(await saveDeviceName(nodeID, name, { fetchImpl }), { kind: "success", name });
  }
  assert.equal((await saveDeviceName(nodeID, "é".repeat(17), { fetchImpl })).kind, "error");
  assert.deepEqual(calls, ["Doorway Light", ""].map((label) => ({ target: nodeID, label, timeout_ms: 30000 })));
});

test("rename never replays failed or unconfirmed writes", async () => {
  const confirmed = { node_id: "34", label: "Doorway Light", endpoint: 0 };
  for (const [status, data, kind] of [
    [200, { ...confirmed, node_id: "33" }, "uncertain"],
    [200, { ...confirmed, label: "Different" }, "uncertain"],
    [200, { ...confirmed, endpoint: 1 }, "uncertain"],
    [200, null, "uncertain"],
    [404, {}, "error"],
    [409, {}, "error"],
    [422, {}, "error"],
    [502, { error: "device rejected the request" }, "error"],
    [503, { error: "device is unavailable" }, "error"],
    [504, {}, "uncertain"],
    [0, {}, "uncertain"],
  ]) {
    let calls = 0;
    const result = await saveDeviceName("34", "Doorway Light", { fetchImpl: async () => {
      calls++;
      if (!status) throw new Error("disconnected");
      return { status, json: async () => data };
    } });
    assert.equal(result.kind, kind, String(status));
    assert.equal(calls, 1);
  }
});

test("commissioning gives naming its own deadline after the node is known", async () => {
  const calls = [];
  let labelAttempts = 0;
  const fetchImpl = async (path, options) => {
    calls.push({ path, body: JSON.parse(options.body) });
    if (path.endsWith("/commission")) return { status: 200, json: async () => ({ node_id: "42", product: "Lamp" }) };
    if (++labelAttempts === 1) return { status: 404, json: async () => ({ error: "device not found" }) };
    options.signal.throwIfAborted();
    return { status: 200, json: async () => ({ node_id: "42", endpoint: 0, label: "Den Light" }) };
  };
  const operation = beginCommission("35325335079", { name: "Den Light", fetchImpl, timeoutMs: 20 });
  assert.deepEqual(await operation.result, { kind: "success", message: "Den Light was added as node 42." });
  assert.deepEqual(calls.map((call) => call.path), ["/api/v1/devices/commission", "/api/v1/devices/label", "/api/v1/devices/label"]);
  assert.deepEqual(calls[1].body, { target: "42", label: "Den Light", timeout_ms: 30000 });
});

test("a rejected name reports the commissioned node without retrying", async () => {
  const calls = [];
  const fetchImpl = async (path) => {
    calls.push(path);
    if (path.endsWith("/commission")) return { status: 200, json: async () => ({ node_id: "42" }) };
    return { status: 422 };
  };
  const outcome = await beginCommission("35325335079", { name: "Den Light", fetchImpl }).result;
  assert.equal(outcome.kind, "naming");
  assert.match(outcome.message, /Device added as node 42/);
  assert.match(outcome.message, /Rename/);
  assert.equal(calls.length, 2);
});

test("commission request posts one code on the same origin without following redirects", async () => {
  const calls = [];
  const result = await submitCommission("35325335079", undefined, async (path, options) => {
    calls.push({ path, options });
    return { status: 200, json: async () => ({ node_id: "18446744069414584320", label: "Lamp" }) };
  });
  assert.deepEqual(result, { status: 200, data: { node_id: "18446744069414584320", label: "Lamp" } });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].path, "/api/v1/devices/commission");
  assert.equal(calls[0].options.method, "POST");
  assert.equal(calls[0].options.headers["Content-Type"], "application/json");
  assert.equal(calls[0].options.redirect, "error");
  assert.equal(calls[0].options.credentials, "same-origin");
  assert.deepEqual(JSON.parse(calls[0].options.body), { code: "35325335079", mode: "auto" });
});

test("Add device explains both setup paths and missing server capabilities", () => {
  const ready = { bluetooth_enabled: true, thread_credentials_set: true };
  assert.match(commissionHelp(ready), /Bluetooth range.*setup code.*sharing code/);
  assert.match(commissionHelp({ ...ready, bluetooth_enabled: false }), /enable Bluetooth/);
  assert.match(commissionHelp({ ...ready, thread_credentials_set: false }), /configure the Thread network/);
  assert.match(commissionHelp(), /sharing code/);
});

test("setup QR payload is submitted once with automatic discovery and safe failure guidance", async () => {
  const code = "MT:Y.K90AFN00KA0648G00";
  const calls = [];
  const operation = beginCommission(code, { fetchImpl: async (path, options) => {
    calls.push([path, JSON.parse(options.body)]);
    return { status: 502, json: async () => ({ error: "not-discovered " + code }) };
  } });
  const result = await operation.result;
  assert.deepEqual(calls, [["/api/v1/devices/commission", { code, mode: "auto" }]]);
  assert.match(result.message, /pairing mode.*Bluetooth.*sharing window/);
  assert.equal(result.message.includes(code), false);
  assert.equal(commissionOutcome({ status: 503, data: { error: "commissioning outcome unknown" } }).kind, "uncertain");
  assert.equal(commissionOutcome({ status: 502, data: { error: "error code 3 (timeout)" } }).kind, "uncertain");
});

test("commission outcomes distinguish success, input, busy, unavailable, rejection, and uncertainty", () => {
  assert.deepEqual(commissionOutcome({ status: 200, data: { node_id: "9", label: "Lamp" } }), { kind: "success", message: "Lamp was added as node 9." });
  assert.equal(commissionOutcome({ status: 400 }).kind, "invalid");
  assert.equal(commissionOutcome({ status: 403 }).kind, "forbidden");
  assert.equal(commissionOutcome({ status: 409 }).kind, "busy");
  assert.equal(commissionOutcome({ status: 503 }).kind, "unavailable");
  assert.equal(commissionOutcome({ status: 502, data: { error: "passcode-mismatch" } }).kind, "rejected");
  assert.equal(commissionOutcome({ status: 502, data: { error: "commissioning outcome unknown" } }).kind, "uncertain");
  assert.equal(commissionOutcome({ status: 502, data: { error: 42 } }).kind, "uncertain");
  assert.equal(commissionOutcome({ status: 504 }).kind, "uncertain");
  assert.equal(commissionOutcome({ status: 200, data: {} }).kind, "uncertain");
});

test("stopping a commission wait aborts the request and reports uncertainty", async () => {
  let aborted = false;
  const fetchImpl = (_path, { signal }) => new Promise((_resolve, reject) => {
    signal.addEventListener("abort", () => { aborted = true; reject(new Error("aborted")); }, { once: true });
  });
  const operation = beginCommission("35325335079", { fetchImpl });
  operation.stop();
  assert.equal((await operation.result).kind, "uncertain");
  assert.equal(aborted, true);
});

test("a lost commissioning reply leaves no target for the name and offers Rename", async () => {
  const paths = [];
  const fetchImpl = (path, { signal }) => new Promise((_resolve, reject) => {
    paths.push(path);
    signal.addEventListener("abort", () => reject(new Error("timed out")), { once: true });
  });
  const operation = beginCommission("35325335079", { name: "Doorway Light", fetchImpl, timeoutMs: 1 });
  const outcome = await operation.result;
  assert.equal(outcome.kind, "uncertain");
  assert.match(outcome.message, /Rename/);
  assert.deepEqual(paths, ["/api/v1/devices/commission"]);
});


test("removal sends one DELETE for the exact node ID without following redirects", async () => {
  const id = "18446744069414584320";
  let calls = 0;
  const outcome = await submitRemoval(id, { fetchImpl: async (url, options) => {
    calls++;
    assert.equal(url, `/api/v1/devices/${id}`);
    assert.equal(options.method, "DELETE");
    assert.equal(options.credentials, "same-origin");
    assert.equal(options.redirect, "error");
    assert.equal(options.body, undefined);
    return { status: 200, json: async () => ({ node_id: id, confirmed_at: "2026-11-24T00:00:00Z" }) };
  } });
  assert.equal(outcome.kind, "confirming");
  assert.equal(calls, 1);
});

test("removal distinguishes definite errors from uncertainty and does not retry", async () => {
  for (const [status, kind] of [[404, "confirming"], [409, "error"], [503, "error"], [504, "uncertain"]]) {
    const result = await submitRemoval("1", { fetchImpl: async () => ({ status, json: async () => ({ error: "failure" }) }) });
    assert.equal(result.kind, kind);
  }
  let calls = 0;
  const timedOut = await submitRemoval("1", { timeoutMs: 1, fetchImpl: (_, { signal }) => new Promise((_, reject) => {
    calls++;
    signal.addEventListener("abort", () => reject(signal.reason), { once: true });
  }) });
  assert.equal(timedOut.kind, "uncertain");
  assert.match(timedOut.message, /check the device list before trying again/i);
  assert.equal(calls, 1);
});

test("live removal or a fresh snapshot settles an in-flight or uncertain removal", () => {
  const inventory = (ready, devices) => applyInventory({}, { ready, connection: { state: "connected" }, devices });
  for (const kind of ["pending", "confirming", "uncertain"]) {
    const operation = { kind, device: denLight };
    const ready = inventory(true, [denLight, { node_id: "2" }]);
    const stale = inventory(false, []);
    assert.equal(reconcileRemoval(operation, ready), operation);
    assert.equal(reconcileRemoval(operation, stale), operation);
    const result = applyEvent(ready, { type: "node_removed", data: { node_id: denLight.node_id } });
    assert.deepEqual(result.inventory.devices, [{ node_id: "2" }]);
    assert.equal(reconcileRemoval(operation, result).kind, "success");
    assert.equal(reconcileRemoval(operation, inventory(true, [])).kind, "success");
  }
});

test("device relationships include all configured roles even before a firing", () => {
  const instance = { id: "room", name: "Room", status: "degraded", bindings: [
    { node_id: "2", role: "up", endpoint: 1 }, { node_id: "2", role: "down", endpoint: 2 },
    { node_id: "3", role: "targets", endpoint: 4, error: "Offline" },
  ] };
  assert.deepEqual(relationships([instance], "2")[0].roles, ["up · endpoint 1", "down · endpoint 2"]);
  assert.equal(relationships([instance], "3")[0].status, "degraded");
  assert.deepEqual(relationships([instance], "4"), []);
});

import { automationID, creationTypes, deviceChoices, parameterValue } from "./automations.mjs";

test("the two-button setup replaces the old configurable hold in the create menu", () => {
  assert.deepEqual(creationTypes(["button-power", "bilresa-two-button", "bilresa-two-button-lights", "custom"]), [
    { type: "button-power", label: "button power" },
    { type: "bilresa-two-button", label: "BILRESA two-button lights" },
    { type: "custom", label: "custom" },
  ]);
});

test("the picker groups endpoints by node and preserves saved selectors", () => {
  const role = { device: "Den Light", node_id: "1", endpoint: 1, capabilities: ["power.on", "brightness.set"], error: "Offline" };
  const lost = { ...role, device: "Missing Lamp", node_id: "", endpoint: 3, error: "Node missing" };
  const { choices } = deviceChoices([role, lost], [
    { ...denLight, available: false, endpoints: [{ id: 1, capabilities: role.capabilities }] },
    { node_id: "2", label: "Den Light", available: true, endpoints: [
      { id: 1, capabilities: ["power.on"] }, { id: 2, capabilities: role.capabilities },
    ] },
    { node_id: "3", available: false, endpoints: [{ id: 1, capabilities: role.capabilities }] },
  ]);
  assert.match(choices.get("1").text, /Den Light · node 1/);
  assert.equal(choices.get("1").offline, true);
  assert.match(choices.get("2").text, /Den Light · node 2/);
  assert.equal(choices.get("3").offline, true);
  assert.deepEqual([...choices.values()].flatMap(d => d.endpoints.map(ep => ep.value)), [
    { device: "Den Light", endpoint: 1 }, { device: "2", endpoint: 2 },
    { device: "3", endpoint: 1 }, { device: "Missing Lamp", endpoint: 3 },
  ]);
});

test("incompatible devices explain missing capabilities on non-root endpoints", () => {
  const capabilities = ["power.on", "brightness.set", "color.temperature"];
  const { choices, excluded } = deviceChoices([{ capabilities }], [
    { node_id: "1", endpoints: [{ id: 0, capabilities }, { id: 1, capabilities: ["power.on"] }] },
    { node_id: "2", endpoints: [{ id: 1, capabilities: ["power.on"] }, { id: 2, capabilities: capabilities.slice(1) }] },
    { node_id: "3", endpoints: [{ id: 0, capabilities }] },
  ]);
  assert.equal(choices.size, 0);
  assert.deepEqual(excluded.map(d => d.reason), [
    "Missing brightness, colour temperature", "No single endpoint supports all required capabilities", "No application endpoints",
  ]);
});

test("binding editor offers specific button and sensor endpoints for an unbound role", () => {
  const device = { node_id: "18446744069414584320", available: true, endpoints: [
    { id: 1, server_clusters: [{ id: 59 }], tags: [{ namespace: 67, tag: 0 }, { namespace: 67, tag: 8, label: "button 1" }] },
    { id: 2, server_clusters: [{ id: 1030 }] },
    { id: 3, server_clusters: [{ id: 59 }] },
  ] };
  for (const [capability, endpoints] of [["switch", [1, 3]], ["occupancy", [2]]]) {
    const { choices } = deviceChoices([{ device: "", capabilities: [capability] }], [device]);
    if (capability === "switch") assert.equal(choices.get(device.node_id).endpoints[0].text, "1 · Button 1 (On)");
    assert.deepEqual(choices.get(device.node_id).endpoints.map(c => c.value), endpoints.map(endpoint => ({ device: device.node_id, endpoint })));
  }
});

test("automation IDs and scalar parameters survive form conversion", () => {
  assert.equal(automationID("  Küche / Lights! "), "kuche-lights");
  assert.equal(automationID("a".repeat(120)).length, 96);
  assert.equal(parameterValue("on"), "on");
  assert.equal(parameterValue(" 4000 "), 4000);
  assert.equal(parameterValue("warmest"), "warmest");
  assert.equal(parameterValue("false"), false);
  assert.equal(parameterValue('"100"'), "100");
});
