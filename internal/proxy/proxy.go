package proxy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/AI-Trash/image-token-filler/internal/config"
	"github.com/AI-Trash/image-token-filler/internal/filler"
)

var errBodyTooLarge = errors.New("body exceeds configured limit")

type Handler struct {
	baseURL *url.URL
	client  *http.Client
	config  config.Config
	logger  *slog.Logger
	fillers *filler.Registry
}

func New(proxyConfig config.Config, logger *slog.Logger, fillers *filler.Registry) (*Handler, error) {
	baseURL, err := url.Parse(proxyConfig.UpstreamBaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse upstream base URL: %w", err)
	}
	if baseURL.Scheme != "http" && baseURL.Scheme != "https" {
		return nil, fmt.Errorf("upstream base URL must use http or https")
	}
	if baseURL.Host == "" {
		return nil, fmt.Errorf("upstream base URL must include a host")
	}

	dialer := &net.Dialer{Timeout: proxyConfig.UpstreamDialTimeout}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   100,
		IdleConnTimeout:       proxyConfig.IdleTimeout,
		ResponseHeaderTimeout: proxyConfig.UpstreamResponseHeaderTimeout,
		TLSHandshakeTimeout:   proxyConfig.UpstreamDialTimeout,
		DialContext:           dialer.DialContext,
	}

	return &Handler{
		baseURL: baseURL,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		config:  proxyConfig,
		logger:  logger,
		fillers: fillers,
	}, nil
}

func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/healthz" {
		handler.serveHealthz(writer)
		return
	}

	body, err := readBody(request.Body, handler.config.MaxRequestBodyBytes)
	if err != nil {
		handler.writeRequestBodyError(writer, err)
		return
	}

	observer, eligible := handler.requestObserver(request, body)
	handler.logger.InfoContext(
		request.Context(),
		"request eligibility evaluated",
		slog.String("method", request.Method),
		slog.String("path", request.URL.Path),
		slog.Bool("eligible", eligible),
	)
	upstreamRequest, err := handler.newUpstreamRequest(request, body)
	if err != nil {
		handler.logger.ErrorContext(
			request.Context(),
			"create upstream request failed",
			slog.String("error_kind", fmt.Sprintf("%T", err)),
		)
		http.Error(writer, "bad gateway", http.StatusBadGateway)
		return
	}
	upstreamResponse, err := handler.client.Do(upstreamRequest)
	if err != nil {
		handler.logger.ErrorContext(
			request.Context(),
			"upstream request failed",
			slog.String("error_kind", fmt.Sprintf("%T", err)),
		)
		http.Error(writer, "bad gateway", http.StatusBadGateway)
		return
	}
	handler.logger.InfoContext(
		request.Context(),
		"upstream response received",
		slog.Int("status", upstreamResponse.StatusCode),
		slog.String("content_type", upstreamResponse.Header.Get("Content-Type")),
		slog.Bool("eligible", eligible),
	)

	if eligible && upstreamResponse.StatusCode >= http.StatusOK && upstreamResponse.StatusCode < http.StatusMultipleChoices && isEventStream(upstreamResponse.Header) {
		handler.copyStreamingResponse(writer, upstreamResponse, observer)
		return
	}
	defer handler.closeUpstreamResponse(request, upstreamResponse)

	if !eligible || upstreamResponse.StatusCode < http.StatusOK || upstreamResponse.StatusCode >= http.StatusMultipleChoices {
		handler.copyRawResponse(writer, upstreamResponse)
		return
	}
	if isJSON(upstreamResponse.Header) {
		handler.copyJSONResponse(writer, upstreamResponse, observer)
		return
	}
	handler.copyRawResponse(writer, upstreamResponse)
}

func (handler *Handler) CloseIdleConnections() {
	handler.client.CloseIdleConnections()
}

func (handler *Handler) requestObserver(request *http.Request, body []byte) (filler.ResponseObserver, bool) {
	selection, matched := handler.fillers.MatchRequest(request)
	if !matched {
		return nil, false
	}
	decoded, _, ok := decodeBody(body, request.Header.Get("Content-Encoding"), handler.config.MaxRequestBodyBytes)
	if !ok {
		return nil, false
	}
	parsed, err := selection.Filler.ParseRequest(request.Context(), selection.Match, decoded)
	if err != nil {
		return nil, false
	}
	observer, err := selection.Filler.NewResponseObserver(request.Context(), parsed)
	if err != nil {
		handler.logger.WarnContext(request.Context(), "create response observer failed", slog.Any("err", err))
		return nil, false
	}
	return observer, true
}

func (handler *Handler) newUpstreamRequest(request *http.Request, body []byte) (*http.Request, error) {
	target := handler.targetURL(request.URL)
	upstreamRequest, err := http.NewRequestWithContext(request.Context(), request.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build upstream request: %w", err)
	}
	copyHeaders(upstreamRequest.Header, request.Header)
	removeHopHeaders(upstreamRequest.Header)
	if handler.config.UpstreamAPIKey != "" && upstreamRequest.Header.Get("x-goog-api-key") == "" {
		upstreamRequest.Header.Set("x-goog-api-key", handler.config.UpstreamAPIKey)
	}
	upstreamRequest.ContentLength = int64(len(body))
	return upstreamRequest, nil
}

func (handler *Handler) targetURL(requestURL *url.URL) *url.URL {
	target := *handler.baseURL
	target.Path = strings.TrimRight(handler.baseURL.Path, "/") + requestURL.Path
	target.RawPath = ""
	target.RawQuery = requestURL.RawQuery
	return &target
}

func (handler *Handler) closeUpstreamResponse(request *http.Request, response *http.Response) {
	if err := response.Body.Close(); err != nil {
		handler.logger.WarnContext(request.Context(), "close upstream response failed", slog.Any("err", err))
	}
}

func (handler *Handler) serveHealthz(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	if _, err := writer.Write([]byte(`{"status":"ok"}`)); err != nil {
		handler.logger.Warn("write health response failed", slog.Any("err", err))
	}
}

func (handler *Handler) writeRequestBodyError(writer http.ResponseWriter, err error) {
	if errors.Is(err, errBodyTooLarge) {
		http.Error(writer, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	handler.logger.Warn("read request body failed", slog.Any("err", err))
	http.Error(writer, "bad request", http.StatusBadRequest)
}

func readBody(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, errBodyTooLarge
	}
	return data, nil
}
