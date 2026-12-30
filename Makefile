# make        build bin/selfgroup
# make app    build bin/selfgroup-app, the graphical application. Needs the Qt 6
#             development files. QT_FLAGS is passed on to cmake
# make test   run the tests
# make tor    build the Tor library (first time only; needs Rust, about 1 GB
#             of temporary space and several minutes)

ARTI := third_party/go-arti
LIB  := $(ARTI)/lib/$(shell go env GOOS)_$(shell go env GOARCH)/libarti_ffi.a

.PHONY: build app test tor licenses
build: $(LIB)
	go build -trimpath -o bin/selfgroup ./cmd/selfgroup

app: $(LIB)
	go build -trimpath -buildmode=c-shared -o bin/libselfgroup.so ./gui/core
	cmake -S gui -B bin/gui-build -DCMAKE_BUILD_TYPE=Release -DCORE_DIR=$(CURDIR)/bin $(QT_FLAGS)
	cmake --build bin/gui-build
	cp bin/gui-build/selfgroup-app bin/

test: $(LIB)
	go vet ./...
	go test -race ./...

tor $(LIB):
	git submodule update --init $(ARTI)
	$(MAKE) -C $(ARTI) lib

# Copy the licence of every Go module that is linked in.
licenses:
	@go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/selfgroup ./gui/core | sort -u | \
	while read -r path dir; do \
	    f=$$(ls "$$dir"/LICENSE* "$$dir"/COPYING* 2>/dev/null); \
	    [ -n "$$f" ] || { echo "no licence file: $$path"; exit 1; }; \
	    cat $$f > "LICENSES/$$(echo $$path | tr / _).txt"; echo "$$path"; \
	done
