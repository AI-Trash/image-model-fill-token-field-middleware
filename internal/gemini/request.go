package gemini

import (
	"encoding/json"
	"net/url"
	"strings"
)

const (
	stableModel  = "gemini-3.1-flash-image"
	previewModel = "gemini-3.1-flash-image-preview"
)

type RequestMetadata struct {
	perImageTokens int64
	streaming      bool
}

type requestPayload struct {
	GenerationConfig      *generationConfig `json:"generationConfig"`
	GenerationConfigSnake *generationConfig `json:"generation_config"`
}

type generationConfig struct {
	ImageConfig      *imageConfig `json:"imageConfig"`
	ImageConfigSnake *imageConfig `json:"image_config"`
}

type imageConfig struct {
	ImageSize      string `json:"imageSize"`
	ImageSizeSnake string `json:"image_size"`
}

func InspectRequest(path string, body []byte) (RequestMetadata, bool) {
	model, streaming, ok := nativeModelFromPath(path)
	if !ok || !isSupportedModel(model) {
		return RequestMetadata{}, false
	}

	var payload requestPayload
	if json.Unmarshal(body, &payload) != nil {
		return RequestMetadata{}, false
	}

	return RequestMetadata{
		perImageTokens: imageTokensForSize(payload.requestedImageSize()),
		streaming:      streaming,
	}, true
}

func (metadata RequestMetadata) PerImageTokens() int64 {
	return metadata.perImageTokens
}

func (metadata RequestMetadata) IsStreamingRoute() bool {
	return metadata.streaming
}

func nativeModelFromPath(path string) (string, bool, bool) {
	pathWithoutAction, streaming, ok := trimNativeAction(path)
	if !ok {
		return "", false, false
	}

	const modelsMarker = "/models/"
	modelIndex := strings.LastIndex(pathWithoutAction, modelsMarker)
	if modelIndex < 0 || !strings.Contains(pathWithoutAction[:modelIndex+1], "/v1beta/") {
		return "", false, false
	}

	modelPath, err := url.PathUnescape(pathWithoutAction[modelIndex+len(modelsMarker):])
	if err != nil {
		return "", false, false
	}
	segments := strings.Split(strings.Trim(modelPath, "/"), "/")
	if len(segments) == 0 || segments[len(segments)-1] == "" {
		return "", false, false
	}
	return strings.ToLower(segments[len(segments)-1]), streaming, true
}

func trimNativeAction(path string) (string, bool, bool) {
	if strings.HasSuffix(path, ":streamGenerateContent") {
		return strings.TrimSuffix(path, ":streamGenerateContent"), true, true
	}
	if strings.HasSuffix(path, ":generateContent") {
		return strings.TrimSuffix(path, ":generateContent"), false, true
	}
	return "", false, false
}

func isSupportedModel(model string) bool {
	return model == stableModel || model == previewModel
}

func (payload requestPayload) requestedImageSize() string {
	config := payload.GenerationConfig
	if config == nil {
		config = payload.GenerationConfigSnake
	}
	if config == nil {
		return ""
	}

	imageConfig := config.ImageConfig
	if imageConfig == nil {
		imageConfig = config.ImageConfigSnake
	}
	if imageConfig == nil {
		return ""
	}
	if imageConfig.ImageSize != "" {
		return imageConfig.ImageSize
	}
	return imageConfig.ImageSizeSnake
}

func imageTokensForSize(imageSize string) int64 {
	switch normalizeImageSize(imageSize) {
	case "512", "0.5k":
		return imageTokens512
	case "2k", "2048":
		return imageTokens2K
	case "4k", "4096":
		return imageTokens4K
	case "1k", "1024", "":
		return imageTokens1K
	default:
		return imageTokens1K
	}
}

func normalizeImageSize(imageSize string) string {
	normalized := strings.ToLower(strings.TrimSpace(imageSize))
	normalized = strings.TrimSuffix(normalized, "px")
	return strings.ReplaceAll(normalized, " ", "")
}
