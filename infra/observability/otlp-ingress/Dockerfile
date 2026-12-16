FROM golang:1.27.5-alpine3.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/otlp-ingress ./cmd/otlp-ingress
COPY internal/otlp/ingress ./internal/otlp/ingress
RUN CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/otlp-ingress ./cmd/otlp-ingress

FROM alpine:3.23
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates && addgroup -g 65532 -S ingress && adduser -u 65532 -S -G ingress ingress
COPY --from=build /out/otlp-ingress /usr/local/bin/otlp-ingress
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/otlp-ingress"]
