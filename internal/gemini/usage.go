package gemini

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
)

const (
	imageTokens512 int64 = 747
	imageTokens1K  int64 = 1120
	imageTokens2K  int64 = 1680
	imageTokens4K  int64 = 2520
)

type responseObject map[string]json.RawMessage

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

func augmentResponseForImageCount(response []byte, imageCount, perImageTokens int64) ([]byte, bool) {
	if imageCount < 1 || perImageTokens < 1 {
		return response, false
	}

	var root responseObject
	if json.Unmarshal(response, &root) != nil {
		return response, false
	}
	target, wrapped := nestedResponseObject(root)
	usageKey, usage, found := selectUsageMetadata(target)
	if !found {
		return response, false
	}

	details, detailsKey, hasImageDetail, ok := selectTokenDetails(usage)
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
	usage[detailsKey] = updatedDetails
	updatedUsage, err := json.Marshal(usage)
	if err != nil {
		return response, false
	}
	target[usageKey] = updatedUsage
	if wrapped {
		wrappedResponse, err := json.Marshal(target)
		if err != nil {
			return response, false
		}
		root["response"] = wrappedResponse
	}
	updatedResponse, err := json.Marshal(root)
	if err != nil {
		return response, false
	}
	return updatedResponse, true
}

func nestedResponseObject(root responseObject) (responseObject, bool) {
	raw, found := root["response"]
	if !found {
		return root, false
	}
	var nested responseObject
	if json.Unmarshal(raw, &nested) != nil {
		return root, false
	}
	return nested, true
}

func selectUsageMetadata(root responseObject) (string, responseObject, bool) {
	var fallbackKey string
	var fallback responseObject
	malformedDetails := false
	for _, key := range []string{"usageMetadata", "usage_metadata"} {
		raw, found := root[key]
		if !found {
			continue
		}
		var usage responseObject
		if json.Unmarshal(raw, &usage) != nil {
			continue
		}
		if fallbackKey == "" {
			fallbackKey = key
			fallback = usage
		}
		_, _, hasImage, ok := selectTokenDetails(usage)
		if !ok {
			malformedDetails = true
			continue
		}
		if hasImage {
			return key, usage, true
		}
	}
	if fallbackKey == "" || malformedDetails {
		return "", nil, false
	}
	return fallbackKey, fallback, true
}

func selectTokenDetails(usage responseObject) ([]json.RawMessage, string, bool, bool) {
	var selected []json.RawMessage
	selectedKey := ""
	for _, key := range []string{"candidatesTokensDetails", "candidates_tokens_details"} {
		raw, found := usage[key]
		if !found {
			continue
		}
		details, hasImage, ok := parseTokenDetails(raw)
		if !ok {
			return nil, "", false, false
		}
		if hasImage {
			return details, key, true, true
		}
		if selectedKey == "" {
			selectedKey = key
			selected = details
		}
	}
	if selectedKey == "" {
		selectedKey = "candidatesTokensDetails"
	}
	return selected, selectedKey, false, true
}

func parseTokenDetails(raw json.RawMessage) ([]json.RawMessage, bool, bool) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false, true
	}
	var details []json.RawMessage
	if json.Unmarshal(raw, &details) != nil {
		return nil, false, false
	}
	for _, detail := range details {
		var decoded tokenDetail
		if json.Unmarshal(detail, &decoded) == nil && strings.EqualFold(strings.TrimSpace(decoded.Modality), "IMAGE") {
			return details, true, true
		}
	}
	return details, false, true
}

func cappedImageTokens(imageCount, perImageTokens int64, usage responseObject) int64 {
	if imageCount > math.MaxInt64/perImageTokens {
		return positiveCandidateTotal(usage)
	}
	inferred := imageCount * perImageTokens
	if total := positiveCandidateTotal(usage); total > 0 && inferred > total {
		return total
	}
	return inferred
}

func positiveCandidateTotal(usage responseObject) int64 {
	for _, key := range []string{"candidatesTokenCount", "candidates_token_count"} {
		raw, found := usage[key]
		if !found {
			continue
		}
		var total int64
		if json.Unmarshal(raw, &total) == nil && total > 0 {
			return total
		}
	}
	return 0
}

func marshalInjectedDetail(detailsKey string, tokens int64) (json.RawMessage, error) {
	if detailsKey == "candidates_tokens_details" {
		return json.Marshal(injectedSnakeTokenDetail{Modality: "IMAGE", TokenCount: tokens})
	}
	return json.Marshal(injectedTokenDetail{Modality: "IMAGE", TokenCount: tokens})
}
