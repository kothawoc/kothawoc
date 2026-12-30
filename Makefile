# make        build bin/selfgroup
# make test   run the tests
# make tor    build the Tor library (first time only; needs Rust, about 1 GB
#             of temporary space and several minutes)

ARTI := third_party/go-arti
LIB  := $(ARTI)/lib/$(shell go env GOOS)_$(shell go env GOARCH)/libarti_ffi.a

.PHONY: build test tor licenses
build: $(LIB)
	go build -trimpath -o bin/selfgroup ./cmd/selfgroup

test: $(LIB)
	go vet ./...
	go test -race ./...

tor $(LIB):
	git submodule update --init $(ARTI)
	$(MAKE) -C $(ARTI) lib

# Copy the licence of every Go module that is linked in.
licenses:
	@go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/selfgroup | sort -u | \
	while read -r path dir; do \
	    f=$$(ls "$$dir"/LICENSE* "$$dir"/COPYING* 2>/dev/null | head -1); \
	    [ -n "$$f" ] || { echo "no licence file: $$path"; exit 1; }; \
	    install -m 644 "$$f" "LICENSES/$$(echo $$path | tr / _).txt"; echo "$$path"; \
	done
