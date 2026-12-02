FROM --platform=$BUILDPLATFORM golang:1.26.8-bookworm@sha256:dc9ad6c05acc7a88e5b71bde60a5fe3bd4b9f0db209011711b464107438a8107 AS build
WORKDIR /src
ARG TARGETARCH
COPY go.mod ./
COPY cmd/railway-magpie/ ./cmd/railway-magpie/
COPY internal/runtime/ ./internal/runtime/
RUN GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -p=1 -trimpath -o /railway-magpie ./cmd/railway-magpie

FROM ghcr.io/yetone/magpie@sha256:d1075aea0215edde4518cda4ffde86da5dc8468f97d0a1c4ec85f1554d626620
COPY --from=build /railway-magpie /usr/local/bin/railway-magpie
USER 0:0
ENTRYPOINT ["/usr/local/bin/railway-magpie"]
CMD []
HEALTHCHECK --interval=10s --timeout=2s --start-period=60s CMD ["/usr/local/bin/railway-magpie", "healthcheck"]
