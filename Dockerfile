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

ENTRYPOINT ["/usr/local/bin/image-model-fill-token-field-middleware"]
