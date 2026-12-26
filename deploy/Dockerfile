# ctx-optimize as a team server. Build from the repo root:
#   docker build -f deploy/Dockerfile -t ctx-optimize .
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev COMMIT=none
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/muthuishere/ctx-optimize/internal/version.Version=$VERSION -X github.com/muthuishere/ctx-optimize/internal/version.Commit=$COMMIT" \
    -o /ctx-optimize ./cmd/ctx-optimize

FROM alpine:3.21
# git fetches the repos; ssh is for hosts set to "login: ssh".
RUN apk add --no-cache git openssh-client ca-certificates && adduser -D -u 10001 ctx && install -d -o ctx /data
COPY --from=build /ctx-optimize /usr/local/bin/ctx-optimize
USER 10001
# Only a cache: everything that matters is in the bucket (CTX_SERVER_DATA).
ENV CTX_OPTIMIZE_STORE=/data HOME=/data
EXPOSE 4747
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s CMD wget -qO- http://127.0.0.1:${PORT:-4747}/healthz || exit 1
LABEL org.opencontainers.image.source=https://github.com/muthuishere/ctx-optimize service=ctx-optimize
ENTRYPOINT ["ctx-optimize"]
CMD ["serve"]
