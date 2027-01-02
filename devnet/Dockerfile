# The local test chain of devnet/devnet.sh. The build context is `git archive`
# of a commit, never the working folder, so no wallet or .env gets in.
FROM ubuntu:24.04 AS deps
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential cmake ninja-build pkg-config git ca-certificates curl \
      libssl-dev libsnappy-dev liblz4-dev libzstd-dev libbz2-dev zlib1g-dev \
 && rm -rf /var/lib/apt/lists/*
# RocksDB, liboqs and Go as in .github/workflows/ci.yml.
RUN set -eu; mkdir -p /opt/qwid/lib /opt/qwid/include; \
    git clone -q --depth=1 --branch v10.4.2 https://github.com/facebook/rocksdb.git /tmp/rocksdb; \
    test "$(git -C /tmp/rocksdb rev-parse HEAD)" = 410c5623195ecbe4699b9b5a5f622c7325cec6fe; \
    make -C /tmp/rocksdb PORTABLE=1 DEBUG_LEVEL=0 -j"${JOBS:-4}" static_lib; \
    strip -g /tmp/rocksdb/librocksdb.a; \
    cp /tmp/rocksdb/librocksdb.a /opt/qwid/lib/; cp -r /tmp/rocksdb/include/rocksdb /opt/qwid/include/; \
    rm -rf /tmp/rocksdb
RUN set -eu; \
    git clone -q --depth=1 --branch 0.13.0 https://github.com/open-quantum-safe/liboqs.git /tmp/liboqs; \
    test "$(git -C /tmp/liboqs rev-parse HEAD)" = 21b3f8b0fadbb19e2c6a5df0f165c953ead164e1; \
    cmake -S /tmp/liboqs -B /tmp/liboqs/build -GNinja -DOQS_BUILD_ONLY_LIB=ON -DBUILD_SHARED_LIBS=ON \
      -DCMAKE_INSTALL_PREFIX=/opt/qwid -DCMAKE_INSTALL_LIBDIR=lib; \
    ninja -C /tmp/liboqs/build install; rm -rf /tmp/liboqs
# The compiler is 0.8.31: the first release with an official build for ARM.
RUN set -eu; case "$(dpkg --print-architecture)" in \
      amd64) go=625e6b3f7170876645a980a9c5813c1bba8b3182ba2d06f002b8dcbb599b9f1f; \
             solc=aac9cd0116e9ae0cd3d8f64a8641381845dc9f12e2a52653de36fb619323e557;; \
      arm64) go=f9d17b1a3568a74cf5ff519f43de64dd6b90460fb0fc875324b3df8aba991428; \
             solc=acf358d82da7db033debb2f4db11e1c9cfcb02b0cb5b5ddbb9635ad817b41bdd;; \
      *) echo "no build for this processor" >&2; exit 1;; esac; \
    a=$(dpkg --print-architecture); \
    curl -fsSL -o /tmp/go.tgz "https://dl.google.com/go/go1.26.12.linux-$a.tar.gz"; \
    echo "$go  /tmp/go.tgz" | sha256sum -c -; tar -C /usr/local -xzf /tmp/go.tgz; rm /tmp/go.tgz; \
    curl -fsSL -o /opt/qwid/solc "https://binaries.soliditylang.org/linux-$a/solc-linux-$a-v0.8.31+commit.fd3a2265"; \
    echo "$solc  /opt/qwid/solc" | sha256sum -c -; chmod 755 /opt/qwid/solc

FROM deps AS build
ENV PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=local PKG_CONFIG_PATH=/opt/qwid/lib/pkgconfig \
    CGO_CFLAGS="-isystem /opt/qwid/include" \
    CGO_LDFLAGS="-L/opt/qwid/lib -lrocksdb -lstdc++ -lm -lz -lsnappy -llz4 -lzstd -lbz2 -lpthread -ldl"
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /out && go build -p 4 -o /out/ ./cmd/mining ./cmd/api ./cmd/genesisTool ./cmd/qwid \
 && go build -o /out/tool ./cmd/api/e2e/tool

FROM ubuntu:24.04
RUN apt-get update && apt-get install -y --no-install-recommends jq ca-certificates \
      libssl3 libsnappy1v5 liblz4-1 libzstd1 libbz2-1.0 zlib1g libstdc++6 && rm -rf /var/lib/apt/lists/*
COPY --from=deps /opt/qwid/lib /opt/qwid/lib
COPY --from=deps /opt/qwid/solc /usr/local/bin/solc
COPY --from=build /out/ /usr/local/bin/
COPY genesis/testdata/genesis-3e.json /opt/qwid/genesis.json
COPY devnet/entrypoint.sh /usr/local/bin/devnet-entrypoint
ENV LD_LIBRARY_PATH=/opt/qwid/lib HOME=/data
RUN useradd -d /data -M qwid && mkdir /data /work && chown qwid /data /work && chmod 755 /usr/local/bin/devnet-entrypoint
USER qwid
WORKDIR /work
VOLUME /data
ENTRYPOINT ["devnet-entrypoint"]
