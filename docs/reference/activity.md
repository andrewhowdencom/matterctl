# Household history and automation status

The CLI and browser use these service endpoints. All timestamps are UTC in
JSON. Text output uses the client's local time. Node IDs are strings; history
IDs are positive integers.

## History

`GET /api/v1/history` returns `{entries, next, recording}`. Entries are
newest first by default. The response has at most 100 entries; `next` is
the last ID on a page when older entries remain. Request the next page with
`before=next`. With `after=ID`, entries are oldest first so clients can
follow newly stored records.

| Query | Meaning |
| --- | --- |
| `since`, `until` | RFC3339 bounds; `since` defaults to seven days ago |
| `device` | Matter node ID, including related trigger/target runs |
| `file` | Stable automation ID, or filename for older entries |
| `kind`, `outcome` | Exact history kind or result |
| `run` | Exact causal automation run ID |
| `before`, `after` | Exclusive history ID cursor; cannot be combined |
| `limit` | Page size from 1 to 100; default 50 |

`GET /api/v1/history/{id}` returns one entry or 404. Each entry has a
durable `id`, `observed_at`, `kind`, `summary`, and optional
`node_id`, `related_nodes`, `device_label`, `endpoint`, `file`,
`revision`, `rule`, `run_id`, `outcome`, and projected `details`.
The service stores no raw Matter frames, pairing codes, network credentials,
or HTTP request bodies in history.

Kinds include `device.baseline`, `device.state`, `device.switch`,
`device.availability`, `device.removed`, `manual.power`,
`manual.light`, `automation.status`, `automation.rule`,
`automation.action`, `automation.error`, `automation.pause`, `automation.bindings`,
`automation.stream_gap`, `connection`, and `observation.gap`.
`recording.state` is `healthy` or `degraded`; degraded responses
include the start time and a short error. Known gaps do not account for
events Matter Server may have dropped before matterctl observed them.

## Automations

`GET /api/v1/automations` returns an array of instances with `id`, `name`,
`type`, `revision`, `rules`, `status`, `paused`, `bindings` and optional
`error`. The revision covers the definition, configuration and saved edits.
Bindings identify a role, device selector, endpoint, required capabilities,
source flag, resolved node ID and label where known, and any current error.
A binding with `many: true` belongs to a collection. An unbound role has an
empty device, endpoint zero and error `Unbound`.
The history field and filter named `file` carry the instance ID for new runs.

Statuses are `active`, `degraded` (some bindings unavailable), `failed`
(load error, no usable source or no usable target) and `paused`. A global
pause-store failure disables all instances and appears as an error without
an ID. A single unavailable binding is reassessed on inventory updates.

`PUT /api/v1/automations/{id}/pause` accepts exactly one JSON object.

```json
{"paused": true}
```

`false` resumes the instance. The response is the updated instance object.
Unknown IDs return 404. The operation is idempotent and acknowledges a
change only after pause state is durably saved. Cross-origin browser
requests are rejected. LAN clients without an Origin header can use the API.

### Create an automation

`GET /api/v1/automations/types` lists built-in and installed Starlark type
names. Send the type and any known parameters to
`POST /api/v1/automations/preview`. It returns `missing` parameter names or
`bindings` describing the unbound roles. Preview never saves an instance.

`POST /api/v1/automations` creates an instance using a unique ID, a type,
optional display name, scalar parameters and optional assignments.

```json
{
  "id": "bedroom-on",
  "name": "Bedroom on",
  "type": "button-power",
  "parameters": {"power": "on"},
  "inputs": {
    "button": [{"device": "26", "endpoint": 1}],
    "targets": [{"device": "13", "endpoint": 1}]
  }
}
```

Both POST endpoints require a JSON object up to 64 KiB and use the same
origin rules as pause. Creation checks registration and validates new
assignments against the latest inventory. Success returns the saved instance.
Invalid requests return 400 and a duplicate ID returns 409. Any client with
LAN access can create instances from installed definitions.

### Edit bindings

`PUT /api/v1/automations/{id}/bindings` accepts a JSON object up to 64 KiB.
Send the current revision and only the roles to change.

```json
{
  "revision": "96fbe0d888df",
  "inputs": {
    "button": [{"device": "26", "endpoint": 2}],
    "targets": [{"device": "14", "endpoint": 1}, {"device": "17", "endpoint": 1}]
  }
}
```

Each array replaces that role in order. A single role accepts at most one
endpoint. Send `[]` to
remove a role's assignments. Omitted roles stay unchanged. `null` is invalid.
For both creation and edits, new entries must use a node ID and nonzero
endpoint from the current inventory. The endpoint must support every
capability required by the role, even when the device is offline. Existing
selectors can remain, including missing devices and configured labels.

Success returns the updated instance. Invalid roles or selections return
400, unknown instances return 404 and stale revisions return 409. Refresh
the instance before retrying a conflict. The same browser origin rules as
pause apply. Any client with LAN access to the service can edit bindings.
