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
`automation.action`, `automation.error`, `automation.pause`,
`automation.stream_gap`, `connection`, and `observation.gap`.
`recording.state` is `healthy` or `degraded`; degraded responses
include the start time and a short error. Known gaps do not account for
events Matter Server may have dropped before matterctl observed them.

## Automations

`GET /api/v1/automations` returns an array of instances with `id`, `name`,
`type`, `revision`, `rules`, `status`, `paused`, `bindings` and optional
`error`. The revision covers the definition and its configuration. Bindings
identify a role, configured device selector, endpoint, required capabilities,
source flag, resolved node ID and label where known, and any current error.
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
