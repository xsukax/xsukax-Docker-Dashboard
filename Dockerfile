# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
WORKDIR /src
COPY go.mod VERSION *.go ./
COPY web ./web
RUN set -eux; export CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH"; \
    if [ "$TARGETARCH" = arm ]; then variant="${TARGETVARIANT:-v7}"; export GOARM="${variant#v}"; fi; \
    mkdir -p /out/data /out/snapshot; chmod 0755 /out/data /out/snapshot; \
    go build -trimpath -ldflags='-s -w' -o /out/dashboard .
FROM scratch
LABEL org.opencontainers.image.title="xsukax Docker Dashboard" \
      org.opencontainers.image.description="A self-hosted dashboard for Docker service discovery" \
      org.opencontainers.image.source="https://github.com/xsukax/xsukax-Docker-Dashboard" \
      org.opencontainers.image.licenses="GPL-3.0-only"
COPY --from=build /out/dashboard /dashboard
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build /out/snapshot /snapshot
COPY LICENSE NOTICE /licenses/
COPY --from=build /usr/local/go/LICENSE /licenses/Go-LICENSE
COPY --from=build /usr/local/go/PATENTS /licenses/Go-PATENTS
USER 65532:65532
EXPOSE 8787
ENTRYPOINT ["/dashboard"]
