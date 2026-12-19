# Remove a device from this controller

Use this when a device has been factory-reset and its old Matter entry is still
in matterctl. The device can be offline, but matterctl must show **Live**.

1. Select the old device on the **Devices** page. Choose **Remove** beside
   the device name, above its controls.
2. In the confirmation dialog, check the name and node ID, then choose
   **Remove**. Removing a bridge removes all the devices it exposes to matterctl.
3. Once the device is gone, use **Add device**. For a factory-reset Thread
   device, [pair with its setup code](commission-device.md). If you have already set the
   device back up in Google Home, obtain a [fresh sharing code](commission-device.md)
   there. The old sharing code is not reused.

To remove it from a terminal instead:

```sh
matterctl device list
matterctl device remove "Den Light"
```

You can use the node ID in place of its name. For scripts, use
`--skip-confirmation` with an explicit target.

Removal does not factory-reset the device or remove it from Google Home. If
Matter Server can't reach the device, only its own record is removed; a device
that was merely unplugged can still remember the old fabric. If removal can't
be confirmed, check **Devices** or `matterctl device list` before trying again.

Automations using the old node may stop. Removal does not delete or update rules.
Re-adding the device does not reconnect those rules automatically.
