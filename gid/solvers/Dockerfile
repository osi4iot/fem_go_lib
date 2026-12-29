# femgo for the Linux zips of the problemtype (gid/package.sh), with MUMPS and the iterative solver (AMGCL) inside: of
# the system it needs only the C library, 2.34 or later (Ubuntu 22.04, Debian 12, RHEL 9), so it is built on Ubuntu 22.04;
# in an older one the problemtype takes the other femgo of the zip.
# The one for arm64 is compiled on x64 with a cross compiler, and tried with qemu.
#   docker buildx build -f gid/solvers/Dockerfile --build-arg ARCH=arm64 --build-arg VERSION=v0.23.0 -o <folder> .
# leaves in the folder femgo-linux-<ARCH>-solvers and licenses/.
FROM --platform=linux/amd64 golang:1.26-bookworm AS go

FROM --platform=linux/amd64 ubuntu:22.04 AS build
ARG ARCH=amd64
COPY --from=go /usr/local/go /usr/local/go
RUN set -e; if [ "$ARCH" = arm64 ]; then dpkg --add-architecture arm64; sed -i 's/^deb /deb [arch=amd64] /' /etc/apt/sources.list; \
        for p in jammy jammy-updates jammy-security; do \
            echo "deb [arch=arm64] http://ports.ubuntu.com/ubuntu-ports $p main universe" >>/etc/apt/sources.list; done; \
        cross="gcc-aarch64-linux-gnu g++-aarch64-linux-gnu gfortran-aarch64-linux-gnu"; fi; \
    apt-get update -q; \
    apt-get install -y -q --no-install-recommends ca-certificates curl make perl gcc g++ gfortran $cross libc6-dev:$ARCH
# OpenBLAS from its source, as in Dockerfile.windows: that of Ubuntu 22.04 (0.3.20) chooses its AVX-512 kernels where the
# processor has them, and with them MUMPS found singular a model that it solves elsewhere (on the machines of GitHub); x64
# takes those up to Haswell and Zen, arm64 the ARMv8 ones
ARG OPENBLAS=0.3.28
ARG OPENBLAS_SHA256=f1003466ad074e9b0c8d421a204121100b0751c96fc6fcf3d1456bd12f8a00a1
RUN set -e; mkdir /openblas; cd /openblas; \
    curl -fsSL --retry 3 -o o.tar.gz https://github.com/OpenMathLib/OpenBLAS/releases/download/v$OPENBLAS/OpenBLAS-$OPENBLAS.tar.gz; \
    echo "$OPENBLAS_SHA256  o.tar.gz" | sha256sum -c; tar xzf o.tar.gz --strip-components 1; \
    if [ "$ARCH" = arm64 ]; then t=aarch64-linux-gnu; \
        set -- TARGET=ARMV8 DYNAMIC_ARCH=1; \
    else t=x86_64-linux-gnu; \
        set -- TARGET=CORE2 DYNAMIC_ARCH=1 "DYNAMIC_LIST=CORE2 NEHALEM SANDYBRIDGE HASWELL ZEN"; fi; \
    make -j$(nproc) libs netlib HOSTCC=gcc CC=$t-gcc FC=$t-gfortran AR=$t-ar RANLIB=$t-ranlib BINARY=64 "$@" \
        USE_THREAD=1 USE_OPENMP=1 NUM_THREADS=64 NO_SHARED=1 NO_LAPACKE=1 NO_CBLAS=1 >log 2>&1 || { tail -n 40 log; exit 1; }; \
    mkdir -p /static/lib /static/licenses; cp -L libopenblas.a /static/lib/; cp LICENSE /static/licenses/OpenBLAS.txt; \
    cd /; rm -rf /openblas
COPY gid/solvers/mumps.sh /mumps.sh
# the static libraries alone in /static/lib: the linker finds no others of those names before
RUN set -e; t=x86_64-linux-gnu; [ "$ARCH" = arm64 ] && t=aarch64-linux-gnu; echo $t >/target; \
    CC=$t-gcc FC=$t-gfortran AR=$t-ar RANLIB=$t-ranlib sh /mumps.sh /static; \
    for l in gfortran gomp quadmath; do f=$($t-gcc -print-file-name=lib$l.a); [ -f "$f" ] && cp "$f" /static/lib/; done; \
    cp /usr/share/doc/gcc-11-base/copyright /static/licenses/GCC-runtime.txt; ls /static/lib
WORKDIR /src
COPY go.mod go.sum ./
ENV PATH=/usr/local/go/bin:/usr/bin:/bin GOFLAGS=-buildvcs=false
RUN --mount=type=cache,target=/root/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/root/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build set -e; \
    t=$(cat /target); q=; [ -f /static/lib/libquadmath.a ] && q=-lquadmath; \
    CGO_ENABLED=1 GOOS=linux GOARCH=$ARCH CC=$t-gcc CXX=$t-g++ CGO_CFLAGS="-O2 -I/static/include" CGO_LDFLAGS="-L/static/lib" \
    go build -trimpath -tags "mumps amgcl" -o /out/femgo-linux-$ARCH-solvers -ldflags "-s -w -X main.buildVersion=$VERSION \
      -extldflags '-static-libstdc++ -static-libgcc -Wl,-u,openblas_set_num_threads -L/static/lib \
      -Wl,--start-group -ldmumps_seq -lzmumps_seq -lmumps_common_seq -lpord_seq -lmpiseq_seq -lopenblas -lgfortran $q -lgomp \
      -Wl,--end-group -lm -lpthread -ldl'" ./cmd/femgo; \
    cp -r /static/licenses /out/; cp fem/amg/include/amgcl/LICENSE.md /out/licenses/AMGCL.txt; \
    $t-objdump -p /out/femgo-linux-$ARCH-solvers | grep -E "NEEDED|GLIBC_" ; ls -R /out
# it runs, and solves with both solvers (on arm64 with a recent qemu: Go programs fail in that of Ubuntu 22.04)
FROM --platform=linux/amd64 debian:trixie-slim AS check
ARG ARCH=amd64
RUN if [ "$ARCH" = arm64 ]; then apt-get update -q && apt-get install -y -q --no-install-recommends qemu-user libc6-arm64-cross; fi
COPY --from=build /out/ /out/
COPY gid/solvers/check_*.json /
RUN set -e; run=; [ "$ARCH" = arm64 ] && run="qemu-aarch64 -L /usr/aarch64-linux-gnu"; \
    export OPENBLAS_VERBOSE=2; \
    $run /out/femgo-linux-$ARCH-solvers version | tee /tmp/v; grep -q MUMPS /tmp/v; grep -q AMGCL /tmp/v; \
    for s in mumps iterative; do $run /out/femgo-linux-$ARCH-solvers run -force -o /tmp/$s /check_$s.json >/tmp/$s.log 2>&1 || { cat /tmp/$s.log; exit 1; }; \
        cat /tmp/$s.log; done; \
    grep "with the matrices; .*threads" /tmp/mumps.log | grep -v "only in the BLAS" # MUMPS with OpenMP

FROM scratch
COPY --from=check /out/ /
