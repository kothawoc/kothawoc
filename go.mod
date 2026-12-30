module selfgroup

go 1.26.0

replace github.com/bounce-chat/go-arti => ./third_party/go-arti

require (
	github.com/bounce-chat/go-arti v0.0.0-00010101000000-000000000000
	github.com/fsnotify/fsnotify v1.10.1
	github.com/gliderlabs/ssh v0.3.9-0.20250127223818-909fa952d4e4
	github.com/gofrs/flock v0.13.0
	golang.org/x/crypto v0.62.0
)

require (
	github.com/anmitsu/go-shlex v0.0.0-20200514113438-38f4b401e2be // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)
