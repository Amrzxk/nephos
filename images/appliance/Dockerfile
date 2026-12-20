FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG TARGETARCH
ARG BUILD_COMMIT=unknown
ARG BUILD_VERSION=dev
ARG BUILD_DATE=unknown
# Same version stamping as the Makefile's LDFLAGS, so `nephos version` and
# /v1/version agree about what produced the appliance binaries.
RUN LDFLAGS="-s -w \
        -X github.com/Amrzxk/nephos/internal/version.version=$BUILD_VERSION \
        -X github.com/Amrzxk/nephos/internal/version.commit=$BUILD_COMMIT \
        -X github.com/Amrzxk/nephos/internal/version.date=$BUILD_DATE" \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath \
        -ldflags "$LDFLAGS" -o /out/nephosd ./cmd/nephosd \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath \
        -ldflags "$LDFLAGS" -o /out/nephos-hook ./cmd/nephos-hook

FROM debian:trixie-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
        podman crun conmon containers-storage fuse-overlayfs uidmap \
        slirp4netns nftables iproute2 iputils-ping procps \
        ca-certificates curl catatonit \
    && rm -rf /var/lib/apt/lists/*

RUN printf 'containers:200000:1048576\n' > /etc/subuid \
    && printf 'containers:200000:1048576\n' > /etc/subgid \
    && mkdir -p /var/lib/nephos/containers /var/lib/nephos/runroot \
        /run/nephos /run/podman /usr/local/share/nephos

COPY images/appliance/storage.conf /etc/containers/storage.conf
COPY images/appliance/containers.conf /etc/containers/containers.conf
COPY images/appliance/nephos-hook.json /usr/share/containers/oci/hooks.d/nephos.json
COPY images/appliance/entrypoint.sh /usr/local/bin/nephos-entrypoint
COPY --from=build /out/nephosd /usr/local/bin/nephosd
COPY --from=build /out/nephos-hook /usr/local/bin/nephos-hook
COPY dist/ubuntu-24.04.oci.tar /usr/local/share/nephos/ubuntu-24.04.oci.tar
COPY dist/amis.json /usr/local/share/nephos/amis.json
RUN chmod 0755 /usr/local/bin/nephos-entrypoint /usr/local/bin/nephosd /usr/local/bin/nephos-hook

VOLUME /var/lib/nephos
EXPOSE 7788
HEALTHCHECK --interval=5s --timeout=2s --start-period=120s --retries=3 \
    CMD curl -fsS http://127.0.0.1:7788/v1/health >/dev/null || exit 1
ENTRYPOINT ["/usr/bin/catatonit", "--", "/usr/local/bin/nephos-entrypoint"]
CMD ["/usr/local/bin/nephosd"]
