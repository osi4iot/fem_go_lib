#!/bin/sh
# macOS: builds femgo with MUMPS and the iterative solver (AMGCL) in this Mac and puts it in the folder exec of the
# problemtype, beside the one it came with, which the problemtype goes on using if this one is deleted or fails.
#   Double click, or in a terminal:  sh install-solvers.command [version]
# It needs Homebrew (https://brew.sh), with which it installs gcc (with gfortran), openblas and go where they are
# missing. The version is that of the problemtype (femgo.xml); FEMGO_SOURCE, a folder with fem_go_lib, builds that instead.
set -e
here=$(cd "$(dirname "$0")" && pwd)
problemtype=$(cd "$here/.." && pwd)
fail() { echo; echo "femgo with MUMPS was not installed: $1" >&2; echo "The problemtype goes on with the femgo it came with."; exit 1; }

[ "$(uname -s)" = Darwin ] || fail "this script is for macOS; the zips of Linux bring that femgo built"
for p in /opt/homebrew/bin /usr/local/bin; do # GiD and the Finder do not know them
	case ":$PATH:" in *":$p:"*) ;; *) [ -d "$p" ] && PATH="$p:$PATH" ;; esac
done
export PATH
command -v brew >/dev/null || fail "Homebrew is missing: install it from https://brew.sh and run this again"
xcode-select -p >/dev/null 2>&1 || fail "the command line tools of Xcode are missing: run xcode-select --install and then this again"

version=${1:-v$(sed -n 's|.*<Version>\([^<]*\)</Version>.*|\1|p' "$problemtype/femgo.xml")}
case $(uname -m) in arm64) arch=arm64 ;; *) arch=amd64 ;; esac
echo "femgo $version with MUMPS and the iterative solver, for macOS $arch. It takes some minutes."
if [ $arch = amd64 ] && ! brew list --versions gcc >/dev/null 2>&1; then
	echo "Homebrew has no gcc built for Macs with an Intel processor: it compiles it now, which may take hours. Ctrl+C stops it;"
	echo "the problemtype works without this, with its skyline solver."
fi

for f in gcc openblas go; do
	brew list --versions "$f" >/dev/null 2>&1 || { [ "$f" = go ] && command -v go >/dev/null; } ||
		{ echo "Installing $f with Homebrew"; brew install "$f" || fail "Homebrew could not install $f"; }
done
gcc=$(brew --prefix gcc)
blas=$(brew --prefix openblas)
cxx=$(ls "$gcc"/bin/g++-[0-9]* 2>/dev/null | head -n 1)
[ -x "$cxx" ] || fail "g++ of Homebrew was not found in $gcc/bin"
fortran=$gcc/bin/gfortran
work=$(mktemp -d)
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT

echo "Building MUMPS"
CC=cc FC=$fortran AR=ar RANLIB=ranlib sh "$here/mumps.sh" "$work/mumps" || fail "MUMPS could not be built"

echo "Building femgo"
fortranlib=$(dirname "$("$fortran" -print-file-name=libgfortran.dylib)")
# the solver is compiled by g++ (the clang of Apple has no OpenMP), the rest by the compiler of the system
export CGO_ENABLED=1 CC=cc CXX="$cxx" CGO_CFLAGS="-O2 -I$work/mumps/include" CGO_LDFLAGS="-L$work/mumps/lib"
flags="-s -w -X main.buildVersion=$version -extldflags '-L$work/mumps/lib -L$blas/lib -L$fortranlib -ldmumps_seq -lzmumps_seq -lmumps_common_seq -lpord_seq -lmpiseq_seq -lopenblas -lgfortran -lm'"
if [ -n "$FEMGO_SOURCE" ]; then
	(cd "$FEMGO_SOURCE" && go build -trimpath -tags "mumps amgcl" -ldflags "$flags" -o "$work/bin/femgo" ./cmd/femgo)
else
	GOBIN=$work/bin go install -trimpath -tags "mumps amgcl" -ldflags "$flags" "github.com/osi4iot/fem_go_lib/cmd/femgo@$version"
fi || fail "femgo $version could not be built"

echo "Trying it"
"$work/bin/femgo" version || fail "the femgo built does not run"
for s in mumps iterative; do
	"$work/bin/femgo" run -force -o "$work/try-$s" "$here/check_$s.json" >"$work/$s.log" 2>&1 ||
		{ tail -n 20 "$work/$s.log"; fail "the femgo built does not solve with the solver $s"; }
done

target=$problemtype/exec/femgo-darwin-$arch-solvers
mkdir -p "$problemtype/exec"
cp "$work/bin/femgo" "$target.new" && chmod 755 "$target.new" && mv -f "$target.new" "$target" ||
	fail "$problemtype/exec cannot be written"
echo
echo "Installed: $target"
echo "GiD uses it from the next calculation. Run this again after installing another version of the problemtype, or if"
echo "Homebrew updates gcc or openblas to another main version."
