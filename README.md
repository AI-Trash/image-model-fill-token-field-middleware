# image-token-filler

AGPL-3.0 reverse-proxy middleware for native Gemini API traffic from Gemini 3.1 Flash Image. It fills a missing `usageMetadata.candidatesTokensDetails` `IMAGE` entry so billing software such as Sub2API can price generated images as image output instead of text output.

## Scope

Only native `:generateContent` and `:streamGenerateContent` requests for these model identifiers are eligible:

- `gemini-3.1-flash-image`
- `gemini-3.1-flash-image-preview`

Provider-prefixed paths are accepted when their final model segment is one of those exact names, for example `providers/google/models/gemini-3.1-flash-image`. All other models, routes, methods, query strings, bodies, authentication headers, status codes, and response bodies pass through unchanged.

## Architecture

The transport depends on a provider-neutral `Filler` registry. A filler matches and parses request context, creates a response observer, reports usage-bearing response events, and fills only missing modality details. The proxy does not know Gemini JSON paths or token constants, so future providers can be added by registering another filler without changing HTTP forwarding or SSE framing.

For a supported response, the middleware counts non-empty `inlineData` or `inline_data` parts whose MIME type starts with `image/`. It never overwrites an upstream `IMAGE` detail. New details use the documented Gemini 3.1 Flash Image output schedule:

| Requested `imageSize` | Tokens per output image |
| --- | ---: |
| `0.5K` or `512` | 747 |
| `1K` | 1120 |
| `2K` | 1680 |
| `4K` | 2520 |

`generationConfig.imageConfig.imageSize` and snake-case equivalents are supported. Supported models default to `1K` when the size is absent. Inferred image tokens are capped at a positive `candidatesTokenCount`.

Non-streaming JSON and SSE are supported. Direct Gemini payloads and CPA/Antigravity payloads wrapped below a top-level `response` field are both recognized. SSE uses a bounded per-event buffer, tracks image parts for the request, de-duplicates cumulative chunks, and adds the field only to the terminal usage-bearing event. Identity, gzip, and deflate request/response bodies are handled correctly; unsupported content encodings pass through unchanged.

## Run

```sh
export UPSTREAM_BASE_URL="https://generativelanguage.googleapis.com"
export UPSTREAM_API_KEY="your-gemini-key" # optional if callers provide x-goog-api-key
go run ./cmd/image-token-filler
```

The listener defaults to `:8080`. Health checks are available at `GET /healthz`.

```sh
docker run --rm -p 8080:8080 \
  -e UPSTREAM_BASE_URL="http://cliproxyapi:8317" \
  ghcr.io/ai-trash/image-token-filler:latest
```

## Docker Compose: Sub2API → image-token-filler → CPA → Antigravity

Add `image-token-filler` between the existing Sub2API and CPA services. The example below shows the relevant services and network wiring; keep the database, Redis, CPA credentials, and Sub2API environment from your existing Compose deployment.

```yaml
services:
  sub2api:
    image: weishaw/sub2api:latest
    depends_on:
      image-token-filler:
        condition: service_healthy
    networks:
      - ai-proxy

  image-token-filler:
    image: ghcr.io/ai-trash/image-token-filler:latest
    restart: unless-stopped
    environment:
      LISTEN_ADDR: ":8080"
      UPSTREAM_BASE_URL: "http://cpa:8317"
      LOG_LEVEL: "info"
    expose:
      - "8080"
    depends_on:
      - cpa
    healthcheck:
      test: ["CMD", "wget", "--quiet", "--tries=1", "--spider", "http://127.0.0.1:8080/healthz"]
      interval: 30s
      timeout: 3s
      retries: 3
      start_period: 5s
    networks:
      - ai-proxy

  cpa:
    image: ${CLI_PROXY_IMAGE:-eceasy/cli-proxy-api:latest}
    restart: unless-stopped
    expose:
      - "8317"
    volumes:
      - ./cpa/config.yaml:/CLIProxyAPI/config.yaml:ro
      - ./cpa/auths:/root/.cli-proxy-api
    networks:
      - ai-proxy

networks:
  ai-proxy:
```

Then configure the Gemini account or channel in Sub2API as follows:

1. Set its base URL to `http://image-token-filler:8080`. Do not point Sub2API directly at `http://cpa:8317`.
2. Keep the native endpoint path `/v1beta/models/{model}:generateContent` or `/v1beta/models/{model}:streamGenerateContent`.
3. Configure the Antigravity account in CPA normally. The filler forwards the unchanged request to CPA, then fills the returned Gemini usage detail.

The expected request logs are:

