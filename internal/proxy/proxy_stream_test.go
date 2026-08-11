package proxy

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandler_fills_terminal_stream_usage_without_double_counting_cumulative_images(t *testing.T) {
	// Given
	handler := handlerForUpstream(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := writer.(http.Flusher)
		if !ok {
			t.Error("upstream test writer does not support flushing")
			return
		}
		chunks := []string{
			`data: {"candidates":[{"index":0,"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}]}` + "\n\n",
			`data: {"candidates":[{"index":0,"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}]}` + "\n\n",
			`data: {"usageMetadata":{"candidatesTokenCount":2000}}` + "\n\n",
		}
		for _, chunk := range chunks {
			if _, err := fmt.Fprint(writer, chunk); err != nil {
				t.Errorf("write upstream stream: %v", err)
				return
			}
			flusher.Flush()
		}
	})
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/gemini-3.1-flash-image:streamGenerateContent",
		bytes.NewBufferString(`{"generationConfig":{"imageConfig":{"imageSize":"1K"}}}`),
	)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	// When
	handler.ServeHTTP(recorder, request)

	// Then
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if count := strings.Count(recorder.Body.String(), "data:"); count != 3 {
		t.Fatalf("SSE data frame count = %d, want 3", count)
	}
	if got := terminalStreamImageTokens(t, recorder.Body.String()); got != 1120 {
		t.Fatalf("terminal IMAGE tokens = %d, want 1120", got)
	}
}

func terminalStreamImageTokens(t *testing.T, stream string) int64 {
	t.Helper()
	frames := strings.Split(stream, "\n\n")
	for _, frame := range frames {
		if !strings.HasPrefix(frame, "data: ") || !strings.Contains(frame, "usageMetadata") {
			continue
		}
		if got := responseImageTokens(t, []byte(strings.TrimPrefix(frame, "data: "))); got > 0 {
			return got
		}
	}
	t.Fatal("expected terminal stream event with an IMAGE token detail")
	return 0
}

func TestHandler_rewrites_gzip_json_response_without_corrupting_content_encoding(t *testing.T) {
	// Given
	handler := handlerForUpstream(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Content-Encoding", "gzip")
		gzipWriter := gzip.NewWriter(writer)
		if _, err := gzipWriter.Write([]byte(`{
			"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1hZ2U="}}]}}],
			"usageMetadata":{"candidatesTokenCount":2000}
		}`)); err != nil {
			t.Errorf("write gzip response: %v", err)
		}
		if err := gzipWriter.Close(); err != nil {
			t.Errorf("close gzip response: %v", err)
		}
	})
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/gemini-3.1-flash-image:generateContent",
		bytes.NewBufferString(`{"generationConfig":{"imageConfig":{"imageSize":"2K"}}}`),
	)
	recorder := httptest.NewRecorder()

	// When
	handler.ServeHTTP(recorder, request)

	// Then
	if recorder.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("content encoding = %q, want gzip", recorder.Header().Get("Content-Encoding"))
	}
	gzipReader, err := gzip.NewReader(bytes.NewReader(recorder.Body.Bytes()))
	if err != nil {
		t.Fatalf("open gzip response: %v", err)
	}
	decoded, err := io.ReadAll(gzipReader)
	if err != nil {
		t.Fatalf("read gzip response: %v", err)
	}
	if err := gzipReader.Close(); err != nil {
		t.Fatalf("close gzip response: %v", err)
	}
	if got := responseImageTokens(t, decoded); got != 1680 {
		t.Fatalf("IMAGE tokens = %d, want 1680", got)
	}
}
