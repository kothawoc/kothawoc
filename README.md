# selfgroup (working name)

Private, peer-to-peer syncing between your own devices, with no central server.

**Early version.** Devices can trust each other, link over Tor or TCP, and ping. Nothing is synced yet.
See `docs/phase-1-design.md` for the plan and `docs/CREDITS.md` for the projects this builds on.

## Build

Needs Go, a C compiler and Rust. The first build compiles Tor and takes several minutes.

    git submodule update --init
    make
    make test

## Link two devices

On each device, show its key:

    bin/selfgroup id

On each device, trust the other one, using the key line it showed:

    bin/selfgroup trust 'ssh-ed25519 AAAA...' laptop

Then on both:

    bin/selfgroup run

The first start over Tor can take several minutes, and each link often takes 30 seconds or more. "Not reachable yet" is
normal while the other device is starting; it keeps trying. Look for `ping answered` in the output.

To try two devices on one machine, give each its own folder with `-profile`:

    bin/selfgroup -profile profiles/a id
    bin/selfgroup -profile profiles/b id

## Files in a profile

| File | Contents |
|---|---|
| `device_key` | This device's private key, unencrypted. Never copy it to another device. |
| `trusted_devices` | One trusted key per line, with a name. Removing a line stops new links from that device; restart to end a current one. |
| `tor/` | Tor's own state |

## Licence

MIT. Libraries keep their own licences; see `LICENSES/`.
