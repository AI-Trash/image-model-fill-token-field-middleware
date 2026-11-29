package proxy

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/AI-Trash/image-token-filler/internal/filler"
)

type contentEncoding string

const (
	identityEncoding contentEncoding = "identity"
	gzipEncoding     contentEncoding = "gzip"
	deflateEncoding  contentEncoding = "deflate"
)

var hopHeaders = map[string]struct{}{
	"Connection":          {},
	"Keep-Alive":          {},
	"Proxy-Authenticate":  {},
	"Proxy-Authorization": {},
	"Te":                  {},
	"Trailer":             {},
	"Transfer-Encoding":   {},
	"Upgrade":             {},
}

func (handler *Handler) copyRawResponse(writer http.ResponseWriter, response *http.Response) {
	writeResponseHeaders(writer.Header(), response.Header)
	writer.WriteHeader(response.StatusCode)
	flusher, hasFlusher := writer.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, readErr := response.Body.Read(buf)
		if n > 0 {
			if _, writeErr := writer.Write(buf[:n]); writeErr != nil {
				handler.logger.Warn("copy upstream response failed", slog.Any("err", writeErr))
				return
			}
			if hasFlusher {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				handler.logger.Warn("copy upstream response failed", slog.Any("err", readErr))
			}
			return
		}
	}
}

func (handler *Handler) copyJSONResponse(
	writer http.ResponseWriter,
	response *http.Response,
	observer filler.ResponseObserver,
) {
	body, overflow, err := readBodyWithOverflow(response.Body, handler.config.MaxResponseBodyBytes)
	if err != nil {
		handler.logger.Warn("read upstream response failed", slog.Any("err", err))
		handler.writePartialResponse(writer, response, body)
		return
	}
	if overflow {
		writeResponseHeaders(writer.Header(), response.Header)
		writer.WriteHeader(response.StatusCode)
		if _, err := writer.Write(body); err != nil {
			handler.logger.Warn("write oversized response prefix failed", slog.Any("err", err))
			return
		}
		if _, err := io.Copy(writer, response.Body); err != nil {
			handler.logger.Warn("copy oversized response remainder failed", slog.Any("err", err))
		}
		return
	}

	decoded, encoding, ok := decodeBody(body, response.Header.Get("Content-Encoding"), handler.config.MaxResponseBodyBytes)
	if !ok {
		handler.writeBufferedResponse(writer, response, body, false)
		return
	}
	observation, err := observer.Observe(decoded)
	if err != nil {
		handler.logger.Warn("observe upstream response failed", slog.Any("err", err))
		handler.writeBufferedResponse(writer, response, body, false)
		return
	}
	updated, changed, err := observer.FillMissing(decoded)
	if err != nil {
		handler.logger.Warn("fill upstream response details failed", slog.Any("err", err))
		handler.writeBufferedResponse(writer, response, body, false)
		return
	}
	if !changed {
		handler.logger.Info(
			"response fill completed",
			slog.Bool("changed", false),
			slog.String("transport", "json"),
			slog.Int64("images_observed", observation.Images),
		)
		handler.writeBufferedResponse(writer, response, body, false)
		return
	}
	encoded, ok := encodeBody(updated, encoding)
	if !ok {
		handler.writeBufferedResponse(writer, response, body, false)
		return
	}
	handler.logger.Info(
		"response fill completed",
		slog.Bool("changed", true),
		slog.String("transport", "json"),
		slog.Int64("images_observed", observation.Images),
	)
	handler.writeBufferedResponse(writer, response, encoded, true)
}

func (handler *Handler) writePartialResponse(writer http.ResponseWriter, response *http.Response, body []byte) {
	writeResponseHeaders(writer.Header(), response.Header)
	writer.Header().Del("Content-Length")
	writer.WriteHeader(response.StatusCode)
	if _, err := writer.Write(body); err != nil {
		handler.logger.Warn("write partial upstream response failed", slog.Any("err", err))
	}
}

