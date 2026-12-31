FROM golang:1.26 AS build

WORKDIR /builder

COPY go.mod go.sum ./

RUN go mod download

COPY . .

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/windscribe-port-helper .

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/windscribe-port-helper /windscribe-port-helper

ENTRYPOINT [ "/windscribe-port-helper" ]
