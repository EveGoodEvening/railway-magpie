FROM --platform=$BUILDPLATFORM golang:1.26.8-bookworm@sha256:dc9ad6c05acc7a88e5b71bde60a5fe3bd4b9f0db209011711b464107438a8107 AS build
WORKDIR /src
ARG TARGETARCH
COPY go.mod ./
COPY tests/fixture/main.go ./tests/fixture/main.go
RUN GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -p=1 -trimpath -o /provider ./tests/fixture

FROM scratch
COPY --from=build /provider /provider
USER 65532:65532
ENTRYPOINT ["/provider"]