func (handler *Handler) writeBufferedResponse(
	writer http.ResponseWriter,
	response *http.Response,
	body []byte,
	changed bool,
) {
	writeResponseHeaders(writer.Header(), response.Header)
	if changed {
		writer.Header().Set("Content-Length", strconv.Itoa(len(body)))
	}
	writer.WriteHeader(response.StatusCode)
	if _, err := writer.Write(body); err != nil {
		handler.logger.Warn("write upstream response failed", slog.Any("err", err))
	}
}

func readBodyWithOverflow(body io.Reader, limit int64) ([]byte, bool, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return data, false, fmt.Errorf("read body: %w", err)
	}
	return data, int64(len(data)) > limit, nil
}

func decodeBody(body []byte, headerValue string, limit int64) ([]byte, contentEncoding, bool) {
	encoding, ok := parseContentEncoding(headerValue)
	if !ok {
		return nil, "", false
	}
	reader, closeReader, ok := decodingReader(bytes.NewReader(body), encoding)
	if !ok {
		return nil, "", false
	}
	decompressed, overflow, err := readBodyWithOverflow(reader, limit)
	closeErr := closeReader()
	if err != nil || closeErr != nil || overflow {
		return nil, "", false
	}
	return decompressed, encoding, true
}

func encodeBody(body []byte, encoding contentEncoding) ([]byte, bool) {
	if encoding == identityEncoding {
		return body, true
	}

	var encoded bytes.Buffer
	writer, closeWriter, ok := encodingWriter(&encoded, encoding)
	if !ok {
		return nil, false
	}
	if _, err := writer.Write(body); err != nil {
		return nil, false
	}
	if err := closeWriter(); err != nil {
		return nil, false
	}
	return encoded.Bytes(), true
}

func decodingReader(reader io.Reader, encoding contentEncoding) (io.Reader, func() error, bool) {
	switch encoding {
	case identityEncoding:
		return reader, func() error { return nil }, true
	case gzipEncoding:
		gzipReader, err := gzip.NewReader(reader)
		if err != nil {
			return nil, nil, false
		}
		return gzipReader, gzipReader.Close, true
	case deflateEncoding:
		flateReader := flate.NewReader(reader)
		return flateReader, flateReader.Close, true
	default:
		return nil, nil, false
	}
}

func encodingWriter(writer io.Writer, encoding contentEncoding) (io.Writer, func() error, bool) {
	switch encoding {
	case identityEncoding:
		return writer, func() error { return nil }, true
	case gzipEncoding:
		gzipWriter := gzip.NewWriter(writer)
		return gzipWriter, gzipWriter.Close, true
	case deflateEncoding:
		flateWriter, err := flate.NewWriter(writer, flate.DefaultCompression)
		if err != nil {
			return nil, nil, false
		}
		return flateWriter, flateWriter.Close, true
	default:
		return nil, nil, false
	}
}

func parseContentEncoding(value string) (contentEncoding, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "identity":
		return identityEncoding, true
	case "gzip":
		return gzipEncoding, true
	case "deflate":
		return deflateEncoding, true
	default:
		return "", false
	}
}

func isJSON(header http.Header) bool {
	return strings.Contains(strings.ToLower(header.Get("Content-Type")), "application/json")
}

func isEventStream(header http.Header) bool {
	return strings.Contains(strings.ToLower(header.Get("Content-Type")), "text/event-stream")
}

func copyHeaders(destination, source http.Header) {
	for key, values := range source {
		for _, value := range values {
			destination.Add(key, value)
		}
	}
}

func writeResponseHeaders(destination, source http.Header) {
	copyHeaders(destination, source)
	removeHopHeaders(destination)
}

func removeHopHeaders(header http.Header) {
	for _, connectionHeader := range header.Values("Connection") {
		for _, token := range strings.Split(connectionHeader, ",") {
			header.Del(strings.TrimSpace(token))
		}
	}
	for headerName := range hopHeaders {
		header.Del(headerName)
	}
}
