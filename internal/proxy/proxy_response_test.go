package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AI-Trash/image-token-filler/internal/config"
	"github.com/AI-Trash/image-token-filler/internal/filler"
	"github.com/AI-Trash/image-token-filler/internal/gemini"
)

func TestHandler_fills_missing_image_detail_for_stable_and_preview_models(t *testing.T) {
	tests := []struct {
		name       string
		model      string
		imageSize  string
		wantTokens int64
	}{
		{"stable", "gemini-3.1-flash-image", "1K", 1120},
		{"preview", "gemini-3.1-flash-image-preview", "2K", 1680},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Given
			handler := handlerForUpstream(t, func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				_, err := writer.Write([]byte(`{
					"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],
					"usageMetadata":{"candidatesTokenCount":5000}
				}`))
				if err != nil {
					t.Errorf("write upstream response: %v", err)
				}
			})
			request := httptest.NewRequest(
				http.MethodPost,
				"/v1beta/models/"+test.model+":generateContent",
				bytes.NewBufferString(`{"generationConfig":{"imageConfig":{"imageSize":"`+test.imageSize+`"}}}`),
			)
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()

			// When
			handler.ServeHTTP(recorder, request)

			// Then
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", recorder.Code)
			}
			if got := responseImageTokens(t, recorder.Body.Bytes()); got != test.wantTokens {
				t.Fatalf("IMAGE tokens = %d, want %d", got, test.wantTokens)
			}
		})
	}
}

func TestHandler_passes_unrelated_models_through_with_request_data(t *testing.T) {
	// Given
	upstreamBody := []byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],"usageMetadata":{"candidatesTokenCount":1120}}`)
	handler := handlerForUpstream(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1beta/models/gemini-2.5-flash:generateContent" {
			t.Errorf("path = %q", request.URL.Path)
		}
		if request.URL.RawQuery != "alt=json" {
			t.Errorf("query = %q", request.URL.RawQuery)
		}
		if request.Header.Get("Authorization") != "Bearer caller-token" {
			t.Errorf("authorization header was not forwarded")
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read upstream request: %v", err)
		}
		if string(body) != `{"contents":[]}` {
			t.Errorf("body = %q", body)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, err = writer.Write(upstreamBody)
		if err != nil {
			t.Errorf("write upstream response: %v", err)
		}
	})
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/gemini-2.5-flash:generateContent?alt=json",
		bytes.NewBufferString(`{"contents":[]}`),
	)
	request.Header.Set("Authorization", "Bearer caller-token")
	recorder := httptest.NewRecorder()

	// When
	handler.ServeHTTP(recorder, request)

	// Then
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if !bytes.Equal(recorder.Body.Bytes(), upstreamBody) {
		t.Fatal("expected unrelated model response bytes to pass through unchanged")
	}
}

func TestHandler_passes_non_post_supported_model_requests_through(t *testing.T) {
	// Given
	upstreamBody := []byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],"usageMetadata":{"candidatesTokenCount":1120}}`)
	handler := handlerForUpstream(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", request.Method)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, err := writer.Write(upstreamBody)
		if err != nil {
			t.Errorf("write upstream response: %v", err)
		}
	})
	request := httptest.NewRequest(http.MethodGet, "/v1beta/models/gemini-3.1-flash-image:generateContent", nil)
	recorder := httptest.NewRecorder()

	// When
	handler.ServeHTTP(recorder, request)

	// Then
	if !bytes.Equal(recorder.Body.Bytes(), upstreamBody) {
		t.Fatal("expected non-POST response bytes to pass through unchanged")
	}
}

func TestHandler_preserves_upstream_image_details_and_error_responses(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       []byte
	}{
		{
			"existing IMAGE detail", http.StatusOK,
			[]byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],"usageMetadata":{"candidatesTokenCount":1120,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":1}]}}`),
		},
		{"upstream error", http.StatusTooManyRequests, []byte(`{"error":{"status":"RESOURCE_EXHAUSTED"}}`)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Given
			handler := handlerForUpstream(t, func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(test.statusCode)
				_, err := writer.Write(test.body)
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
			if recorder.Code != test.statusCode {
				t.Fatalf("status = %d, want %d", recorder.Code, test.statusCode)
			}
			if !bytes.Equal(recorder.Body.Bytes(), test.body) {
				t.Fatal("expected upstream response bytes to remain unchanged")
			}
		})
	}
}

func TestHandler_writes_upstream_status_when_buffered_response_read_fails(t *testing.T) {
	// Given
	handler := handlerForUpstream(t, func(http.ResponseWriter, *http.Request) {})
	response := &http.Response{
		StatusCode: http.StatusBadGateway,
		Header:     http.Header{"Content-Type": []string{"application/json"}, "Content-Length": []string{"100"}},
		Body:       io.NopCloser(&failingReader{data: []byte(`{"partial":true}`)}),
	}
	recorder := httptest.NewRecorder()

	// When
	handler.copyJSONResponse(recorder, response, gemini.NewResponseObserver(1120))

	// Then
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadGateway)
	}
	if !bytes.Equal(recorder.Body.Bytes(), []byte(`{"partial":true}`)) {
		t.Fatalf("body = %q", recorder.Body.Bytes())
	}
	if recorder.Header().Get("Content-Length") != "" {
		t.Fatal("expected partial response to remove stale content length")
	}
}

type failingReader struct {
	data []byte
	read bool
}

func (reader *failingReader) Read(destination []byte) (int, error) {
	if reader.read {
		return 0, errors.New("upstream read failed")
	}
	reader.read = true
	count := copy(destination, reader.data)
	return count, nil
}

func handlerForUpstream(t *testing.T, upstream http.HandlerFunc) *Handler {
	return handlerForUpstreamWithLogger(t, slog.New(slog.DiscardHandler), upstream)
}

func handlerForUpstreamWithLogger(t *testing.T, logger *slog.Logger, upstream http.HandlerFunc) *Handler {
	t.Helper()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	proxyConfig := config.Default()
	proxyConfig.UpstreamBaseURL = server.URL
	handler, err := New(
		proxyConfig,
		logger,
		filler.NewRegistry(gemini.NewFillers()...),
	)
	if err != nil {
		t.Fatalf("create proxy: %v", err)
	}
	return handler
}

func responseImageTokens(t *testing.T, response []byte) int64 {
	t.Helper()
	var decoded struct {
		UsageMetadata struct {
			CandidatesTokensDetails []struct {
				Modality   string `json:"modality"`
				TokenCount int64  `json:"tokenCount"`
			} `json:"candidatesTokensDetails"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(response, &decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	for _, detail := range decoded.UsageMetadata.CandidatesTokensDetails {
		if detail.Modality == "IMAGE" {
			return detail.TokenCount
		}
	}
	t.Fatal("expected an IMAGE token detail")
	return 0
}
