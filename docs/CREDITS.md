# Credits and licence log

## Who made this

The idea, the decisions and the trials on real devices are by [kothawoc](https://github.com/kothawoc). The code that joins all the projects below, the window, the
translations and the guides were written by [Claude](https://claude.com/product/claude-code), an AI model by [Anthropic](https://www.anthropic.com). Nearly all the hard parts are the work of the
people listed here.

**No third-party code has been copied into our own files. Several libraries are included with small
changes (see the code log).** This lists what is used, what has been checked and how it is expected to be used. Licences were read from each project's own files on 2026-12-30.

## In use

Licence texts are in `LICENSES/`. Run `make licenses` after changing dependencies.

| Project | Licence | Copyright | Used for | Version |
|---|---|---|---|---|
| [go-arti](https://github.com/bounce-chat/go-arti) | MIT | 2026 Hayden Parker | Tor (`transport/tor`) | [276c07a983](https://github.com/bounce-chat/go-arti/tree/276c07a983156ac522a2494d4137cf3bcb89e088) with a change: see the code log |
| [gliderlabs/ssh](https://github.com/gliderlabs/ssh) | BSD-3-Clause | 2016 Glider Labs | Accepting SSH links (`link`) | [909fa952d4](https://github.com/gliderlabs/ssh/tree/909fa952d4e4cea072e860c61ecdd365764b4dce), newer than release 0.3.8 because we need its handshake timeout |
| [golang.org/x/crypto](https://cs.opensource.google/go/x/crypto) | BSD-3-Clause | 2009 The Go Authors | SSH protocol | v0.62.0 |
| [go-keyring](https://github.com/zalando/go-keyring) | MIT | 2016 Zalando SE | The system's key store (`vault`) | v0.2.9 |
| [godbus](https://github.com/godbus/dbus) | BSD-2-Clause | See `LICENSES/` | D-Bus: KWallet (`vault`), go-keyring, KDE's clipboard, the RemoteDesktop portal | v5.2.2 |
| [pulse](https://github.com/jfreymuth/pulse) | MIT | See `LICENSES/` | Recording and playing sound on Linux (`sound`) | v0.1.3 with changes: see the code log |
| [Pion Opus](https://github.com/pion/opus) | MIT | See `LICENSES/` | Compressing sound (`sound`) | v0.2.0 |
| [xgb](https://github.com/jezek/xgb) | BSD-3-Clause | See `LICENSES/` | Remote control on X11 (`remote`), the clipboard of GNOME (`clipboard`) | v1.1.1 |
| [libei](https://gitlab.freedesktop.org/libinput/libei) | MIT | 2020 Red Hat | Its protocol description, from which `remote/ei.go` was written; no code | 1.3.901 |
| [Wayland](https://gitlab.freedesktop.org/wayland/wayland), its [protocols](https://gitlab.freedesktop.org/wayland/wayland-protocols) and [those of wlroots](https://gitlab.freedesktop.org/wlroots/wlr-protocols) | MIT, and HPND for data control | See the files there | The protocol descriptions, for `clipboard/wayland.go`; no code | |
| [xorgproto](https://gitlab.freedesktop.org/xorg/proto/xorgproto) | MIT (X11) | The Open Group, Digital | The table in `remote/keysyms.go`, made from `keysymdef.h` | as in Debian 13 |
| [golang.org/x/net](https://cs.opensource.google/go/x/net) | BSD-3-Clause | 2009 The Go Authors | WebDAV access to files (`dav`) | See `go.mod` |
| [go-nntp](https://github.com/kothawoc/go-nntp) | MIT | 2015 Simon Schmidt; 2012-2014 Dustin Sallings | NNTP for newsreaders (`nntp`) | With changes: see the code log |
| [bbolt](https://github.com/etcd-io/bbolt) | MIT | 2013 Ben Johnson | mox's database, and encrypting it (`mail/moxserver`) | With changes: see the code log |
| [gofrs/flock](https://github.com/gofrs/flock) | BSD-3-Clause | See `LICENSES/` | Locking a profile | v0.13.0 |
| [fsnotify](https://github.com/fsnotify/fsnotify) | BSD-3-Clause | See `LICENSES/` | Noticing file changes (`filesync`) | v1.10.1 |
| [go-webdav](https://github.com/emersion/go-webdav) | MIT | 2020 Simon Ser | CalDAV and CardDAV protocol (`dav`) | [14ed67689d](https://github.com/emersion/go-webdav/tree/14ed67689d7e2fe610c3612f852f66f71c6e84b7), release 0.8.2 |
| [go-ical](https://github.com/emersion/go-ical) | MIT | 2020 Simon Ser | Reading and writing events, todos and notes (`dav`, `pim`) | [a50ced66ec](https://github.com/emersion/go-ical/tree/a50ced66ec1045e81d5cf2c317cb58922efb888c) |
| [go-vcard](https://github.com/emersion/go-vcard) | MIT | 2017 emersion | Reading and writing contacts (`dav`, `pim`) | [3f59d540ed](https://github.com/emersion/go-vcard/tree/3f59d540edef42a9cdc14301fae19a6f48a3aa61), with a fix: see the code log |
| [diff3](https://github.com/epiclabs-io/diff3) | MIT | 2024 epic labs | Merging long text (`pim`) | [3b1669897f](https://github.com/epiclabs-io/diff3/tree/3b1669897fb1aa7c1fb2699a3c6a45bbb46e9ec1) |
| [glauth/ldap](https://github.com/glauth/ldap) | BSD-3-Clause | 2012 The Go Authors | LDAP protocol (`ldap`) | [a3afdd19db](https://github.com/glauth/ldap/tree/a3afdd19db09), with a fix: see the code log |
| [mox](https://github.com/mjl-/mox) | MIT, with parts under MPL-2.0 | 2021 Mechiel Lukkien | Local IMAP server and its message store (`mail/moxserver`) | [774d3e0521](https://github.com/mjl-/mox/tree/774d3e0521c70a2298412cb9204decfcd95e58f2), with changes: see the code log |
| [bstore](https://github.com/mjl-/bstore) | MIT | 2022 Mechiel Lukkien | Reading and changing mox's database (`mail/moxserver`) | v0.0.12 |
| [go-imap](https://github.com/emersion/go-imap) | MIT | 2013 The Go-IMAP Authors; 2016 Proton Technologies AG; 2023 Simon Ser | Fetching mail (`mail/fetch`), and tests. Its server is the fallback for mox | [f882fa5249](https://github.com/emersion/go-imap/tree/f882fa52492f44fbc6a1e8986432f3d8b5f25257) |
| [go-pop3](https://github.com/knadh/go-pop3) | MIT | 2021, Kailash Nadh | Fetching mail over POP3 (`mail/fetch`) | v1.0.2 |
| [go-smtp](https://github.com/emersion/go-smtp) | MIT | 2010 The Go Authors; 2014 Gleez Technologies; 2016 emersion; 2016 Proton Technologies AG | Accepting and sending mail (`mail/send`) | v0.26.0 |
| [go-msgauth](https://github.com/emersion/go-msgauth) | MIT | 2017 emersion | Mail signatures in DKIM format (`mail/sign`) | v0.7.3 |
| [goldmark](https://github.com/yuin/goldmark) | MIT | 2019 Yusuke Inuzuka | Reading Markdown in posts and messages (`markdown`) | v1.7.17 |
| [Pion WebRTC](https://github.com/pion/webrtc) and the other Pion libraries it uses | MIT | 2026 The Pion community | Direct paths between devices (`direct`) | v4.2.32 |
| [libvpx](https://chromium.googlesource.com/webm/libvpx) | BSD-3-Clause, with a patent grant | 2010 The WebM Project authors | Compressing pictures of a screen (`screen/vp8`) | from the system; v1.17.0 for Android |
| [libxkbcommon](https://xkbcommon.org) | MIT | 2008, 2009 Dan Nicholson; Ran Benita, Daniel Stone and others | What keys type on this keyboard (`remote/xkb`), in the desktop application | from the system |
| [PipeWire](https://gitlab.freedesktop.org/pipewire/pipewire) | MIT (its ALSA plugins, not used here, LGPL-2.1+) | 2018 Wim Taymans and others | Pictures of the screen on Wayland (`screen/pipewire`), optional | from the system |
| [always-online-stun](https://github.com/pradt2/always-online-stun) | MIT | 2021 pradt2 | The list of open STUN servers (`direct/stun.txt`) | 2026-12-31 |
| [go-qrcode](https://github.com/skip2/go-qrcode) | MIT | 2014 Tom Harwood | Pairing codes (`app`, `cmd/kothawoc`) | [da1b656868](https://github.com/skip2/go-qrcode/tree/da1b6568686e89143e94f980a98bc2dbd5537f13) |
| [Qt 6](https://www.qt.io) | LGPL-3.0, as shared libraries. The Android package also has [AndroidX](https://developer.android.com/jetpack/androidx) (Apache-2.0) and [FFmpeg](https://ffmpeg.org) (LGPL-2.1), which Qt uses, and [libc++](https://libcxx.llvm.org) (Apache-2.0 with the LLVM exception) | The Qt Company and others | The graphical application (`src/gui`) only. Not in the core or the command line | 6.8.2, from the system |
| [ZXing-C++](https://github.com/zxing-cpp/zxing-cpp) | Apache-2.0 | ZXing authors; Nu-book Inc.; Axel Waggershauser and others | Reading QR codes (`src/gui/scanner.cpp`), optional | 2.3.0, from the system |
| [AppImage's runtime](https://github.com/AppImage/type2-runtime) | MIT, with libfuse (LGPL-2.1), squashfuse, musl, zlib and zstd in it | 2004-23 probonopd | Starting the AppImage | 20251108 |
| [ICU](https://icu.unicode.org) and [xcb-util](https://gitlab.freedesktop.org/xorg/lib) | Unicode licence; MIT (X11) | See `LICENSES/` | Used by Qt, in the AppImage only | 73.2; as in Ubuntu 22.04 |
| [aqtinstall](https://github.com/miurahr/aqtinstall) | MIT | See the project | Fetching Qt while building the AppImage. Nothing of it is in there | 3.3.0 |
| [golang.org/x/term](https://cs.opensource.google/go/x/term) | BSD-3-Clause | 2009 The Go Authors | Asking for a password | See `go.mod` |

Indirect: [uuid](https://github.com/google/uuid) (BSD-3-Clause) and [anet](https://github.com/wlynxg/anet) (BSD-3-Clause), both through Pion,
[go-shlex](https://github.com/anmitsu/go-shlex) (MIT, through gliderlabs/ssh), [rrule-go](https://github.com/teambition/rrule-go) (MIT, through go-ical),
[asn1-ber](https://github.com/go-asn1-ber/asn1-ber) (MIT, through glauth/ldap), and [golang.org/x/sys](https://cs.opensource.google/go/x/sys) and
[golang.org/x/time](https://cs.opensource.google/go/x/time) (BSD-3-Clause). go-imap and go-pop3 bring in [go-message](https://github.com/emersion/go-message) and
[go-sasl](https://github.com/emersion/go-sasl) (MIT). mox brings in [xxhash](https://github.com/cespare/xxhash), [perks](https://github.com/beorn7/perks),
[sconf](https://github.com/mjl-/sconf) and [xfmt](https://github.com/mjl-/xfmt) (MIT), [adns](https://github.com/mjl-/adns),
[autocert](https://github.com/mjl-/autocert), [flate](https://github.com/mjl-/flate), [golang.org/x/text](https://cs.opensource.google/go/x/text) and
[protobuf](https://github.com/protocolbuffers/protobuf-go) (BSD-3-Clause), and the [Prometheus](https://github.com/prometheus/client_golang) client libraries and
[golang_protobuf_extensions](https://github.com/matttproud/golang_protobuf_extensions) (Apache-2.0). The only MPL-2.0 part of mox is the
[Public Suffix List](https://publicsuffix.org), a data file used unchanged. go-arti also links [Arti](https://gitlab.torproject.org/tpo/core/arti) and about 400 Rust
libraries. `LICENSES/rust.txt` lists them with their licences, all of them permissive but [option-ext](https://github.com/soc/option-ext) (see below). `make licenses` makes that file
again and stops if one comes with a licence that is not known to be fine.

## Expected to be used

| Project | Licence | Copyright | Intended use | Version checked | Status |
|---|---|---|---|---|---|
| [truststore](https://github.com/smallstep/truststore) | Apache-2.0 | 2018 The truststore Authors; 2018 The mkcert Authors | Trusting certificates for local programs | [0a81611e0d](https://github.com/smallstep/truststore/tree/0a81611e0d1699b823092f8f6aa737d95d609a95) | Not needed so far |

## Reference only

Used for ideas. Move to the code log below if any code is taken.

| Project | Licence | Copyright | Intended use | Version checked | Status |
|---|---|---|---|---|---|
| [hydroxide](https://codeberg.org/emersion/hydroxide) | MIT | 2017 emersion | Structure for mapping protocols to a store | [02b3b6c8af](https://codeberg.org/emersion/hydroxide/src/commit/02b3b6c8aff726d2404b6ed5f6ba1b7937e1f30e) | Reference |
| [tokidoki](https://git.sr.ht/~sircmpwn/tokidoki) | MIT | 2022 Migadu-Mail GmbH | Structure of the CalDAV and CardDAV server (`dav`). No code copied | [8085f6878f](https://git.sr.ht/~sircmpwn/tokidoki/tree/8085f6878f950f4b18740ffea98b72c3800296f6) | Reference |
| [GLAuth](https://github.com/glauth/glauth) | MIT | 2018 Ned McClain & Ben Yanke & Chris Ravenscroft | Compared as an LDAP gateway; we use its library. No code copied | [a79491a1f4](https://github.com/glauth/glauth/tree/a79491a1f4a978734265f21b56085e47c9050bfd) | Reference |
| [authentik](https://github.com/goauthentik/authentik) | MIT, except `authentik/enterprise/` and `website/` | 2023 Jens Langhammer | Compared as an LDAP gateway (`internal/outpost/ldap/`). No code copied | [496079c214](https://github.com/goauthentik/authentik/tree/496079c21490d14785b66c6dcc2cfe42cbd6ceaa) | Reference |
| [mutagen](https://github.com/mutagen-io/mutagen) | MIT, except `sspl/` | 2016-present Docker, Inc | File scanning, safe writes, reconcile logic (`pkg/synchronization/core/`, `pkg/filesystem/`) | [6ccfeaaf4d](https://github.com/mutagen-io/mutagen/tree/6ccfeaaf4dfd261e59ef9aac56e3c157b62e605b) | Reference |
| [dtsync](https://github.com/aykevl/dtsync) | BSD-2-Clause | 2016, Ayke van Laethem | Version tracking across devices | [be7858c7dc](https://github.com/aykevl/dtsync/tree/be7858c7dc735c67f5511c59b773d682cab1c194) | Reference |
| [vdirsyncer](https://github.com/pimutils/vdirsyncer) | BSD-3-Clause | 2014-2020 by Markus Unterwaditzer & contributors | One-file-per-item layout | [f8328610e4](https://github.com/pimutils/vdirsyncer/tree/f8328610e458fbcdb92e20c14412911afc1d974c) | Reference |
| [mkcert](https://github.com/FiloSottile/mkcert) | BSD-3-Clause | 2018 The mkcert Authors | How to get local certificates trusted | [1c1dc4ed27](https://github.com/FiloSottile/mkcert/tree/1c1dc4ed27ed5936046b6398d39cab4d657a2d8e) | Reference |

## Parked

| Project | Licence | Copyright | Intended use | Version checked | Status |
|---|---|---|---|---|---|
| [kcd](https://github.com/bethropolis/kcd) | MIT | 2026 bethropolis | Clipboard and notifications, later | [19d6f96f3c](https://github.com/bethropolis/kcd/tree/19d6f96f3cd019a9e23f3dfb8323dc9fa72fb9fd) | Parked |
| [gldap](https://github.com/jimlambrt/gldap) | MIT | 2022 Jim Lambert | LDAP server, if glauth/ldap proves unsuitable | [8f791d94f5](https://github.com/jimlambrt/gldap/tree/8f791d94f5d2790fe09352ee834506ed07e6c099) | Parked |
| [zeroconf](https://github.com/libp2p/zeroconf) | MIT | 2016 Stefan Smarzly; 2014 Oleksandr Lobunets | Finding devices on the LAN | [d8a283ca8e](https://github.com/libp2p/zeroconf/tree/d8a283ca8ee6ed027dbb38b51b53a0a5b28977fd) | Parked |
| [gonnect](https://github.com/blennster/gonnect) | BSD-3-Clause | 2024 Emil Blennow | Clipboard, later | [ebb1a7081e](https://github.com/blennster/gonnect/tree/ebb1a7081ec4ac16732dec88ae0694d6620668ee) | Parked |
| [go-codepair](https://github.com/Totative/go-codepair) | Apache-2.0 | 2026 Damon Blais | Short typed pairing codes | [f4a6b5d607](https://github.com/Totative/go-codepair/tree/f4a6b5d60777de848c1e2c87f75da27a6ea6313a) | Parked |
| [go-cpace-ristretto255](https://github.com/FiloSottile/go-cpace-ristretto255) | BSD-3-Clause | 2019 Google LLC | Short typed pairing codes | [24d601e2e4](https://github.com/FiloSottile/go-cpace-ristretto255/tree/24d601e2e469f9754e5b9cc3cb5b484cf9695003) | Parked |
| [go-ds-crdt](https://github.com/ipfs/go-ds-crdt) | MIT or Apache-2.0 | 2020. Protocol Labs, Inc | Alternative sync layer | [1108fa07bc](https://github.com/ipfs/go-ds-crdt/tree/1108fa07bc2ee1ebb4d98f3741520e25d4154478) | Parked |

## Do not copy from

| Project | Licence | Note |
|---|---|---|
| [Mutagen `sspl/`](https://github.com/mutagen-io/mutagen/tree/master/sspl) | SSPL | The rest of Mutagen is MIT or otherwise non-copyleft. Check the comment at the top of every file used. |
| [jsync](https://github.com/marck1391/jsync) | GPL-3.0 | |
| [Syncthing](https://github.com/syncthing/syncthing) | MPL-2.0 | Copied files would stay MPL. Its relay server is MIT, but not the protocol library that it uses. `src/relay` was written from the [description of the protocol](https://docs.syncthing.net/specs/relay-v1.html), without their code. |
| [vjeantet/ldapserver](https://github.com/vjeantet/ldapserver) | Unclear | Sources disagree between MIT and GPL. |

## Indirect dependencies to watch

MPL-2.0 is accepted here. It covers only its own files, so this project's code stays MIT. Keep these files
unmodified, and tell people where to get their source in releases.

| Dependency | Licence | Comes from |
|---|---|---|
| [option-ext](https://github.com/soc/option-ext) (Rust) | MPL-2.0 | go-arti, through Arti |
| [Public Suffix List](https://publicsuffix.org) | MPL-2.0 | mox: used by `imapserver`, `store`, `dkim` and `smtpserver` |

Indirect Go dependencies of the projects not yet in use have not all been checked.

Folders in this file, such as `mail/fetch`, are in `src/`.

## Code log

Add a row whenever code is copied or adapted.

| Our file | Source file and commit | Licence | What changed | Date |
|---|---|---|---|---|
| `third_party/go-vcard/` | All of [go-vcard 3f59d540ed](https://github.com/emersion/go-vcard/tree/3f59d540edef42a9cdc14301fae19a6f48a3aa61) | MIT | Added `original.go` and its test, and calls to it in `card.go`, `decoder.go` and `encoder.go`, so that unchanged fields are written exactly as they were read. `original.go` also reads and writes fields with several values. `encoder.go` no longer escapes `\;` twice, or anything in `data:` addresses, and quotes parameters with `;` or `:`. `decoder.go` no longer drops lines with several quoted parameters, or with backslashes in them. Two tests adjusted for this; `go.mod` needs Go 1.21 | 2026-12-30 |
| `third_party/glauth-ldap/` | [glauth/ldap a3afdd19db](https://github.com/glauth/ldap/tree/a3afdd19db09), without `examples/` | BSD-3-Clause | `search.go`, `server_search.go`, `server.go`: searches also get the filter as it was received, and can give a result code without closing the connection. `ldap.go`: requests to add an entry can be read. `ldap.go`, `server_modify.go`: so can those to rename one | 2026-12-30 |
| `third_party/mox/` | The packages we use of [mox 774d3e0521](https://github.com/mjl-/mox/tree/774d3e0521c70a2298412cb9204decfcd95e58f2), without tests | MIT; `publicsuffix/` data MPL-2.0 | Added `store/messagefiles.go`, `store/memfile_*.go` and `imapserver/serveconn.go`. Calls to them in `store/account.go`, `msgreader.go`, `tmp.go`, `cleanuptemp.go` and `imapserver/server.go`, so that message files can be kept elsewhere and connections come from us | 2026-12-31 |
| `third_party/go-nntp/` | [kothawoc/go-nntp](https://github.com/kothawoc/go-nntp), without `client/` and `examples/` | MIT | `server/`: ranges, single overviews, article numbers, `NEXT`/`LAST`, `NEWGROUPS`, logging in, empty lists and folded header fields follow RFC 3977 and 4643; subjects are listed without reading whole posts; nothing is answered before login, and what one command may send is limited; `IHAVE` only if the backend has it; passwords are not logged | 2026-12-31 |
| `third_party/go-arti/` | [go-arti](https://github.com/bounce-chat/go-arti/tree/276c07a983156ac522a2494d4137cf3bcb89e088) | MIT | Asks Arti for events less often when there are none, for the battery (`internal/arti/client.go`) | 2027-01-01 |
| `third_party/pulse/` | [pulse v0.1.3](https://github.com/jfreymuth/pulse/tree/v0.1.3), without tests and examples | MIT | Fixed waiting for ever, a panic and data races when the server stops (`client.go`, `playback.go`, `record.go`, `proto/client.go`) | 2026-12-31 |
| `third_party/bbolt/` | [bbolt v1.3.13](https://github.com/etcd-io/bbolt/tree/v1.3.13), without tests and commands | MIT | Added `encrypted*.go` and `convert.go`. `db.go` reads and maps the file through them; `tx.go` refuses backups of encrypted databases. `go.mod` needs `golang.org/x/crypto` | 2026-12-31 |

## Rules

1. Record the source here in the same commit that adds the code.
2. Keep the original copyright and licence notice at the top of the copied file.
3. Put the full licence text in `LICENSES/`, and include it in releases.
4. Apache-2.0 code also needs its `NOTICE` file, if any, and a note of what was changed.
5. Check the licence again at the exact version being used.
