# Device inventory and events

## CLI commands

```text
matterctl device list [--output text|json]
matterctl device inspect <target> [--verbose] [--output text|json]
matterctl device remove <node-id-or-label> [--skip-confirmation] [--output text|json]
matterctl event watch [--device <target>] [--output text|json]
```

Commands use the existing `server.url`, `request.timeout`, and `output`
[settings](server-info.md). Node IDs are decimal and retain their full 64-bit
value. Matter labels are exact and case-sensitive.
Numeric targets select node IDs. A name matching several node or endpoint targets
is ambiguous; the error lists candidates.
Inspecting an endpoint label returns its containing node and all endpoints.
The inspection, list, and watch commands do not change devices.

`device list` reads the synchronized service cache. It reports connection state,
readiness, the last inventory update time, and each endpoint's advertised device
type. The type comes from Matter's Descriptor cluster and is independent of the
user-set label. Inspection includes availability,
the last node update time, labels, vendor/product names, and endpoint metadata.
Times indicate when matterctl applied updates; they are not fresh reads of every
attribute. Availability is the upstream's last reported device availability.
The default inspection text groups state, power actions, and cluster roles by
endpoint. `--verbose` adds per-cluster commands, attributes, events, and features.
The flag has no effect on JSON output.

An empty ready inventory is successful. If synchronization is incomplete or the
upstream has disconnected, listing prints the stale diagnostic snapshot and
exits nonzero; inspection fails. Connection readiness does not guarantee device
reachability or delivery of every event. `server info` separately checks current
upstream responsiveness with a round trip.

`device remove` accepts one decimal node ID or an exact, case-sensitive **node**
label, not an endpoint label. Ambiguous labels are rejected even with
`--skip-confirmation`. Interactive text mode prints the resolved device name
and ID and defaults to no. Noninteractive or JSON output requires the literal
`--skip-confirmation` flag. JSON success returns the same result as the API.
An unconfirmed outcome exits nonzero; check `device list` before retrying.

## Inventory HTTP API

### GET /api/v1/devices

Returns an inventory envelope with `connection`, `ready`, `observed_at` when
known, and a `devices` array. Arrays remain empty arrays for empty inventory.
HTTP 200 means a complete snapshot has been applied to the current connection.
HTTP 503 returns `ready: false`, a diagnostic `error`, and the previous snapshot
when available. The initial snapshot deadline is ten seconds; failures trigger
reconnection and a new subscription.

Each device has a string `node_id`, optional Matter `label`, `vendor` and `product`,
plus `available`, `is_bridge`, `observed_at`, and `endpoints`. An endpoint has:

| Field | Meaning |
| --- | --- |
| `id` / optional `parent_id` | Numeric endpoint ID and directly reported parent |
| `label` | Optional bridged-device NodeLabel |
| `labels` | Optional standard FixedLabel or UserLabel name/value pairs |
| `tags` | Optional Descriptor TagList entries with namespace, tag ID, and optional text |
| `device_types` | Advertised type IDs, revisions, and known standard names |
| `server_clusters` / `client_clusters` | Capability roles, kept separate |
| `descriptor_complete` | Whether type, server-list, and client-list metadata were present |
| `capabilities` | Friendly power, brightness, and color actions supported by advertised server-side commands |
| `power`, `level`, `switch_position` | Selected cached state, omitted when unknown |
| `color_temperature`, `color_temperature_min`, `color_temperature_max`, `hue`, `saturation`, `color_x`, `color_y`, `color_mode` | Selected cached ColorControl state and physical white range, omitted when unknown; temperature values are Kelvin |
| `states` | Interpreted or marked raw state values with cluster/attribute IDs, name, JSON scalar value, display text, optional unit, and `raw: true` for uninterpreted values |

Clusters expose their ID, a standard name when available, accepted commands,
attribute/event IDs and optional `attribute_names`/`event_names` maps, and a
validated feature map when present. Unknown names remain numeric IDs.
`accepted_commands: null` means metadata is unavailable;
`accepted_commands: []` is a known empty list. Standard accepted commands use
their Matter names, including `Off`, `On`, and `Toggle` for OnOff.

The API projects selected fields rather than returning raw node dumps.
`states` interprets OnOff, LevelControl, Switch, BooleanState,
IlluminanceMeasurement, OccupancySensing, TemperatureMeasurement,
RelativeHumidityMeasurement, and PowerSource battery percentage values.
For Contact Sensor endpoints, the browser shows BooleanState as open/closed;
for Water Leak Detector endpoints, it shows clear/leak detected.
Occupancy is a Boolean in
JSON and `occupied`/`unoccupied` in text. Temperature is converted from
hundredths of a degree Celsius to degrees Celsius; humidity is converted from
hundredths of a percent and battery level from half-percent units. Illuminance is converted
from Matter's logarithmic measurement to lux; zero means below the measurable
range. On sensor endpoints, the adapter also exposes named Boolean and numeric
attributes from standard Matter application clusters as `raw: true` states.
Those values retain their wire form: a number may be an enum, bitmap, scaled
measurement, or sentinel, so no unit or meaning is inferred. The browser shows
up to three raw readings on a card when it has no interpreted reading, and all
raw readings under **Device details**. Null or invalid values do not appear in
inventory states. Strings, arrays, structures, vendor attributes, infrastructure
clusters, and root-endpoint fallback values are not exposed. Attribute IDs can
still be inspected.

### GET /api/v1/devices/inspect?target=TARGET

Returns a device object. URL-encode labels, for example:

```sh
curl --get --data-urlencode 'target=Couch lamp' \
  http://127.0.0.1:8081/api/v1/devices/inspect
```

