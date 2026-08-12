package gemini

import (
	"crypto/sha256"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/AI-Trash/image-token-filler/internal/filler"
)

type responsePayload struct {
	Candidates []responseCandidate `json:"candidates"`
}

type responseCandidate struct {
	Index        *int            `json:"index"`
	Content      responseContent `json:"content"`
	FinishReason string          `json:"finishReason"`
}

type responseContent struct {
	Parts []responsePart `json:"parts"`
}

type responsePart struct {
	InlineData      *inlineData `json:"inlineData"`
	InlineDataSnake *inlineData `json:"inline_data"`
}

type inlineData struct {
	MIMEType      string `json:"mimeType"`
	MIMETypeSnake string `json:"mime_type"`
	Data          string `json:"data"`
}

type StreamObserver struct {
	perImageTokens       int64
	seenImageOccurrences map[string]int
	imageCount           int64
}

type responseObserver struct {
	stream *StreamObserver
}

func NewStreamObserver(perImageTokens ...int64) *StreamObserver {
	selectedTokens := imageTokens1K
	if len(perImageTokens) > 0 && perImageTokens[0] > 0 {
		selectedTokens = perImageTokens[0]
	}
	return &StreamObserver{
		perImageTokens:       selectedTokens,
		seenImageOccurrences: make(map[string]int),
	}
}

func NewResponseObserver(perImageTokens int64) filler.ResponseObserver {
	return responseObserver{stream: NewStreamObserver(perImageTokens)}
}

func (observer *StreamObserver) Observe(response []byte) int64 {
	current := make(map[string]int)
	var observed int64
	for _, image := range imageParts(response) {
		current[image.key]++
	}
	for key, occurrences := range current {
		if occurrences > observer.seenImageOccurrences[key] {
			delta := int64(occurrences - observer.seenImageOccurrences[key])
			observer.imageCount += delta
			observed += delta
			observer.seenImageOccurrences[key] = occurrences
		}
	}
	return observed
}

func (observer responseObserver) Observe(response []byte) (filler.ResponseObservation, error) {
	images := observer.stream.Observe(response)
	return filler.ResponseObservation{
		UsageBearing: usageMetadataPresent(response),
		Terminal:     terminalResponse(response),
		Images:       images,
	}, nil
}

func (observer responseObserver) FillMissing(response []byte) ([]byte, bool, error) {
	updated, changed := augmentResponseForImageCount(response, observer.stream.imageCount, observer.stream.perImageTokens)
	return updated, changed, nil
}

func (observer *StreamObserver) AugmentTerminalUsage(response []byte, perImageTokens int64) ([]byte, bool) {
	return augmentResponseForImageCount(response, observer.imageCount, perImageTokens)
}

func augmentResponse(response []byte, perImageTokens int64) ([]byte, bool) {
	return augmentResponseForImageCount(response, countImageParts(response), perImageTokens)
}

type outputImage struct {
	key string
}

func countImageParts(response []byte) int64 {
	return int64(len(imageParts(response)))
}

func imageParts(response []byte) []outputImage {
	var payload responsePayload
	root, ok := responseObjectRoot(response)
	if !ok || json.Unmarshal(root, &payload) != nil {
		return nil
	}

	images := make([]outputImage, 0)
	for candidatePosition, candidate := range payload.Candidates {
		candidateKey := strconv.Itoa(candidatePosition)
		if candidate.Index != nil {
			candidateKey = strconv.Itoa(*candidate.Index)
		}
		for _, part := range candidate.Content.Parts {
			data, ok := part.imageData()
			if !ok {
				continue
			}
			digest := sha256.Sum256([]byte(data.MIMEType + "\x00" + data.Data))
			images = append(images, outputImage{key: candidateKey + "\x00" + string(digest[:])})
		}
	}
	return images
}

func (part responsePart) imageData() (inlineData, bool) {
	for _, data := range []*inlineData{part.InlineData, part.InlineDataSnake} {
		if data == nil || strings.TrimSpace(data.Data) == "" {
			continue
		}
		mimeType := data.MIMEType
		if mimeType == "" {
			mimeType = data.MIMETypeSnake
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
			return inlineData{MIMEType: mimeType, Data: data.Data}, true
		}
	}
	return inlineData{}, false
}

func usageMetadataPresent(response []byte) bool {
	rootBytes, ok := responseObjectRoot(response)
	if !ok {
		return false
	}
	var root responseObject
	if json.Unmarshal(rootBytes, &root) != nil {
		return false
	}
	for _, key := range []string{"usageMetadata", "usage_metadata"} {
		raw, found := root[key]
		if !found {
			continue
		}
		var usage responseObject
		if json.Unmarshal(raw, &usage) == nil {
			return true
		}
	}
	return false
}

func terminalResponse(response []byte) bool {
	root, ok := responseObjectRoot(response)
	if !ok {
		return false
	}
	var payload responsePayload
	if json.Unmarshal(root, &payload) != nil {
		return false
	}
	for _, candidate := range payload.Candidates {
		if strings.TrimSpace(candidate.FinishReason) != "" {
			return true
		}
	}
	return false
}

func responseObjectRoot(response []byte) ([]byte, bool) {
	var root responseObject
	if json.Unmarshal(response, &root) != nil {
		return nil, false
	}
	raw, found := root["response"]
	if !found {
		return response, true
	}
	var nested responseObject
	if json.Unmarshal(raw, &nested) != nil {
		return response, true
	}
	return raw, true
}
