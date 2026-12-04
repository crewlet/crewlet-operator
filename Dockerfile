# The operator's container image: a static manager binary on distroless.
#
# Both base images are pinned by digest, with the tag beside it for the reader
# and for Dependabot, which bumps the tag and the digest together.

FROM --platform=$BUILDPLATFORM golang:1.27.4-trixie@sha256:f18c3d73a184fb0582828510722e723b63a93f7188d11dd223d9be6f6880e65d AS builder
ARG TARGETOS
ARG TARGETARCH

# The image's Go is the go.mod `go` line, and the image's own
# GOTOOLCHAIN=local is left alone: a go.mod that asks for a newer Go than
# this tag fails the build at once, which says to move the tag here, rather
# than fetching a toolchain the pin above does not name.

WORKDIR /workspace

# Module manifests first, so the dependency download is its own layer and
# survives source-only changes. The API module's manifests come too: go.mod
# replaces github.com/crewlet/crewlet-operator/api with ./api, and the go
# command reads that module's go.mod to resolve the graph.
COPY go.mod go.sum ./
COPY api/go.mod api/go.sum api/
RUN go mod download

# The rest of the source; .dockerignore keeps it to Go files.
COPY . .

# Cross-compiled on the build platform ($BUILDPLATFORM above) rather than
# emulated: CGO is off, so Go needs nothing from the target architecture, and
# a multi-arch build under QEMU would be several times slower.
FROM builder AS manager-builder
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags='-s -w' -o manager ./cmd

# crewlet-sandboxd, the box service that ships with the operator: its own
# image (--target sandboxd), and the agent every box it makes copies from it.
# Static, so the agent runs in a box of any image. Each binary is built in a
# stage of its own, so an image builds only the one it holds.
FROM builder AS sandboxd-builder
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags='-s -w' -o crewlet-sandboxd ./cmd/sandboxd

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS sandboxd
LABEL org.opencontainers.image.licenses="Elastic-2.0"
COPY --from=sandboxd-builder /workspace/crewlet-sandboxd /crewlet-sandboxd
USER 65532:65532
ENTRYPOINT ["/crewlet-sandboxd"]

# The manager, the last stage, so a build that names no target builds it.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
# The project's licence as its SPDX id (LICENSE), on every build of the image,
# a local or e2e build as well as a release.
LABEL org.opencontainers.image.licenses="Elastic-2.0"
WORKDIR /
COPY --from=manager-builder /workspace/manager .
# The distroless nonroot user, numerically, so a restricted Pod Security
# admission check (runAsNonRoot) can verify it without resolving a name.
USER 65532:65532

ENTRYPOINT ["/manager"]
