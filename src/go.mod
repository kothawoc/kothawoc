module kothawoc

go 1.26.0

// The newest, for its security fixes.
toolchain go1.26.12

replace github.com/bounce-chat/go-arti => ../third_party/go-arti

require (
	github.com/bounce-chat/go-arti v0.0.0-00010101000000-000000000000
	github.com/emersion/go-ical v0.0.0-20261223184706-a50ced66ec10
	github.com/emersion/go-imap/v2 v2.0.0-beta.10.0.20261227115829-f882fa52492f
	github.com/emersion/go-message v0.18.2
	github.com/emersion/go-msgauth v0.7.3
	github.com/emersion/go-sasl v0.0.0-20241020182733-b788ff22d5a6
	github.com/emersion/go-smtp v0.26.0
	github.com/emersion/go-vcard v0.1.0
	github.com/emersion/go-webdav v0.8.2
	github.com/epiclabs-io/diff3 v0.0.0-20260520111523-3b1669897fb1
	github.com/fsnotify/fsnotify v1.10.1
	github.com/glauth/ldap v0.0.0-20261226211036-a3afdd19db09
	github.com/gliderlabs/ssh v0.3.9-0.20250127223818-909fa952d4e4
	github.com/go-asn1-ber/asn1-ber v1.5.5
	github.com/godbus/dbus/v5 v5.2.2
	github.com/gofrs/flock v0.13.0
	github.com/jezek/xgb v1.1.1
	github.com/jfreymuth/pulse v0.1.3
	github.com/knadh/go-pop3 v1.0.2
	github.com/mjl-/mox v0.0.19-0.20261224171911-774d3e0521c7
	github.com/pion/opus v0.2.0
	github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e
	github.com/zalando/go-keyring v0.2.9
	go.etcd.io/bbolt v1.3.13
	golang.org/x/crypto v0.62.0
	golang.org/x/net v0.65.0
	golang.org/x/sys v0.51.0
	golang.org/x/term v0.49.0
	golang.org/x/text v0.45.0
	xmjl.nl/bstore v0.0.12
)

require (
	github.com/pion/datachannel v1.6.4
	github.com/pion/ice/v4 v4.4.11
	github.com/pion/turn/v5 v5.1.5
	github.com/pion/webrtc/v4 v4.2.32
	github.com/yuin/goldmark v1.7.17
)

require (
	github.com/google/uuid v1.6.0 // indirect
	github.com/pion/dtls/v3 v3.1.16 // indirect
	github.com/pion/interceptor v0.1.53 // indirect
	github.com/pion/logging v0.2.4 // indirect
	github.com/pion/mdns/v2 v2.2.2 // indirect
	github.com/pion/randutil v0.1.0 // indirect
	github.com/pion/rtcp v1.2.21 // indirect
	github.com/pion/rtp v1.10.6 // indirect
	github.com/pion/sctp v1.12.4 // indirect
	github.com/pion/sdp/v3 v3.0.20 // indirect
	github.com/pion/srtp/v3 v3.1.3 // indirect
	github.com/pion/stun/v4 v4.0.1 // indirect
	github.com/pion/transport/v5 v5.1.7 // indirect
	github.com/wlynxg/anet v0.0.5 // indirect
	golang.org/x/time v0.14.0 // indirect
)

require (
	github.com/anmitsu/go-shlex v0.0.0-20200514113438-38f4b401e2be // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/cespare/xxhash/v2 v2.2.0 // indirect
	github.com/danieljoos/wincred v1.2.3 // indirect
	github.com/kothawoc/go-nntp v0.0.0-00010101000000-000000000000
	github.com/matttproud/golang_protobuf_extensions/v2 v2.0.0 // indirect
	github.com/mjl-/adns v0.0.0-20260809141028-22f885debe71 // indirect
	github.com/mjl-/autocert v0.0.0-20260807073006-86291c3fc55e // indirect
	github.com/mjl-/flate v0.0.0-20250221133712-6372d09eb978 // indirect
	github.com/prometheus/client_golang v1.18.0 // indirect
	github.com/prometheus/client_model v0.5.0 // indirect
	github.com/prometheus/common v0.45.0 // indirect
	github.com/prometheus/procfs v0.12.0 // indirect
	github.com/teambition/rrule-go v1.8.2
	google.golang.org/protobuf v1.36.12 // indirect
	xmjl.nl/sconf v0.0.10 // indirect
	xmjl.nl/xfmt v0.0.3 // indirect
)

replace github.com/emersion/go-vcard => ../third_party/go-vcard

replace github.com/glauth/ldap => ../third_party/glauth-ldap

replace github.com/mjl-/mox => ../third_party/mox

replace go.etcd.io/bbolt => ../third_party/bbolt

// With fixes for races.
replace github.com/jfreymuth/pulse => ../third_party/pulse

replace github.com/kothawoc/go-nntp => ../third_party/go-nntp
