# Inspect household activity and manage automations

Open `http://localhost:8081/history` on the host, or use the host's LAN
address. The timeline starts with meaningful activity across the house from
the last seven days. Use the time, device, automation, kind, and outcome
filters to narrow it. Leave the time fields blank to use the seven-day
default. Select **Older entries** to page backward; records are not
automatically deleted. The open page checks for new records every few seconds.

The timeline includes changed Matter state, Switch actions, manual matterctl
controls, automation decisions and outcomes, file status changes, and known
observation gaps. Expand an entry for its IDs and details. **Show related run**
shows the rule decision and action results with the same run ID. A device
filter includes automation runs that use the device as a trigger or target.

If Den Light unexpectedly switches off while someone is still in the room,
find the light state change and nearby presence-sensor report. Check whether
the rule planned an off action and whether Matter reported the requested
state. A confirmation is a read of reported Matter state, not proof of the
physical light. An absent sensor record is not proof that the sensor saw no
one: a connection or recording gap may have hidden events. Arbitrary
Starlark conditions are not explained beyond a rule planning no actions.

Open [Automations](http://localhost:8081/automations) to see the configured
triggers and targets, including endpoints that have never fired. A degraded
instance still has usable bindings. A failed instance cannot run. Check each
binding for missing devices, unsupported capabilities or offline endpoints.
The page refreshes every five seconds. Follow a device link to see its
details or **History** to see events for that instance. Device details also
link back to the automations that use the device.

## Add an automation

1. Select **Add automation**. Enter a name and review the suggested ID.
   The ID must be unique and stays with the instance in history.
2. Choose a type and fill in its parameters. For custom definitions, use
   numbers, `true`, `false` or text. Quote numeric text to keep it a string.
3. Select **Choose endpoints**. For each trigger and target, choose the
   device first. If it has just one compatible endpoint, the editor selects
   it for you. Otherwise choose the endpoint. You can leave roles unbound.
4. Select **Create automation**. The new card shows its status. A fully
   configured instance can respond to the next trigger immediately.
   **Back** returns to the details. **Cancel** or Escape discards the draft.

## Edit bindings

1. On **Automations**, select **Edit bindings** for the instance.
2. Choose a device and endpoint for each role you want to change. Use
   **Add target** to control more than one light. Use **Remove** to drop
   individual rows.
3. To disconnect a role, select **Unbound** on its remaining row.
4. Choose **Save bindings**. Changes apply to future triggers and survive
   restarts. A command already sent may finish. **Cancel** or Escape
   discards the draft.

The editor uses the device inventory when you open the picker. You can
select compatible **Offline** devices. The service skips offline targets
and ignores offline triggers until they reconnect. Expand **Incompatible
devices** under a role to see which capabilities a device lacks.

A saved selection replaces the whole list for that role. Other roles keep
their existing mappings. New selections use node IDs, so renaming a device
doesn't change the selection. To change saved parameters, stop the service,
edit [`automations.yaml`](preview-automations.md) and restart.

## Pause and resume

**Pause** stops future actions for one instance. Inputs continue to update
and an action already sent may finish. **Resume** waits for new triggers.
Pause state survives restart and display-name changes. It belongs to the
instance ID, so avoid reusing IDs for different behaviours.

The CLI uses the same service API:

```sh
matterctl history list
matterctl history list --device 1 --since 2026-11-09T00:00:00Z
matterctl history list --automation den-presence --outcome failed
matterctl history list --before 1234 --output json
matterctl history inspect 1234
matterctl history follow
matterctl automation list
matterctl automation pause den-presence
matterctl automation resume den-presence
```

`history list` prints 50 entries per page by default and shows the cursor
for older entries. Use `--since` to reach older records. `history follow`
prints records added after it starts. The CLI can run on another LAN machine
with `--server.url`; it does not open the history database itself.

## Storage and backup

Local runs use `$XDG_STATE_HOME/matterctl/history.db` (normally
`~/.local/state/matterctl/history.db`). The installed service uses
`/var/lib/matterctl/history.db` in a writable Podman mount. There is no
automatic age or size limit. Check free disk space as the household history
grows.

For a consistent host backup, stop `matterctl.service`, copy the whole
`/var/lib/matterctl` directory, then start the service again. Restore that
directory with ownership `65532:65532` before starting the service. Instance
pause state lives in the same database. Instances and endpoint assignments live in
`automations.yaml` beside the database. The service creates that file on the
first save. Include it in backups. Without it, a migrated setup has no saved instances.
Stop the service before editing this file by hand so a browser save cannot
overwrite your changes.

```sh
sudo systemctl stop matterctl.service
sudo cp -a /var/lib/matterctl /path/to/your/backup/
sudo systemctl start matterctl.service
```

Stopping the service pauses local automation during the backup. A database
write failure after startup does not stop already loaded automations; the
history view reports degraded recording and later marks a gap. If persisted
pause state cannot be read at startup, automations stay inactive until the
database is repaired.
