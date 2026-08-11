package proxy

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandler_fills_missing_image_detail_inside_antigravity_response_wrapper(t *testing.T) {
	// Given
	handler := handlerForUpstream(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, err := writer.Write([]byte(`{
			"response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],"usageMetadata":{"candidatesTokenCount":2000}}
		}`))
		if err != nil {
			t.Errorf("write upstream response: %v", err)
		}
	})
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/gemini-3.1-flash-image:generateContent",
		bytes.NewBufferString(`{"contents":[]}`),
	)
	recorder := httptest.NewRecorder()

	// When
	handler.ServeHTTP(recorder, request)

	// Then
	if got := wrappedResponseImageTokens(t, recorder.Body.Bytes()); got != 1120 {
		t.Fatalf("wrapped IMAGE tokens = %d, want 1120", got)
	}
}

func TestHandler_logs_request_and_fill_decisions(t *testing.T) {
	// Given
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	handler := handlerForUpstreamWithLogger(t, logger, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, err := writer.Write([]byte(`{
			"response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],"usageMetadata":{"candidatesTokenCount":2000}}
		}`))
		if err != nil {
			t.Errorf("write upstream response: %v", err)
		}
	})
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/gemini-3.1-flash-image:generateContent",
		bytes.NewBufferString(`{"contents":[]}`),
	)
	recorder := httptest.NewRecorder()

	// When
	handler.ServeHTTP(recorder, request)

	// Then
	decisions := make(map[string]map[string]any)
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var record map[string]any
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatalf("decode log record: %v", err)
		}
		message, _ := record["msg"].(string)
		decisions[message] = record
	}
	if eligible, _ := decisions["request eligibility evaluated"]["eligible"].(bool); !eligible {
		t.Fatal("expected eligible request decision log")
	}
	if changed, _ := decisions["response fill completed"]["changed"].(bool); !changed {
		t.Fatal("expected changed response decision log")
	}
}

func wrappedResponseImageTokens(t *testing.T, response []byte) int64 {
	t.Helper()
	var decoded struct {
		Response struct {
			UsageMetadata struct {
				CandidatesTokensDetails []struct {
					Modality   string `json:"modality"`
					TokenCount int64  `json:"tokenCount"`
				} `json:"candidatesTokensDetails"`
			} `json:"usageMetadata"`
		} `json:"response"`
	}
	if err := json.Unmarshal(response, &decoded); err != nil {
		t.Fatalf("decode wrapped response: %v", err)
	}
	for _, detail := range decoded.Response.UsageMetadata.CandidatesTokensDetails {
		if detail.Modality == "IMAGE" {
			return detail.TokenCount
		}
	}
	t.Fatal("expected an IMAGE token detail in wrapped response")
	return 0
}
