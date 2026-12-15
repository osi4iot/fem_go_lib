#!/bin/sh
# Makes femgo.gid.zip: the problemtype with femgo built for Windows, Linux and macOS in its folder exec, for those who
# do not have Go. Run it from any folder; the zip is left in gid/.
set -e
here=$(cd "$(dirname "$0")" && pwd)
out=$(mktemp -d)
cp -R "$here/femgo.gid" "$out/"
mkdir -p "$out/femgo.gid/exec"
for target in windows/amd64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*}
	arch=${target#*/}
	name="femgo-$os-$arch"
	[ "$os" = windows ] && name="$name.exe"
	(cd "$here/.." && CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -o "$out/femgo.gid/exec/$name" ./cmd/femgo)
done
rm -f "$here/femgo.gid.zip"
(cd "$out" && zip -qr "$here/femgo.gid.zip" femgo.gid)
rm -rf "$out"
echo "$here/femgo.gid.zip"
