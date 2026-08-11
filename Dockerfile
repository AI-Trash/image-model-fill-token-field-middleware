FROM golang:1.24-alpine AS build

WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/image-model-fill-token-field-middleware ./cmd/image-model-fill-token-field-middleware

FROM alpine:3.21

RUN addgroup -S app && adduser -S -G app app

COPY --from=build --chown=app:app /out/image-model-fill-token-field-middleware /usr/local/bin/image-model-fill-token-field-middleware

USER app:app

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
	CMD wget --quiet --tries=1 --spider http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/image-model-fill-token-field-middleware"]
