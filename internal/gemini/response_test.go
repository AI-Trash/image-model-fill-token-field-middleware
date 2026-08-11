package gemini

import (
	"encoding/json"
	"testing"
)

func TestAugmentResponse_adds_image_detail_when_image_output_has_no_detail(t *testing.T) {
	// Given
	response := []byte(`{
		"candidates":[{"content":{"parts":[{"text":"created"},{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],
		"usageMetadata":{"candidatesTokenCount":1500}
	}`)

	// When
	actual, changed := augmentResponse(response, imageTokens1K)

	// Then
	if !changed {
		t.Fatal("expected the response to be augmented")
	}

	var decoded struct {
		UsageMetadata struct {
			CandidatesTokensDetails []struct {
				Modality   string `json:"modality"`
				TokenCount int64  `json:"tokenCount"`
			} `json:"candidatesTokensDetails"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(actual, &decoded); err != nil {
		t.Fatalf("decode augmented response: %v", err)
	}
	if len(decoded.UsageMetadata.CandidatesTokensDetails) != 1 {
		t.Fatalf("detail count = %d, want 1", len(decoded.UsageMetadata.CandidatesTokensDetails))
	}
	detail := decoded.UsageMetadata.CandidatesTokensDetails[0]
	if detail.Modality != "IMAGE" || detail.TokenCount != 1120 {
		t.Fatalf("detail = %#v, want IMAGE/1120", detail)
	}
}

func TestAugmentResponse_preserves_existing_image_detail(t *testing.T) {
	// Given
	response := []byte(`{
		"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],
		"usageMetadata":{"candidatesTokenCount":1120,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":99}]}
	}`)

	// When
	actual, changed := augmentResponse(response, imageTokens1K)

	// Then
	if changed {
		t.Fatal("expected an existing IMAGE detail to remain untouched")
	}
	if string(actual) != string(response) {
		t.Fatal("expected upstream JSON bytes to be preserved")
	}
}

func TestAugmentResponse_counts_multiple_images_and_caps_to_candidate_total(t *testing.T) {
	// Given
	response := []byte(`{
		"candidates":[{"content":{"parts":[
			{"inlineData":{"mimeType":"image/png","data":"aW1hZ2UtMQ=="}},
			{"inline_data":{"mime_type":"image/jpeg","data":"aW1hZ2UtMg=="}}
		]}}],
		"usageMetadata":{"candidatesTokenCount":2000}
	}`)

	// When
	actual, changed := augmentResponse(response, imageTokens2K)

	// Then
	if !changed {
		t.Fatal("expected image details to be added")
	}
	var decoded struct {
		UsageMetadata struct {
			CandidatesTokensDetails []struct {
				TokenCount int64 `json:"tokenCount"`
			} `json:"candidatesTokensDetails"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(actual, &decoded); err != nil {
		t.Fatalf("decode augmented response: %v", err)
	}
	if decoded.UsageMetadata.CandidatesTokensDetails[0].TokenCount != 2000 {
		t.Fatalf("token count = %d, want capped 2000", decoded.UsageMetadata.CandidatesTokensDetails[0].TokenCount)
	}
}

func TestAugmentResponse_leaves_malformed_and_non_image_payloads_unchanged(t *testing.T) {
	tests := []struct {
		name     string
		response []byte
	}{
		{"malformed JSON", []byte(`{"candidates":`)},
		{"text inline data", []byte(`{
			"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"text/plain","data":"dGV4dA=="}}]}}],
			"usageMetadata":{"candidatesTokenCount":1120}
		}`)},
		{"empty image data", []byte(`{
			"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":""}}]}}],
			"usageMetadata":{"candidatesTokenCount":1120}
		}`)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// When
			actual, changed := augmentResponse(test.response, imageTokens1K)

			// Then
			if changed {
				t.Fatal("expected payload to pass through unchanged")
			}
			if string(actual) != string(test.response) {
				t.Fatal("expected upstream JSON bytes to be preserved")
			}
		})
	}
}
