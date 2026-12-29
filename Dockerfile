FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X github.com/savagine/marklessx.Version=$VERSION" -o /marklessx ./cmd/marklessx

FROM scratch
COPY --from=build /marklessx /marklessx
COPY LICENSE /LICENSE
USER 65534:65534
WORKDIR /work
EXPOSE 8017
ENTRYPOINT ["/marklessx"]
