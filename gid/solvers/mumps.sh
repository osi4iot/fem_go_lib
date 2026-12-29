#!/bin/sh
# Builds MUMPS (without MPI, with OpenMP, real and complex double precision, with the ordering PORD) as the static libraries that
# fem_go_lib links with -tags mumps:
#   mumps.sh <folder>   leaves <folder>/lib/lib{dmumps,zmumps,mumps_common,mpiseq,pord}_seq.a, <folder>/include and
#                       <folder>/licenses
# It needs make, curl, a C compiler (CC, by default cc) and one of Fortran (FC, by default gfortran); AR and RANLIB are
# those of another machine when it is built for it. It is the same for the zips of Linux and Windows (Dockerfile,
# Dockerfile.windows), for macOS (install-solvers.command) and for the image fem_runner of OSI4IOT.
# What links it needs libgomp, and an OpenBLAS built with USE_OPENMP=1: one with threads of its own fights with those of
# OpenMP, which call it from several branches of the matrix at a time.
set -e
version=5.6.2
sha256=13a2c1aff2bd1aa92fe84b7b35d88f43434019963ca09ef7e8c90821a8f1d59a
urls="https://coin-or-tools.github.io/ThirdParty-Mumps/MUMPS_$version.tar.gz
https://deb.debian.org/debian/pool/main/m/mumps/mumps_$version.orig.tar.gz"

[ -n "$1" ] || { echo "usage: mumps.sh <folder>" >&2; exit 2; }
mkdir -p "$1"
prefix=$(cd "$1" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"

sum() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
for url in $urls; do
	curl -fsSL --retry 3 -o mumps.tar.gz "$url" && [ "$(sum mumps.tar.gz)" = "$sha256" ] && break
	rm -f mumps.tar.gz
done
[ -f mumps.tar.gz ] || { echo "MUMPS $version could not be downloaded" >&2; exit 1; }
mkdir src
tar xzf mumps.tar.gz -C src --strip-components 1
cd src

cat >Makefile.inc <<EOF
LPORDDIR = \$(topdir)/PORD/lib/
IPORD = -I\$(topdir)/PORD/include/
LPORD = -L\$(LPORDDIR) -lpord\$(PLAT)
ORDERINGSF = -Dpord
ORDERINGSC = \$(ORDERINGSF)
LORDERINGS = \$(LPORD)
IORDERINGSF =
IORDERINGSC = \$(IPORD)
PLAT = _seq
LIBEXT = .a
LIBEXT_SHARED = .so
OUTC = -o 
OUTF = -o 
RM = /bin/rm -f
CC = ${CC:-cc}
FC = ${FC:-gfortran}
FL = ${FC:-gfortran}
AR = ${AR:-ar} vr 
RANLIB = ${RANLIB:-ranlib}
INCSEQ = -I\$(topdir)/libseq
LIBSEQ = -L\$(topdir)/libseq -lmpiseq\$(PLAT)
LIBBLAS =
LIBOTHERS =
CDEFS = -DAdd_
OPTF = -O2 -fPIC -fopenmp -fallow-argument-mismatch
OPTC = -O2 -fPIC -I.
OPTL = -O2
INCS = \$(INCSEQ)
LIBS = \$(LIBSEQ)
LIBSEQNEEDED = libseqneeded
EOF
jobs=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 2)
{
	make prerequisites
	make -C src -j"$jobs" d
	make -C src -j"$jobs" z
} >"$work/log" 2>&1 || { tail -n 30 "$work/log" >&2; echo "MUMPS could not be built" >&2; exit 1; }

mkdir -p "$prefix/lib" "$prefix/include" "$prefix/licenses"
cp lib/lib*_seq.a "$prefix/lib/"
cp include/*.h "$prefix/include/"
cp LICENSE "$prefix/licenses/MUMPS.txt"
cp doc/CeCILL-C_V1-en.txt "$prefix/licenses/CeCILL-C.txt"
cp PORD/README "$prefix/licenses/PORD.txt"
ls "$prefix/lib"
