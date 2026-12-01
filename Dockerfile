ARG GOLANG_VERSION=1.26-alpine
ARG ALPINE_VERSION=3.22

FROM golang:${GOLANG_VERSION} AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY main.go ./
COPY internal ./internal

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/imalive .

FROM build AS unit_tests

CMD ["go", "test", "-v", "./..."]

FROM alpine:${ALPINE_VERSION} AS api

ENV LOG_LEVEL="INFO" \
    LISTEN_ADDR="0.0.0.0" \
    LISTEN_PORT=8080 \
    MANIFEST_FILE_PATH=manifest.json \
    WAIT_TIME=10

WORKDIR /app

RUN apk add --no-cache ca-certificates tzdata

COPY --from=build /out/imalive /app/imalive
COPY imalive.yml manifest.json /app/

EXPOSE 8080

CMD ["/app/imalive"]
