# Configure and preview automations

Keep the instance ID, name, behaviour and parameters in
`$XDG_CONFIG_HOME/matterctl/config.yaml` (usually
`~/.config/matterctl/config.yaml`). All endpoint assignments live in
`bindings.yaml`. The service reads both files on startup and saves
[browser edits](inspect-activity.md#edit-bindings) immediately.

## Bind a button

Add an instance to `config.yaml`. Use a unique, stable ID of 1–96 letters,
digits, underscores or hyphens starting with a letter or digit. The ID
identifies the instance in bindings, history and saved pauses. Avoid reusing
IDs. The optional name appears in the browser.

```yaml
automations:
  - id: bedroom-on
    name: Bedroom on
    type: button-power
    parameters: {power: "on"}
```

Restart the service and open **Automations → Edit bindings**. Choose the
button and check both targets. A short release on that button will switch
on both devices. A missing file or role leaves that role unbound until you
assign endpoints. You can also prepare the file before starting the service.

```yaml
bedroom-on:
  button: [{device: "26", endpoint: 1}]
  targets:
    - {device: "Bedroom Light", endpoint: 1}
    - {device: "14", endpoint: 1}
```

Each key under the instance ID names a role declared by the definition.
Use a list even for a single endpoint. A selector can be a node ID or an
exact, unique device label. A label stays pinned to its first resolved
node until restart. The browser uses node IDs for new selections.

Use `matterctl device inspect 26` and `matterctl event watch --device 26`
to find the endpoint for each gesture. Add a second instance with its own
ID and `power: "off"` to switch off.

## Migrate saved bindings

1. Back up `config.yaml`, the definitions and the
   [state directory](inspect-activity.md#storage-and-backup).
2. Move each instance's `inputs` mapping into `bindings.yaml` under its
   instance ID. Wrap each single endpoint in a list as shown above. Leave
   existing lists in order. Remove the entire `inputs` field from each
   instance. The loader rejects inline assignments.
3. For local runs, place the file beside `history.db`, usually in
   `~/.local/state/matterctl/`. For the installed service, place it at
   `/var/lib/matterctl/bindings.yaml` with owner `65532:65532` and mode
   `0600`. Keep the installed configuration and definitions readable by
   that user.
4. Run `task install` and verify the endpoints on **Automations**.

For a new setup, `task automation:example` copies unbound instances and
definitions. See the [example configuration](../../examples/config.yaml)
and its [bindings](../../examples/bindings.yaml). The combined example has
[its own bindings](../../examples/combined-bindings.yaml).

| Behaviour | Definition and bindings |
| --- | --- |
| Two buttons | Two built-in short-release instances and two [long-press presets](../../examples/bilresa-two-button-lights.star). One hold sets 100% and 4000 K. The other sets 1% at the warmest supported temperature. |
| Scroll wheel | [Wheel controls](../../examples/bilresa-scroll-wheel-lights.star) bind up, down and button for each of three groups. Each step changes hue by 12°, temperature by 150 K or brightness by five percentage points. Single click toggles each target. Double click sets night mode and hold restores bright light. |
| Presence | [Presence](../../examples/den-presence.star) turns power on and off on occupancy transitions. Initial and reconnect snapshots only establish a baseline. The sensor controls the hold time. |
| Combined example | [Alternative configuration](../../examples/combined.yaml) uses [den.star](../../examples/den.star) for a daytime preset on occupancy, brightness steps and immediate toggle. Avoid overlapping controls for the same gesture. |

The default definition directory can be changed with `automation.directory`
in YAML, `--automation.directory` or `MATTERCTL_AUTOMATION_DIRECTORY`.
Relative YAML paths resolve beside the configuration file. The Quadlet
mounts `config.yaml` and the `automations/` directory read-only. Keep custom
directories under that directory for deployment, for example
`automation.directory: automations/definitions` using nested YAML keys.
The container user must be able to read these files.

## Preview without sending commands

`check`, `watch` and `replay` read the local bindings file. Use
`--automation.bindings`, `MATTERCTL_AUTOMATION_BINDINGS` or the nested
`automation.bindings` configuration key to select a different path.
Relative paths in YAML resolve beside the configuration file. For a live
service on another machine, use `matterctl automation list --output json`
to see the current assignments.

```sh
task build
./bin/matterctl --config examples/config.yaml --automation.directory examples --automation.bindings examples/bindings.yaml automation check
./bin/matterctl automation check
./bin/matterctl automation watch bedroom-on
./bin/matterctl event watch --output json > events.ndjson
# Stop recording after pressing the button.
./bin/matterctl automation replay bedroom-on events.ndjson --output json
```

`check` validates registration and configuration without inventory. Pass
an instance ID to check just one. Record from the beginning of a watch so
the first frame includes the inventory. Preview runs the same evaluator
as the service, independently of live pauses. Use `task install` to build,
mount and start the updated service on the host.

## Write a reusable definition

Save the following as `presence.star` and bind a sensor and targets under
`type: presence`. The script receives all configured targets together.

```python
sensor = input("sensor", "occupancy")
targets = inputs("targets", "power.on", "power.off")

on(occupied(sensor), lambda event: [power(t, "on") for t in targets])
on(unoccupied(sensor), lambda event: [power(t, "off") for t in targets])
```

Declare a single endpoint with `input`, a collection with `inputs` and a
scalar with `parameter("name")`. Required capabilities include `switch`,
`occupancy`, `power.on`, `power.off`, `power.toggle`, `brightness.set`,
`color.temperature` and `color.hue_saturation`. Handlers can inspect
`target.available`, `target.node_id`, `target.endpoint` and `target.power`
(the last reported Boolean or `None` if unknown or unavailable).

`short_release` fires immediately, possibly during a double press.
`single_press` and `double_press` wait for the final count. `long_press`
fires at the hold threshold. `wheel_step(up, down)` reports +1 or −1 on
short release. `wheel(up, down)` waits for the completed count.

Return a list or tuple of up to 32 actions. Available actions include
`power`, `toggle`, `brightness` (1–100), `adjust_brightness`,
`colour_temperature` (kelvin), `adjust_colour_temperature`, `adjust_colour`
(hue degrees) and `warmest_colour_temperature`. The executor checks the
specific command and confirms reported state.

Missing, offline or incompatible endpoints remain visible in
[Automations](inspect-activity.md). Available sources can still trigger
the instance. Actions for unavailable targets are omitted. Each target
endpoint processes actions in order across instances. A command failure
stops that target's remaining actions in the current firing. Other endpoints
progress independently. The runtime keeps at most 32 pending batches per
endpoint and records overflow as skipped. It never retries uncertain commands
or replays missed events on recovery.
