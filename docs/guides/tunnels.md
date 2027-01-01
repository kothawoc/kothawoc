# Tunnels

A tunnel lets one of your devices use a program or server that only another one can reach. For example, the web page of your router or a printer at home, from a laptop elsewhere.

First, on the device that can reach it (the desktop, say):

1. Open **Settings**, and choose **Set up** under **Tunnels**.
2. Under **Others may reach, through this device**, enter what is allowed, and for which device.

Then, on the device that wants to use it (the laptop):

1. Open the same page. Under **From other devices, available here**, choose the desktop.
2. Enter the same port or address as there, and any free port here, such as 9000.
3. Open `http://127.0.0.1:9000`, or give that address to the program.

| To reach | Enter |
|---|---|
| A program on that device, port 8080 | `8080` |
| A printer in its network | `printer.lan:631` |
| UDP, such as for DNS | `udp:5353` |

Without the window, this is the same:

    personalsync tunnel allow 8080 laptop        # on the desktop
    personalsync tunnel add 9000 desktop 8080    # on the laptop

- Nothing is allowed unless you enter it. The list is not synced, so a device cannot give itself access to another.
- Whoever controls an allowed device can use that program as if they sat at yours. All programs on the device with the tunnel can use it, too.
- To end it, choose **Forbid** on the one side, or **Remove** on the other.
- Through Tor it is slow for anything large. In the same network there is no such limit.
