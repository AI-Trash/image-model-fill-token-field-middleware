# AGENTS.md

Go HTTP reverse proxy for Gemini 3.1 Flash Image token-detail normalization.

## Commands
- `go vet ./...`
- `go test -race -shuffle=on -count=1 ./...`
- `go build -trimpath -o bin/image-model-fill-token-field-middleware ./cmd/image-model-fill-token-field-middleware`
- `docker build -t image-model-fill-token-field-middleware:local .`

## Architecture
- `cmd/` contains the process entrypoint.
- `internal/proxy/` owns request forwarding and bounded response transforms.
- `internal/gemini/` owns supported-model parsing and token inference.
- `internal/config/` owns environment parsing.
- `internal/filler/` owns provider-neutral filler and response-observer contracts.

## Conventions
- Use `slog` without request bodies, prompts, credentials, or base64 image data.
- Preserve upstream content unless a supported Gemini response lacks an IMAGE detail.
- Keep source files below 250 non-comment lines.
