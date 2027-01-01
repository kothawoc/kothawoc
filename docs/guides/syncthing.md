# Syncthing

Syncthing keeps folders the same on several devices. If it runs on your devices, it can use Kothawoc's links between them, also where they cannot
reach each other directly. Kothawoc is then a relay for it, but only between your own devices: no public relay is needed, and no open port.

On each device:

1. In Kothawoc, open **Settings**, and switch on **Syncthing between your devices** under **What this device does**.
2. In Syncthing, open Actions, Settings, Connections. Add this to Sync Protocol Listen Addresses, after a comma: `relay://127.0.0.1:22067`

On at least one of two devices, and better on both:

1. In Syncthing, choose the other device, and then Edit, Advanced.
2. Under Addresses, enter `dynamic, relay://127.0.0.1:22067`

The address is the same for every device. Kothawoc finds out which of them has the Syncthing that is wanted.

- Syncthing encrypts everything by itself, and checks whom it talks to. Kothawoc encrypts it once more, and cannot read it.
- Syncthing still uses a direct connection where it finds one.
- With `default` among the listen addresses, Syncthing also uses public relays. To use only this one, replace `default` with
  `tcp://0.0.0.0:22000, quic://0.0.0.0:22000`
- Through Tor it is slow: a few megabytes in a minute is normal. In the same network there is no such limit.
- After Kothawoc was restarted, Syncthing can take a minute or two to come back.
- Devices of friends cannot use it.
