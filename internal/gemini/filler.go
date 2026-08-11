package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/AI-Trash/image-model-fill-token-field-middleware/internal/filler"
)

type modelFiller struct {
	model string
}

type requestMatch struct {
	model string
}

type requestContext struct {
	perImageTokens int64
}

func NewFillers() []filler.Filler {
	return []filler.Filler{
		modelFiller{model: stableModel},
		modelFiller{model: previewModel},
	}
}

func (requestMatch) FillerRequestMatch() {}

func (requestContext) FillerRequestContext() {}

func (model modelFiller) MatchRequest(request *http.Request) (filler.RequestMatch, bool) {
	if request.Method != http.MethodPost {
		return nil, false
	}
	modelName, _, ok := nativeModelFromPath(request.URL.Path)
	if !ok || modelName != model.model {
		return nil, false
	}
	return requestMatch{model: modelName}, true
}

func (model modelFiller) ParseRequest(
	_ context.Context,
	match filler.RequestMatch,
	body []byte,
) (filler.RequestContext, error) {
	requestMatch, ok := match.(requestMatch)
	if !ok || requestMatch.model != model.model {
		return nil, fmt.Errorf("unsupported Gemini request match")
	}

	var payload requestPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse Gemini request: %w", err)
	}
	return requestContext{perImageTokens: imageTokensForSize(payload.requestedImageSize())}, nil
}

func (model modelFiller) NewResponseObserver(
	_ context.Context,
	request filler.RequestContext,
) (filler.ResponseObserver, error) {
	parsed, ok := request.(requestContext)
	if !ok {
		return nil, fmt.Errorf("unsupported Gemini request context")
	}
	return NewResponseObserver(parsed.perImageTokens), nil
}
