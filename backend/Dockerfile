# Multi-stage build shared by every Go service.
# Choose the target with `--build-arg SERVICE=<cmd/dir>`.
#
# Example:  docker build --build-arg SERVICE=gateway -t samadhan/gateway:dev backend/

ARG GO_VERSION=1.25

FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
RUN apk add --no-cache git ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG SERVICE
RUN test -n "${SERVICE}" || (echo "build-arg SERVICE is required" >&2; exit 1)
RUN CGO_ENABLED=0 GOOS=linux \
    go build -trimpath -ldflags="-s -w" -o /out/svc ./cmd/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/svc /svc
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/svc"]
