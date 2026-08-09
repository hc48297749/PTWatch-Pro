# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN go mod tidy
RUN test -n "$TARGETOS" && test -n "$TARGETARCH" \
    && CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags="-s -w" -o /out/ptwatch ./cmd/ptwatch \
    && go version -m /out/ptwatch | grep -F "GOARCH=$TARGETARCH"

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata font-noto-cjk && addgroup -S ptwatch && adduser -S -G ptwatch -h /data ptwatch
COPY --from=build /out/ptwatch /usr/local/bin/ptwatch
RUN mkdir -p /data && chown -R ptwatch:ptwatch /data
ENV PTWATCH_DATA=/data PTWATCH_LISTEN=:8000 TZ=Asia/Shanghai PTWATCH_COLLECTION_MINUTES=60 PTWATCH_HISTORY_RETENTION_DAYS=365 PTWATCH_LOG_LEVEL=info PTWATCH_TRUST_PROXY=false PTWATCH_BASE_PATH=
VOLUME ["/data"]
EXPOSE 8000
USER ptwatch
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD wget -q -O- "http://127.0.0.1:8000${PTWATCH_BASE_PATH}/health" >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/ptwatch", "launcher"]
