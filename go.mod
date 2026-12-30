module selfgroup

go 1.26.0

replace github.com/bounce-chat/go-arti => ./third_party/go-arti

require (
	github.com/bounce-chat/go-arti v0.0.0-00010101000000-000000000000
	github.com/emersion/go-ical v0.0.0-20261223184706-a50ced66ec10
	github.com/emersion/go-vcard v0.1.0
	github.com/emersion/go-webdav v0.8.2
	github.com/epiclabs-io/diff3 v0.0.0-20260520111523-3b1669897fb1
	github.com/fsnotify/fsnotify v1.10.1
	github.com/glauth/ldap v0.0.0-20261226211036-a3afdd19db09
	github.com/gliderlabs/ssh v0.3.9-0.20250127223818-909fa952d4e4
	github.com/go-asn1-ber/asn1-ber v1.5.5
	github.com/gofrs/flock v0.13.0
	golang.org/x/crypto v0.62.0
)

require (
	github.com/anmitsu/go-shlex v0.0.0-20200514113438-38f4b401e2be // indirect
	github.com/teambition/rrule-go v1.8.2 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace github.com/emersion/go-vcard => ./third_party/go-vcard

replace github.com/glauth/ldap => ./third_party/glauth-ldap
