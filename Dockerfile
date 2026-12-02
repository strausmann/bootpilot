# syntax=docker/dockerfile:1
#
# Bootpilot: static Go binary in a distroless, rootless, shell-less image.
# The build stage always runs on the build host's architecture and cross-compiles, so building
# the arm64 image needs no emulation.

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build

# Automatic platform arguments: declared without a value so BuildKit fills in the target platform.
# A default here would override it and every platform would get an amd64 binary.
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG REVISION=unknown
ARG CREATED=unknown

WORKDIR /src

# Module download first: this layer is reused until go.mod or go.sum change.
COPY go.mod ./
RUN go mod download

COPY . .

# CGO_ENABLED=0 gives a fully static binary, required by the libc-less runtime image.
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${REVISION} -X main.buildDate=${CREATED}" \
      -o /bootpilot ./cmd/bootpilot

FROM gcr.io/distroless/static-debian12:nonroot

# ARGs are per stage; the values of the build stage are not inherited.
ARG VERSION=dev
ARG REVISION=unknown
ARG CREATED=unknown

LABEL org.opencontainers.image.source="https://github.com/strausmann/bootpilot" \
      org.opencontainers.image.url="https://github.com/strausmann/bootpilot" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}" \
      org.opencontainers.image.created="${CREATED}" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.title="bootpilot" \
      org.opencontainers.image.description="iPXE boot broker: asks an inventory (NetBox) what a booting machine should do and answers with the matching iPXE script."

COPY --from=build --chmod=755 /bootpilot /bootpilot

# 65532 is the "nonroot" user of the distroless base image.
USER 65532

EXPOSE 8080

# The image has no shell and no curl, so the binary probes itself (exec form).
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD ["/bootpilot", "healthcheck"]

ENTRYPOINT ["/bootpilot"]
