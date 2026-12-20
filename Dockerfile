# Geofence monitor server. Portfolio simulation, not a flight-safety system.
#
# Build stage: Go 1.27.5 (the go.mod toolchain; 1.27.4 fixed a MaxBytesReader race,
# SPEC §9). GOTOOLCHAIN=local makes the build fail rather than download another Go.
FROM golang:1.27.5-alpine3.25 AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /src
# Modules first, so a code change does not download them again.
COPY backend/go.mod backend/go.sum ./
RUN go mod download && go mod verify
COPY backend/ ./
# The fence and the scenarios are embedded (go:embed), so the binary is all we ship.
RUN go build -ldflags="-s -w" -o /out/server ./cmd/server

# Runtime: no shell, no package manager, a non-root user (uid 65532).
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/server /server
USER nonroot:nonroot
# The server listens on all interfaces at $PORT. Render sets PORT (10000 by default);
# this default is for `docker run` without -e PORT.
ENV PORT=10000
EXPOSE 10000
ENTRYPOINT ["/server"]