| HTTP status | Meaning |
| --- | --- |
| 200 | Device found in ready inventory |
| 404 | No matching node or label |
| 409 | Label matches several nodes |
| 503 | Inventory is unavailable or synchronizing |

All inventory responses use JSON and `Cache-Control: no-store`.

### DELETE /api/v1/devices/{node_id}

Removes one Matter node by decimal ID; no request body is needed. The device
may be offline, but inventory must be synchronized. Success is HTTP 200 with
`node_id` (string) and `confirmed_at` (UTC timestamp of the upstream removal
event). Success means the controller no longer lists the node, not that it
reached the device or verified removal of credentials on the device.

| HTTP status | Meaning |
| --- | --- |
| 400 | Invalid node ID |
| 403 | Cross-origin browser request rejected |
| 404 | Node is already absent or not known |
| 409 | Another removal of this node is already in progress |
| 422 | Matter Server did not accept the removal command |
| 503 | Matter Server is unavailable or still synchronizing before the request |
| 504 | Removal couldn't be confirmed; check inventory before trying again |

Matterctl waits up to one minute. Losing the response or canceling the wait
does not cancel the remote operation. Requests are never retried automatically.
This is a trusted-LAN API: the browser's confirmation is not authentication.

## Event stream

### GET /api/v1/events?device=TARGET

The optional `device` query selects a node once, by ID or Matter label. All endpoints
of that node are included. Connection changes are always included. Node removal
or a later label change does not redirect an existing subscription to another
node. A filtered stream requires ready inventory; the unfiltered stream can
start while upstream is unavailable and observe recovery.

Successful streams use `application/x-ndjson`. Each line contains `type`, a
service-side `observed_at`, optional string `node_id`, and `data`:

| Type | Data |
| --- | --- |
| `inventory` | Initial or replacement snapshot, filtered when requested |
| `connection` | Upstream connection state and inventory readiness |
| `node_added`, `node_updated` | Projected device object |
| `node_removed` | Object with a string `node_id` |
| `attribute_updated` | Attribute path, standard name when known, updated projected device, and optional decoded `state` |
| `endpoint_added`, `endpoint_removed` | Endpoint ID and updated projected device |
| `node_event` | Endpoint/cluster/event IDs, cluster name, node label and product when known, standard event name when known, counter/timestamp strings, timestamp type, priority, and selected Switch event fields |
| `heartbeat` | Empty object, every 15 seconds |
| `stream_error` | Stream interrupted; restart to obtain a new snapshot |

Standard Switch event fields include position and press-count values when
reported. Other event payloads are omitted; their metadata is still observable.
This endpoint is live only; [household history](activity.md) stores selected
meaningful observations and action outcomes. Upstream events during a
disconnection cannot be replayed; upstream backpressure can also discard
some device events. Cached
state is replaced after reconnect, not inferred from missed events.

The initial snapshot and subscriber registration are atomic. Slow subscribers
have a queue of 64 events; overflow closes that subscriber without blocking
others. A terminal `stream_error` is sent when possible. EOF, network truncation,
and stalled streams cause a nonzero CLI exit and an explicit resynchronization
message. Ctrl-C exits normally, including signal-specific cancellation causes.

`request.timeout` bounds HTTP establishment, not total watch duration. Each
server-side write has a ten-second deadline. A stream with no frames for 45
seconds is canceled by the CLI. Frames and inventory HTTP responses are limited
to 16 MiB by the client. A failed stream is not automatically reconnected;
restart watch to receive a new initial snapshot. Existing streams remain open
across upstream reconnects and receive a replacement inventory.

The CLI's text output uses one compact line per event and omits the projected
device objects. `node` is the commissioned Matter node ID; device changes also
show `device` from the Matter label, falling back to the product name. The node
ID distinguishes devices with the same name. For `attribute_updated`, it shows
the standard attribute name when known, numeric path, endpoint type, and
decoded state when available. A cleared known value appears as `unknown`.
Unknown attributes retain their numeric path without exposing the
raw value. For `node_event`, it shows endpoint, cluster ID and name, event ID,
known standard event name, event number, and supported Switch fields. JSON
output retains the full projected event object.

Matter defines the IDs for device types, clusters, attributes, commands, and
events. The device advertises which types and server/client clusters it has;
`device inspect` reports those IDs and standard names. Names come from the
generated [Matter 1.6.1 catalog](../../internal/matter/catalog_generated.go),
pinned to the connectedhomeip `v1.6.1.0` release. Run `go generate ./internal/matter`
to refresh it after updating the revision in
[`gen/main.go`](../../internal/matter/gen/main.go). State decoders
remain keyed by cluster and attribute because a name does not define a usable
value conversion. Unknown or manufacturer-specific IDs retain numeric paths.

A Dimmable Light with a LevelControl server reports its current level through
the `level` state decoder. A Dimmer Switch advertises a different device type
and commonly uses a LevelControl client to send commands. Its type is named in
inventory and watch output, but a client command is not itself a level state
change on the switch. If the switch also advertises a Switch server cluster,
the stream can show its standard Switch events. Watching the controlled light
shows level changes that the light reports.

Product names need not match Matter device types. For example, a rotary dimmer
may advertise several Generic Switch endpoints rather than a Dimmer Switch
endpoint. Use `device inspect` to see the actual type and cluster roles before
interpreting its watch events.

Upstream wire formats are documented in the
[Matter Server v1.5.5 API](https://github.com/matter-js/matterjs-server/blob/v1.5.5/docs/websockets_api.md).
