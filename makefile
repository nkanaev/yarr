VERSION=$(shell git describe --exact-match --tags HEAD 2>/dev/null || echo bleeding)
GITHASH=$(shell git rev-parse --short=8 HEAD)

GO_TAGS    = sqlite_foreign_keys sqlite_json sqlite_fts5
GO_LDFLAGS = -s -w -X 'main.Version=$(VERSION)' -X 'main.GitHash=$(GITHASH)'

GO_FLAGS         = -tags "$(GO_TAGS)"     -ldflags="$(GO_LDFLAGS)"
GO_FLAGS_DEBUG   = -tags "$(GO_TAGS) debug"
GO_FLAGS_GUI     = -tags "$(GO_TAGS) gui" -ldflags="$(GO_LDFLAGS)"
GO_FLAGS_GUI_WIN = -tags "$(GO_TAGS) gui" -ldflags="$(GO_LDFLAGS) -H windowsgui"

export CGO_ENABLED=1

default: test host

# platform-specific files

etc/icon.icns: etc/icon_macos.png
	mkdir -p etc/icon.iconset
	sips -s format png --resampleWidth 1024 etc/icon_macos.png --out etc/icon.iconset/icon_512x512@2x.png
	sips -s format png --resampleWidth  512 etc/icon_macos.png --out etc/icon.iconset/icon_512x512.png
	sips -s format png --resampleWidth  256 etc/icon_macos.png --out etc/icon.iconset/icon_256x256.png
	sips -s format png --resampleWidth  128 etc/icon_macos.png --out etc/icon.iconset/icon_128x128.png
	sips -s format png --resampleWidth   64 etc/icon_macos.png --out etc/icon.iconset/icon_32x32@2x.png
	sips -s format png --resampleWidth   32 etc/icon_macos.png --out etc/icon.iconset/icon_32x32.png
	sips -s format png --resampleWidth   16 etc/icon_macos.png --out etc/icon.iconset/icon_16x16.png
	iconutil -c icns etc/icon.iconset -o etc/icon.icns

src/platform/versioninfo.rc:
	./etc/windows_versioninfo.sh -version "$(VERSION)" -outfile src/platform/versioninfo.rc
	windres -i src/platform/versioninfo.rc -O coff -o src/platform/versioninfo.syso

# build targets

assets:
	npm run build -- --minify

host: assets
	go build $(GO_FLAGS) -o out/yarr ./cmd/yarr

darwin_amd64: assets
	# cross-compilation not supported: CC="zig cc -target x86_64-macos-none"
	GOOS=darwin GOARCH=arm64 go build $(GO_FLAGS) -o out/$@/yarr ./cmd/yarr

darwin_arm64: assets
	# cross-compilation not supported: CC="zig cc -target aarch64-macos-none"
	GOOS=darwin GOARCH=arm64 go build $(GO_FLAGS) -o out/$@/yarr ./cmd/yarr

linux_amd64: assets
	CC="zig cc -target x86_64-linux-musl -O2 -g0" CGO_CFLAGS="-D_LARGEFILE64_SOURCE" GOOS=linux GOARCH=amd64 \
	go build $(GO_FLAGS) -o out/$@/yarr ./cmd/yarr

linux_arm64: assets
	CC="zig cc -target aarch64-linux-musl -O2 -g0" CGO_CFLAGS="-D_LARGEFILE64_SOURCE" GOOS=linux GOARCH=arm64 \
	go build $(GO_FLAGS) -o out/$@/yarr ./cmd/yarr

linux_armv7: assets
	CC="zig cc -target arm-linux-musleabihf -O2 -g0" CGO_CFLAGS="-D_LARGEFILE64_SOURCE" GOOS=linux GOARCH=arm GOARM=7 \
	go build $(GO_FLAGS) -o out/$@/yarr ./cmd/yarr

windows_amd64: assets
	CC="zig cc -target x86_64-windows-gnu" GOOS=windows GOARCH=amd64 go build $(GO_FLAGS) -o out/$@/yarr.exe ./cmd/yarr

windows_arm64: assets
	CC="zig cc -target aarch64-windows-gnu" GOOS=windows GOARCH=arm64 go build $(GO_FLAGS) -o out/$@/yarr.exe ./cmd/yarr

darwin_arm64_gui: assets etc/icon.icns
	GOOS=darwin GOARCH=arm64 go build $(GO_FLAGS_GUI) -o out/$@/yarr ./cmd/yarr
	./etc/macos_package.sh $(VERSION) etc/icon.icns out/$@/yarr out/$@

darwin_amd64_gui: assets etc/icon.icns
	GOOS=darwin GOARCH=amd64 go build $(GO_FLAGS_GUI) -o out/$@/yarr ./cmd/yarr
	./etc/macos_package.sh $(VERSION) etc/icon.icns out/$@/yarr out/$@

windows_amd64_gui: assets src/platform/versioninfo.rc
	GOOS=windows GOARCH=amd64 go build $(GO_FLAGS_GUI_WIN) -o out/$@/yarr.exe ./cmd/yarr

windows_arm64_gui: assets src/platform/versioninfo.rc
	GOOS=windows GOARCH=arm64 go build $(GO_FLAGS_GUI_WIN) -o out/$@/yarr.exe ./cmd/yarr

# builds with the tg2rss service compiled in (see ext-services.md);
# set a release version with e.g. `make host_tg2rss VERSION=1.0-ext`
TG2RSS_TAGS = $(GO_TAGS) tg2rss

host_tg2rss: assets
	go build -tags "$(TG2RSS_TAGS)" -ldflags="$(GO_LDFLAGS)" -o out/yarr ./cmd/yarr

android_arm64: assets
	CC="zig cc -target aarch64-linux-musl -O2 -g0" CGO_CFLAGS="-D_LARGEFILE64_SOURCE" GOOS=linux GOARCH=arm64 \
	go build -tags "$(TG2RSS_TAGS)" -ldflags="$(GO_LDFLAGS)" -o out/$@/yarr ./cmd/yarr

# ready-to-copy folder for the phone: binary + control script + example rules
android_dist: android_arm64
	cp etc/yarrctl.sh out/android_arm64/yarrctl.sh
	cp etc/tg2rss-rules.example.json out/android_arm64/rules.json
	chmod +x out/android_arm64/yarr out/android_arm64/yarrctl.sh

YARR_DB ?= local.db

serve: assets
	go run $(GO_FLAGS_DEBUG) ./cmd/yarr -db "$(YARR_DB)" -addr 127.0.0.1:7071

test: assets
	go test $(GO_FLAGS) ./...

.PHONY: \
	assets \
	host \
	darwin_amd64 darwin_amd64_gui \
	darwin_arm64 darwin_arm64_gui \
	windows_amd64 windows_amd64_gui \
	windows_arm64 windows_arm64_gui \
	host_tg2rss android_arm64 android_dist \
	serve serve_postgres test
