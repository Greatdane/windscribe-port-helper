# Compile on the native platform, emulating the others is very slow.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build

ARG TARGETOS TARGETARCH TARGETVARIANT

WORKDIR /builder

COPY go.mod go.sum ./

RUN go mod download

COPY . .

RUN if [ "$TARGETARCH" = arm ]; then export GOARM="${TARGETVARIANT#v}"; fi; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/windscribe-port-helper .

FROM gcr.io/distroless/static-debian13:nonroot

# Unraid shows this as the container icon.
LABEL net.unraid.docker.icon="https://raw.githubusercontent.com/Greatdane/windscribe-port-helper/master/logo.png"

COPY --from=build /out/windscribe-port-helper /windscribe-port-helper

ENTRYPOINT [ "/windscribe-port-helper" ]
