# Discovery module image. The binary is static: exhibit stamps and Bates numbers are
# drawn in pure Go (internal/pdfstamp, on pdfcpu), so the runtime image carries no C
# library and no outside program.
#
# Build stage: Ubuntu 26.04 plus the official Go tarball from go.dev/dl, checked against
# its published checksum. GOTOOLCHAIN=local keeps the build on that toolchain.
FROM ubuntu:26.04@sha256:6a06111c3b0a8600feadb270aec771dc239bf407b25625f93f44ab00e11f4d3c AS build
ARG TARGETARCH
ARG GO_VERSION=1.27.5
ARG GO_SHA256_AMD64=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
ARG GO_SHA256_ARM64=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update \
 && apt-get upgrade -y \
 && apt-get install -y --no-install-recommends ca-certificates curl tzdata \
 && rm -rf /var/lib/apt/lists/*
RUN set -eu; \
    arch="${TARGETARCH:-$(dpkg --print-architecture)}"; \
    case "$arch" in \
      amd64) sum="$GO_SHA256_AMD64" ;; \
      arm64) sum="$GO_SHA256_ARM64" ;; \
      *) echo "no pinned Go checksum for $arch" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/go.tar.gz "https://go.dev/dl/go${GO_VERSION}.linux-${arch}.tar.gz"; \
    echo "${sum}  /tmp/go.tar.gz" | sha256sum -c -; \
    tar -C /usr/local -xzf /tmp/go.tar.gz; \
    rm /tmp/go.tar.gz
ENV PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/discovery ./cmd/discovery
# The runtime image's /tmp: empty, world-writable, sticky. It sits inside a root
# directory that is copied whole, because copying a directory by itself keeps its
# contents' modes but not its own.
RUN mkdir -p /out/root/tmp && chmod 1777 /out/root/tmp

# Runtime stage: an empty image holding the CA certificates, the time zone database, an
# empty /tmp, the notices for those two data sets, and the module binary. No shell, no
# package manager, no C library.
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=build /usr/share/doc/ca-certificates/copyright /usr/share/doc/ca-certificates/copyright
COPY --from=build /usr/share/doc/tzdata/copyright /usr/share/doc/tzdata/copyright
COPY --from=build /out/root/ /
COPY --from=build /out/discovery /discovery
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/discovery", "serve"]
