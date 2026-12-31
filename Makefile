# make         build bin/personalsync
# make app     build bin/personalsync-app, the graphical application. Needs the Qt 6
#              development files. QT_FLAGS is passed on to cmake
# make test    run the tests
# make tor     build the Tor library (first time only; needs Rust, about 1 GB
#              of temporary space and several minutes)
# make mirror  copy or update every repository that this uses, into mirrors/

ARTI := third_party/go-arti
LIB  := $(ARTI)/lib/$(shell go env GOOS)_$(shell go env GOARCH)/libarti_ffi.a
BIN  := $(CURDIR)/bin

.PHONY: build app test tor licenses mirror
build: $(LIB)
	cd src && go build -trimpath -o $(BIN)/personalsync ./cmd/personalsync

app: $(LIB)
	cd src && go build -trimpath -buildmode=c-shared -o $(BIN)/libpersonalsync.so ./gui/core
	cmake -S src/gui -B bin/gui-build -DCMAKE_BUILD_TYPE=Release -DCORE_DIR=$(BIN) $(QT_FLAGS)
	cmake --build bin/gui-build
	cp bin/gui-build/personalsync-app bin/

test: $(LIB)
	cd src && go vet ./... && go test -race ./...

tor $(LIB):
	git submodule update --init $(ARTI)
	$(MAKE) -C $(ARTI) lib

mirror:
	scripts/mirror.sh

# Copy the licence of every Go module that is linked in.
licenses:
	@cd src && go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/personalsync ./gui/core | sort -u | \
	while read -r path dir; do \
	    f=$$(ls "$$dir"/LICENSE* "$$dir"/COPYING* 2>/dev/null); \
	    [ -n "$$f" ] || { echo "no licence file: $$path"; exit 1; }; \
	    cat $$f > "../LICENSES/$$(echo $$path | tr / _).txt"; echo "$$path"; \
	done
