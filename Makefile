# make         build bin/personalsync
# make app     build bin/personalsync-app, the graphical application. Needs the Qt 6
#              development files. QT_FLAGS is passed on to cmake
# make test    run the tests
# make tor     build the Tor library (first time only; needs Rust, about 1 GB
#              of temporary space and several minutes)
# make install copy what was built to PREFIX, by default ~/.local, with a menu entry
#              and a systemd service that is not started. "make uninstall" undoes it
# make deb     make a Debian package of what was built
# make website  make the draft of the website, with pictures, in bin/website
# make mirror  copy or update every repository that this uses, into mirrors/

ARTI := third_party/go-arti
LIB  := $(ARTI)/lib/$(shell go env GOOS)_$(shell go env GOARCH)/libarti_ffi.a
BIN  := $(CURDIR)/bin

PREFIX ?= $(HOME)/.local

.PHONY: build app deb test tor licenses mirror sources install uninstall
# Showing the screen on Wayland needs PipeWire's headers. Without them it is left out.
TAGS := $(shell pkg-config --exists libpipewire-0.3 2>/dev/null && echo -tags pipewire)

build: $(LIB)
	cd src && go build -trimpath -buildmode=pie -o $(BIN)/personalsync ./cmd/personalsync

app: $(LIB)
	cd src && go build $(TAGS) -trimpath -buildmode=c-shared -o $(BIN)/libpersonalsync.so ./gui/core
	cmake -S src/gui -B bin/gui-build -DCMAKE_BUILD_TYPE=Release -DCORE_DIR=$(BIN) $(QT_FLAGS)
	cmake --build bin/gui-build
	cp bin/gui-build/personalsync-app bin/

test: $(LIB)
	cd src && go vet $(TAGS) ./... && go test $(TAGS) -race ./...

tor $(LIB):
	$(MAKE) -C $(ARTI) lib

TO := $(DESTDIR)$(PREFIX)
# The application is left out if it was not built.
install:
	@test -x bin/personalsync || { echo 'run "make" first, and "make app" for the application'; exit 1; }
	install -Dm755 bin/personalsync '$(TO)/lib/personalsync/personalsync'
	install -d '$(TO)/bin'
	ln -sfn ../lib/personalsync/personalsync '$(TO)/bin/personalsync'
	install -Dm644 README.md '$(TO)/share/doc/personalsync/README.md'
	install -Dm644 -t '$(TO)/share/doc/personalsync/LICENSES' LICENSE LICENSES/*
	install -d '$(TO)/share/systemd/user' '$(TO)/share/applications'
	sed 's|@BIN@|$(PREFIX)/bin|' src/packaging/personalsync.service >'$(TO)/share/systemd/user/personalsync.service'
	@if [ -x bin/personalsync-app ]; then set -ex; \
	install -Dm644 bin/libpersonalsync.so '$(TO)/lib/personalsync/libpersonalsync.so'; \
	install -m755 bin/personalsync-app '$(TO)/lib/personalsync/personalsync-app'; \
	ln -sfn ../lib/personalsync/personalsync-app '$(TO)/bin/personalsync-app'; \
	sed 's|@BIN@|$(PREFIX)/bin|' src/packaging/personalsync.desktop >'$(TO)/share/applications/personalsync.desktop'; \
	install -Dm644 src/packaging/personalsync.svg '$(TO)/share/icons/hicolor/scalable/apps/personalsync.svg'; fi

# Profiles, which are in other folders, stay.
uninstall:
	rm -rf '$(TO)/lib/personalsync' '$(TO)/share/doc/personalsync'
	rm -f '$(TO)/bin/personalsync' '$(TO)/bin/personalsync-app' '$(TO)/share/systemd/user/personalsync.service' \
	    '$(TO)/share/applications/personalsync.desktop' '$(TO)/share/icons/hicolor/scalable/apps/personalsync.svg'

deb: build app
	@scripts/deb.sh

mirror:
	scripts/mirror.sh

# What has to be offered beside the Android package, which has Qt and FFmpeg in it
# (LGPL): their source, from "make mirror", and how the package is built.
SOURCES := qt-ffmpeg-source-for-android
sources:
	@cd mirrors/qt-6.8.3 && for f in *.tar.xz; do \
	    case $$f in qt*) grep " $$f$$" md5sums.txt | md5sum -c --quiet - || exit 1;; esac; xz -t $$f || exit 1; done
	rm -rf bin/$(SOURCES) && mkdir -p bin/$(SOURCES)
	cp mirrors/qt-6.8.3/*.tar.xz scripts/android.sh scripts/qt-source.txt bin/$(SOURCES)
	mv bin/$(SOURCES)/qt-source.txt bin/$(SOURCES)/README.txt
	tar -C bin -cf bin/$(SOURCES).tar $(SOURCES) && rm -r bin/$(SOURCES)
	@ls -l bin/$(SOURCES).tar

# Copy the licence of every Go module that is linked in.
licenses:
	@cd src && go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/personalsync ./gui/core ./direct | sort -u | \
	while read -r path dir; do \
	    f=$$(find "$$dir/" -maxdepth 1 -type f -name "LICENSE*" -o -maxdepth 1 -type f -name "COPYING*"); \
	    [ -n "$$f" ] || { echo "no licence file: $$path"; exit 1; }; \
	    cat $$f > "../LICENSES/$$(echo $$path | tr / _).txt"; echo "$$path"; \
	done
	@cat "$$(go env GOROOT)/LICENSE" > LICENSES/go.txt
	@python3 scripts/rustlicenses.py $(ARTI)/rust/arti-ffi LICENSES/rust.txt | cut -d, -f1

# The draft of the website, in bin/website. NAME is what it calls the application.
.PHONY: website
website: app
	rm -rf bin/website bin/shots
	sh src/website/shots/screenshots.sh bin/shots
	cd src && go run ./website -name "$(or $(NAME),PersonalSync)" -guides ../docs/guides -shots ../bin/shots ../bin/website