```json
{"level":"INFO","msg":"request eligibility evaluated","method":"POST","path":"/v1beta/models/gemini-3.1-flash-image:streamGenerateContent","eligible":true}
{"level":"INFO","msg":"upstream response received","status":200,"content_type":"text/event-stream","eligible":true}
{"level":"INFO","msg":"response fill completed","changed":true,"transport":"sse","usage_events":1,"images_observed":1,"oversized_events":0}
```

`eligible:false` means the method, path, or model did not match. `changed:false` means the response had no detectable image, no usable usage metadata, or already contained an `IMAGE` detail. If `oversized_events` is positive and `images_observed` is zero, raise `MAX_SSE_EVENT_BYTES` above the largest encoded image event.

## Placement

### Direct Gemini

Point a native Gemini client at this service and set `UPSTREAM_BASE_URL=https://generativelanguage.googleapis.com`. Callers may continue to send `x-goog-api-key`; if they do not, set `UPSTREAM_API_KEY` on the middleware.

```sh
curl http://localhost:8080/v1beta/models/gemini-3.1-flash-image:generateContent \
  -H "x-goog-api-key: $GEMINI_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"contents":[{"parts":[{"text":"Draw a red cube"}]}],"generationConfig":{"imageConfig":{"imageSize":"2K"}}}'
```

### Antigravity or CLIProxyAPI

Place this service in front of the native Gemini endpoint exposed by Antigravity or CLIProxyAPI. Preserve the client path and set the upstream base URL to that proxy, for example `UPSTREAM_BASE_URL=http://cliproxyapi:8317`. The middleware only adjusts a missing detail after the upstream returns an actual image.

### Sub2API

Configure Sub2API's native Gemini upstream/base URL to point at this middleware. Configure this middleware's `UPSTREAM_BASE_URL` to the existing CLIProxyAPI or Antigravity endpoint. Sub2API receives the unchanged output totals plus an `IMAGE` candidate detail and can populate `image_output_tokens` at its configured image-output price.

### Billing invariant

This middleware never increases or recomputes `candidatesTokenCount`, `thoughtsTokenCount`, `totalTokenCount`, or any other total. It only adds a missing `IMAGE` element to `usageMetadata.candidatesTokensDetails`, capped at the positive `candidatesTokenCount` when present. Sub2API computes ordinary output as total output minus image output, so this detail reclassifies existing output tokens as image output and does not duplicate billing.

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | Listener address. |
| `UPSTREAM_BASE_URL` | `https://generativelanguage.googleapis.com` | Native Gemini-compatible upstream. |
| `UPSTREAM_API_KEY` | empty | Optional fallback `x-goog-api-key`; never logged. |
| `MAX_REQUEST_BODY_BYTES` | `33554432` | Maximum buffered request size. |
| `MAX_RESPONSE_BODY_BYTES` | `67108864` | Maximum buffered non-stream response and decoded body size. |
| `MAX_SSE_EVENT_BYTES` | `67108864` | Maximum buffered SSE event size. Larger events pass through and increment `oversized_events`. |
| `READ_HEADER_TIMEOUT` | `10s` | Inbound HTTP header timeout. |
| `IDLE_TIMEOUT` | `2m` | Inbound and upstream idle timeout. |
| `UPSTREAM_DIAL_TIMEOUT` | `10s` | Upstream dial/TLS timeout. |
| `UPSTREAM_RESPONSE_HEADER_TIMEOUT` | `30s` | Upstream response-header timeout. |
| `SHUTDOWN_TIMEOUT` | `10s` | Graceful shutdown allowance. |
| `LOG_LEVEL` | `info` | Structured JSON log level. |

Logs deliberately omit API keys, authorization values, prompts, query values, and base64 image payloads.

## Development

```sh
go vet ./...
go test -race -shuffle=on -count=1 ./...
go build -trimpath -o bin/image-token-filler ./cmd/image-token-filler
docker build -t image-token-filler:local .
```

GitHub Actions validates Go and the container on pull requests and `main`. Pushes to `main` and `v*` tags publish `linux/amd64` and `linux/arm64` images to `ghcr.io/ai-trash/image-token-filler` with `latest`, branch, semantic-version, and SHA tags as applicable.

## Sources

- [Gemini Developer API pricing](https://ai.google.dev/gemini-api/docs/pricing)
- [Gemini image generation](https://ai.google.dev/gemini-api/docs/image-generation)
- [GenerateContent response schema](https://cloud.google.com/vertex-ai/generative-ai/docs/reference/rest/v1/GenerateContentResponse)

## License

This project is licensed under the GNU Affero General Public License v3.0. See [LICENSE](LICENSE).
