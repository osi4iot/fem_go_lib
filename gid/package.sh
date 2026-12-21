#!/bin/sh
# Makes the zips of the problemtype for those who do not have Go, one for each system, with femgo built for it in the
# folder femgo.gid/exec:
#   femgo.gid-<version>-windows-x64.zip   femgo-windows-amd64.exe
#   femgo.gid-<version>-linux-x64.zip     femgo-linux-amd64
#   femgo.gid-<version>-linux-arm64.zip   femgo-linux-arm64
#   femgo.gid-<version>-macos.zip         femgo-darwin-amd64 (Intel) and femgo-darwin-arm64 (Apple silicon)
# Those of Linux and Windows also bring femgo-<system>-<machine>-solvers, with MUMPS and the iterative solver inside,
# which the problemtype prefers where it runs; it is built with docker (gid/solvers/Dockerfile, Dockerfile.windows), or
# left out with SOLVERS=no. That of macOS brings solvers/install-solvers.command, which builds it in a Mac with
# Apple silicon.
# CACHE, an image of a registry (ghcr.io/…), keeps there the layers of those builds, for a machine that starts empty, as those
# of GitHub; it needs a builder of buildx of the kind docker-container, and permission to write in the registry.
# Usage: package.sh [version] [folder]. The version (v0.7.1) goes into femgo version and femgo.xml; by default it is
# that of git describe. The zips are left in the folder, by default gid/dist,
# which keeps only the last ones.
set -e
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
version=${1:-$(git -C "$root" describe --tags --always --dirty)}
dist=${2:-$here/dist}
mkdir -p "$dist"
dist=$(cd "$dist" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

build() { # os arch name folder
	(cd "$root" && CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w -X main.buildVersion=$version" \
		-o "$4/femgo.gid/exec/$3" ./cmd/femgo)
}

solvers() { # Dockerfile arch folder
	[ "$SOLVERS" = no ] && return
	cache=
	[ -n "$CACHE" ] && cache="--cache-from type=registry,ref=$CACHE:$1-$2 \
		--cache-to type=registry,ref=$CACHE:$1-$2,mode=max,ignore-error=true"
	# its output only when it fails: the last lines, where the error is
	if ! docker buildx build --progress=plain $cache -f "$here/solvers/$1" --build-arg ARCH=$2 --build-arg "VERSION=$version" \
		-o "type=local,dest=$work/$1-$2" "$root" >"$work/$1-$2.log" 2>&1; then
		tail -n 120 "$work/$1-$2.log" >&2
		echo "the build of $1 for $2 failed" >&2
		exit 1
	fi
	cp "$work/$1-$2"/femgo-*-solvers* "$3/femgo.gid/exec/"
	cp -R "$work/$1-$2/licenses" "$3/femgo.gid/exec/"
}

for system in windows-x64 linux-x64 linux-arm64 macos; do
	folder="$work/$system"
	mkdir -p "$folder"
	cp -R "$here/femgo.gid" "$folder/"
	rm -rf "$folder/femgo.gid/exec"
	mkdir -p "$folder/femgo.gid/exec"
	# the version of the problemtype, without the v
	sed "s|<Version>[^<]*</Version>|<Version>${version#v}</Version>|" "$here/femgo.gid/femgo.xml" >"$folder/femgo.gid/femgo.xml"
	case $system in
	windows-x64)
		build windows amd64 femgo-windows-amd64.exe "$folder"
		solvers Dockerfile.windows amd64 "$folder"
		;;
	linux-x64)
		build linux amd64 femgo-linux-amd64 "$folder"
		solvers Dockerfile amd64 "$folder"
		;;
	linux-arm64)
		build linux arm64 femgo-linux-arm64 "$folder"
		solvers Dockerfile arm64 "$folder"
		;;
	macos)
		build darwin amd64 femgo-darwin-amd64 "$folder"
		build darwin arm64 femgo-darwin-arm64 "$folder"
		mkdir "$folder/femgo.gid/solvers"
		cp "$here/solvers/install-solvers.command" "$here/solvers/mumps.sh" "$here"/solvers/check_*.json \
			"$folder/femgo.gid/solvers/"
		chmod 755 "$folder"/femgo.gid/solvers/*.command "$folder"/femgo.gid/solvers/*.sh
		;;
	esac
	chmod 755 "$folder"/femgo.gid/exec/femgo*
	zip="$dist/femgo.gid-$version-$system.zip"
	rm -f "$zip"
	(cd "$folder" && zip -qrX "$zip" femgo.gid)
	echo "$zip"
done
if [ -z "$2" ]; then # those of other versions
	find "$dist" -maxdepth 1 -name 'femgo.gid-*.zip' ! -name "femgo.gid-$version-*.zip" -delete
fi
