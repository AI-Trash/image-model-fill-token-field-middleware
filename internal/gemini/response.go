package gemini

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

const (
	imageTokens512 int64 = 747
	imageTokens1K  int64 = 1120
	imageTokens2K  int64 = 1680
	imageTokens4K  int64 = 2520
)

type responseObject map[string]json.RawMessage

type responsePayload struct {
	Candidates []responseCandidate `json:"candidates"`
}

type responseCandidate struct {
	Index   *int            `json:"index"`
	Content responseContent `json:"content"`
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

type tokenDetail struct {
	Modality string `json:"modality"`
}

type injectedTokenDetail struct {
	Modality   string `json:"modality"`
	TokenCount int64  `json:"tokenCount"`
}

type injectedSnakeTokenDetail struct {
	Modality   string `json:"modality"`
	TokenCount int64  `json:"token_count"`
}

type StreamObserver struct {
	seenImageOccurrences map[string]int
	imageCount           int64
}

func NewStreamObserver() *StreamObserver {
	return &StreamObserver{seenImageOccurrences: make(map[string]int)}
}

func (observer *StreamObserver) Observe(response []byte) {
	current := make(map[string]int)
	for _, image := range imageParts(response) {
		current[image.key]++
	}
	for key, occurrences := range current {
		if occurrences > observer.seenImageOccurrences[key] {
			observer.imageCount += int64(occurrences - observer.seenImageOccurrences[key])
			observer.seenImageOccurrences[key] = occurrences
		}
	}
}

func (observer *StreamObserver) AugmentTerminalUsage(response []byte, perImageTokens int64) ([]byte, bool) {
	return augmentResponseForImageCount(response, observer.imageCount, perImageTokens)
}

func HasUsageMetadata(response []byte) bool {
	var root responseObject
	if json.Unmarshal(response, &root) != nil {
		return false
	}
	_, usageRaw, found := firstRaw(root, "usageMetadata", "usage_metadata")
	if !found {
		return false
	}
	var usage responseObject
	return json.Unmarshal(usageRaw, &usage) == nil
}

func augmentResponse(response []byte, perImageTokens int64) ([]byte, bool) {
	return augmentResponseForImageCount(response, countImageParts(response), perImageTokens)
}

func augmentResponseForImageCount(response []byte, imageCount, perImageTokens int64) ([]byte, bool) {
	if imageCount < 1 || perImageTokens < 1 {
		return response, false
	}

	var root responseObject
	if json.Unmarshal(response, &root) != nil {
		return response, false
	}

	usageKey, usageRaw, found := firstRaw(root, "usageMetadata", "usage_metadata")
	if !found {
		return response, false
	}

	var usage responseObject
	if json.Unmarshal(usageRaw, &usage) != nil {
		return response, false
	}

	detailsKey, detailsRaw, hasDetails := firstRaw(usage, "candidatesTokensDetails", "candidates_tokens_details")
	details, hasImageDetail, ok := parseTokenDetails(detailsRaw, hasDetails)
	if !ok || hasImageDetail {
		return response, false
	}

	inferred := cappedImageTokens(imageCount, perImageTokens, usage)
	if inferred < 1 {
		return response, false
	}

	newDetail, err := marshalInjectedDetail(detailsKey, inferred)
	if err != nil {
		return response, false
	}
	details = append(details, newDetail)
	updatedDetails, err := json.Marshal(details)
	if err != nil {
		return response, false
	}
	if !hasDetails {
		detailsKey = "candidatesTokensDetails"
	}
	usage[detailsKey] = updatedDetails
	updatedUsage, err := json.Marshal(usage)
	if err != nil {
		return response, false
	}
	root[usageKey] = updatedUsage
	updatedResponse, err := json.Marshal(root)
	if err != nil {
		return response, false
	}
	return updatedResponse, true
}

func countImageParts(response []byte) int64 {
	return int64(len(imageParts(response)))
}

type outputImage struct {
	key string
}

func imageParts(response []byte) []outputImage {
	var payload responsePayload
	if json.Unmarshal(response, &payload) != nil {
		return nil
	}

	images := make([]outputImage, 0)
	for candidatePosition, candidate := range payload.Candidates {
		candidateKey := strconv.Itoa(candidatePosition)
		if candidate.Index != nil {
			candidateKey = strconv.Itoa(*candidate.Index)
		}
		for _, part := range candidate.Content.Parts {
			if data, ok := part.imageData(); ok {
				digest := sha256.Sum256([]byte(data.MIMEType + "\x00" + data.Data))
				images = append(images, outputImage{key: candidateKey + "\x00" + string(digest[:])})
			}
		}
	}
	return images
}

func (part responsePart) isImage() bool {
	_, ok := part.imageData()
	return ok
}

func (part responsePart) imageData() (inlineData, bool) {
	data := part.InlineData
	if data == nil {
		data = part.InlineDataSnake
	}
	if data == nil || strings.TrimSpace(data.Data) == "" {
		return inlineData{}, false
	}

	mimeType := data.MIMEType
	if mimeType == "" {
		mimeType = data.MIMETypeSnake
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
		return inlineData{}, false
	}
	return inlineData{MIMEType: mimeType, Data: data.Data}, true
}

func firstRaw(object responseObject, keys ...string) (string, json.RawMessage, bool) {
	for _, key := range keys {
		if raw, ok := object[key]; ok {
			return key, raw, true
		}
	}
	return "", nil, false
}

func parseTokenDetails(raw json.RawMessage, found bool) ([]json.RawMessage, bool, bool) {
	if !found || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false, true
	}

	var details []json.RawMessage
	if json.Unmarshal(raw, &details) != nil {
		return nil, false, false
	}
	for _, detail := range details {
		var decoded tokenDetail
		if json.Unmarshal(detail, &decoded) != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(decoded.Modality), "IMAGE") {
			return details, true, true
		}
	}
	return details, false, true
}

func cappedImageTokens(imageCount, perImageTokens int64, usage responseObject) int64 {
	if imageCount > math.MaxInt64/perImageTokens {
		return math.MaxInt64
	}
	inferred := imageCount * perImageTokens
	_, raw, found := firstRaw(usage, "candidatesTokenCount", "candidates_token_count")
	if !found {
		return inferred
	}

	var total int64
	if json.Unmarshal(raw, &total) != nil || total < 1 || inferred <= total {
		return inferred
	}
	return total
}

func marshalInjectedDetail(detailsKey string, tokens int64) (json.RawMessage, error) {
	if detailsKey == "candidates_tokens_details" {
		return json.Marshal(injectedSnakeTokenDetail{Modality: "IMAGE", TokenCount: tokens})
	}
	return json.Marshal(injectedTokenDetail{Modality: "IMAGE", TokenCount: tokens})
}
