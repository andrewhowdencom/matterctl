# Configure and preview automations

A definition describes behaviour. Each entry under `automations` in
`$XDG_CONFIG_HOME/matterctl/config.yaml` (usually
`~/.config/matterctl/config.yaml`) binds that behaviour to your endpoints.
Edit the configuration and restart the service to apply changes.

## Bind a button

This complete example needs no script. A short release on endpoint 1 of
node 26 switches on both targets. Use your own node IDs and endpoints.

```yaml
automations:
  - id: bedroom-on
    name: Bedroom on
    type: button-power
    inputs:
      button: {device: 26, endpoint: 1}
      targets:
        - {device: Bedroom Light, endpoint: 1}
        - {device: 14, endpoint: 1}
    parameters:
      power: "on"
```

Use `matterctl device list`, `matterctl device inspect 26` and
`matterctl event watch --device 26` to identify the endpoints. Press each
button and check which endpoint reports the gesture. Add a second instance
with its own ID, the other button endpoint and `power: "off"` to switch off.

- **id** identifies the instance in history and saved pauses. Use a unique
  stable ID of 1–96 letters, digits, underscores or hyphens starting with
  a letter or digit. Changing it creates a new identity.
- **name** is optional and appears in the browser. It defaults to the ID.
- **type** selects the built-in `button-power` or the base name of a
  Starlark file without `.star`. Only configured definitions run.
- **inputs** supplies individual endpoints or nonempty lists. A device is
  a numeric node ID or an exact, unique Matter node label. A label stays
  pinned to the first resolved node until restart. Use IDs to keep identity
  across restarts. Update the configuration after replacing a node.
- **parameters** supplies values specific to that behaviour. A definition
  decides which events to subscribe to.

## Migrate saved rules

Back up your existing configuration and scripts. Previously, every
`.star` file registered rules at startup. Move each household-specific
device selection and endpoint number into `config.yaml`. The old `device()`
function is no longer available. Existing history keeps the old filenames.
Before switching over, check for paused files and omit their instances
until you want to enable them. File pauses do not transfer to new IDs.

For a new setup, `task automation:example` copies the example definitions
and configuration. For an existing setup, merge the relevant entries from
[config.yaml](../../examples/config.yaml) and copy the matching definitions
to `~/.config/matterctl/automations/`. Replace the sample selectors.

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

```sh
task build
./bin/matterctl --config examples/config.yaml --automation.directory examples automation check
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
