# Configure and preview automations

Open **[Automations](http://localhost:8081/automations) → Add automation**
to [create an instance](inspect-activity.md#add-an-automation). The service
saves its ID, name, type, parameters and endpoints together in
`automations.yaml` beside `history.db`. Both `button-power` and
`bilresa-two-button` work without a definitions directory. Install additional
types as `.star` files.

## Bind a BILRESA two-button switch

Choose **BILRESA two-button lights** and select **Choose endpoints**.
Choose the switch's On and Off buttons, then select the lights they control.
A short press switches the lights on or off. Hold On for bright light or
hold Off for a warm night light. Both presets are built in.

Existing single-button rules keep their settings. If you replace them with
one two-button automation, pause the old rules first so each press only
triggers one action sequence. Keep the original
`bilresa-two-button-lights.star` installed for saved long-press rules.

## Bind a button

Choose **button power**, set **Power** to **On**, then select **Choose
endpoints**. Choose the remote and its button, then the first light.
Select **Add target** and choose the second light. Select **Create
automation**. A short release on that button will now switch on both
devices. You can also prepare the following `automations.yaml` while the
service is stopped.

```yaml
automations:
  - id: bedroom-on
    name: Bedroom on
    type: button-power
    parameters: {power: "on"}
    inputs:
      button: [{device: "26", endpoint: 1}]
      targets:
        - {device: "13", endpoint: 1}
        - {device: "14", endpoint: 1}
```

Use a unique, stable ID of 1–96 letters, digits, underscores or hyphens
starting with a letter or digit. The ID identifies the instance in history
and saved pauses. The optional name appears in the browser.

Each key under `inputs` names a role declared by the definition. Omit a
role to leave it unbound. Use a list even for a single endpoint. A selector
can be a node ID or an exact, unique device label. A label stays pinned to
its first resolved node until restart. The browser uses node IDs for new
selections.

Use `matterctl device inspect 26` and `matterctl event watch --device 26`
to find the endpoint for each gesture. Add a second instance with its own
ID and `power: "off"` to switch off.

## Migrate saved bindings

1. Back up `config.yaml`, the definitions and the
   [state directory](inspect-activity.md#storage-and-backup). Keep the
   existing `automations` list in place for the first start.
2. Run `task install` for the installed service or start the updated
   `matterctl serve` with the original paths. With the default paths, the service
   joins instances and assignments by ID and writes `automations.yaml`
   beside `history.db`. It keeps `bindings.yaml` intact for rollback.
   If both files exist, only `automations.yaml` is read.
   Instances without assignments stay unbound. Leftover assignments with no
   instance remain inactive under `unassigned`. CLI previews never migrate files.
3. Verify the instances and endpoints on **Automations**. Remove the old
   top-level `automations` list from `config.yaml`. Keep the singular
   `automation` section for directory or automation file overrides.
   An unchanged legacy list can stay mounted during the upgrade. Conflicting
   entries prevent startup until reconciled.

Explicit paths stay in use. The old `automation.bindings` key,
`--automation.bindings` flag and `MATTERCTL_AUTOMATION_BINDINGS` variable
remain supported. When converting an explicitly selected endpoint-only
file in place, the service saves its original contents with a
`.pre-instances` suffix. Keep the same path when switching to
`automation.path`.

For older configurations that already contain inline `inputs`, move the whole
`automations` list to `automations.yaml` and wrap single endpoints in lists as
above. Keep the installed file at `/var/lib/matterctl/automations.yaml` with
owner `65532:65532` and mode `0600`.

For a new setup, `task automation:example` copies definitions into an empty
configuration directory. Create instances in the browser or see the
[example configuration](../../examples/config.yaml) and its
[automations](../../examples/automations.yaml). The combined example has
[its own automation file](../../examples/combined-automations.yaml).

| Behaviour | Definition and bindings |
| --- | --- |
| Two buttons | [One automation](../../internal/automation/bilresa-two-button.star) handles both buttons. Hold On for 100% at 4000 K or Off for 1% at the warmest supported temperature. |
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

`check`, `watch` and `replay` read the local automation file. Use
`--automation.path`, `MATTERCTL_AUTOMATION_PATH` or the nested
`automation.path` configuration key to select a different path.
Relative paths in YAML resolve beside the configuration file. For a live
service on another machine, use `matterctl automation list --output json`
to see the current assignments.

```sh
task build
./bin/matterctl --config examples/config.yaml automation check
./bin/matterctl automation check
./bin/matterctl automation watch bedroom-lights
./bin/matterctl event watch --output json > events.ndjson
# Stop recording after pressing the button.
./bin/matterctl automation replay bedroom-lights events.ndjson --output json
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
