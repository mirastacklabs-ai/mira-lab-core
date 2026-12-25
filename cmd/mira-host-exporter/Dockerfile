# SPDX-License-Identifier: Apache-2.0
# Multi-arch image of mira-host-exporter. Build context: the repo root. The build stage runs on the builder's own
# platform and cross-compiles, so no QEMU is needed. Update tag and digest together (GO_VERSION in the Makefile).
FROM --platform=$BUILDPLATFORM golang:1.26.11@sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false \
	-ldflags "-s -w -X main.version=$VERSION" -o /out/mira-host-exporter ./cmd/mira-host-exporter

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/mira-host-exporter /usr/local/bin/mira-host-exporter
EXPOSE 9102
ENTRYPOINT ["/usr/local/bin/mira-host-exporter"]
