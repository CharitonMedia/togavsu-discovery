# Discovery module image. Go binary is static; pdfcraft-cli is the pinned dynamic runtime.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/discovery ./cmd/discovery

# PdfCraft linux x86_64 CLI, verified against the committed release signing key.
# Version and fingerprint are pinned in scripts/ci/pdfcraft.env (shared with setup.sh).
FROM debian:trixie-slim AS pdfcraft
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY scripts/ci/pdfcraft.env /pdfcraft.env
COPY scripts/ci/pdfcraft-release-key.asc /pdfcraft-release-key.asc
RUN apt-get update -qq \
 && apt-get upgrade -y -qq \
 && apt-get install -y -qq --no-install-recommends ca-certificates curl gnupg \
 && rm -rf /var/lib/apt/lists/*
WORKDIR /pdfcraft
RUN set -eu \
 && . /pdfcraft.env \
 && mkdir -p /out \
 && curl -fsSL -o pdfcraft-cli.tar.gz \
      "https://github.com/storytold/pdfcraft/releases/download/v${PDFCRAFT_VERSION}/pdfcraft-cli-${PDFCRAFT_VERSION}-linux-x86_64.tar.gz" \
 && curl -fsSL -o pdfcraft-cli.tar.gz.asc \
      "https://github.com/storytold/pdfcraft/releases/download/v${PDFCRAFT_VERSION}/pdfcraft-cli-${PDFCRAFT_VERSION}-linux-x86_64.tar.gz.asc" \
 && GNUPGHOME="$(mktemp -d)" \
 && export GNUPGHOME \
 && gpg --batch --import /pdfcraft-release-key.asc \
 && PRIMARY_COUNT="$(gpg --batch --with-colons --list-keys | awk -F: '/^pub:/ {c++} END {print c+0}')" \
 && test "$PRIMARY_COUNT" = "1" \
 && FPR="$(gpg --batch --with-colons --list-keys --with-fingerprint | awk -F: '/^fpr:/ {print $10; exit}')" \
 && test "$FPR" = "$PDFCRAFT_KEY_FPR" \
 && STATUS="$(gpg --batch --status-fd 1 --verify pdfcraft-cli.tar.gz.asc pdfcraft-cli.tar.gz 2>/dev/null)" \
 && VALID_PRIMARY="$(awk '/^\[GNUPG:\] VALIDSIG / {print $NF; exit}' <<<"$STATUS")" \
 && test "$VALID_PRIMARY" = "$PDFCRAFT_KEY_FPR" \
 && tar -xzf pdfcraft-cli.tar.gz \
 && install -m 755 "pdfcraft-cli-${PDFCRAFT_VERSION}-linux-x86_64/pdfcraft-cli" /out/pdfcraft-cli \
 && ldd /out/pdfcraft-cli > /out/ldd.txt \
 && mkdir -p /out/libs \
 && awk '/=>/ {print $3} /^\// {print $1}' /out/ldd.txt | while read -r lib; do \
      if [ -n "$lib" ] && [ -f "$lib" ]; then cp -L "$lib" /out/libs/; fi; \
    done

# distroless/cc supplies the glibc family pdfcraft-cli needs (see ldd.txt from the stage above);
# we still copy only the libraries ldd listed so the image stays explicit. Runtime and pdfcraft
# stage are both Debian 13 so the copied libraries match the runtime's glibc; Debian 12's
# distroless base carried unpatched libc6 and libssl3 that the marketplace scan flags.
FROM gcr.io/distroless/cc-debian13:nonroot
COPY --from=build /out/discovery /discovery
COPY --from=pdfcraft /out/pdfcraft-cli /usr/local/bin/pdfcraft-cli
COPY --from=pdfcraft /out/libs/ /usr/local/lib/pdfcraft/
COPY --from=pdfcraft /out/ldd.txt /usr/local/share/pdfcraft/ldd.txt
ENV LD_LIBRARY_PATH=/usr/local/lib/pdfcraft
ENV PATH=/usr/local/bin
EXPOSE 8080
ENTRYPOINT ["/discovery", "serve"]
