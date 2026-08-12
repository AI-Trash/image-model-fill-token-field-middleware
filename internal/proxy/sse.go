package proxy

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/AI-Trash/image-token-filler/internal/filler"
)

type sseTransformer struct {
	reader          *bufio.Reader
	writer          io.Writer
	flush           func() error
	maxFrameBytes   int
	observer        filler.ResponseObserver
	pending         []byte
	frame           bytes.Buffer
	passingThrough  bool
	changed         bool
	usageEvents     int
	imagesObserved  int64
	oversizedEvents int
}

func (handler *Handler) copyStreamingResponse(
	writer http.ResponseWriter,
	response *http.Response,
	observer filler.ResponseObserver,
) {
	encoding, ok := parseContentEncoding(response.Header.Get("Content-Encoding"))
	if !ok {
		handler.copyRawResponse(writer, response)
		return
	}
	input, closeInput, ok := decodingReader(response.Body, encoding)
	if !ok {
		handler.copyRawResponse(writer, response)
		return
	}
	defer handler.closeStreamInput(response, closeInput)

	writeResponseHeaders(writer.Header(), response.Header)
	writer.Header().Del("Content-Length")
	writer.WriteHeader(response.StatusCode)

	output, closeOutput, ok := encodingWriter(writer, encoding)
	if !ok {
		return
	}
	transformer := sseTransformer{
		reader:        bufio.NewReaderSize(input, handler.config.MaxSSEEventBytes),
		writer:        output,
		flush:         streamFlusher(output, writer),
		maxFrameBytes: handler.config.MaxSSEEventBytes,
		observer:      observer,
	}
	if err := transformer.copy(); err != nil {
		handler.logger.Warn("transform upstream stream failed", slog.Any("err", err))
	} else {
		handler.logger.Info(
			"response fill completed",
			slog.Bool("changed", transformer.changed),
			slog.String("transport", "sse"),
			slog.Int("usage_events", transformer.usageEvents),
			slog.Int64("images_observed", transformer.imagesObserved),
			slog.Int("oversized_events", transformer.oversizedEvents),
		)
	}
	if err := closeOutput(); err != nil {
		handler.logger.Warn("close downstream stream encoder failed", slog.Any("err", err))
		return
	}
	if err := transformer.flush(); err != nil {
		handler.logger.Warn("flush downstream stream failed", slog.Any("err", err))
	}
}

func (handler *Handler) closeStreamInput(response *http.Response, closeInput func() error) {
	if err := closeInput(); err != nil {
		handler.logger.Warn("close upstream stream decoder failed", slog.Any("err", err))
	}
	if err := response.Body.Close(); err != nil {
		handler.logger.Warn("close upstream stream failed", slog.Any("err", err))
	}
}

func streamFlusher(output io.Writer, responseWriter http.ResponseWriter) func() error {
	return func() error {
		if flushable, ok := output.(interface{ Flush() error }); ok {
			if err := flushable.Flush(); err != nil {
				return fmt.Errorf("flush content encoder: %w", err)
			}
		}
		if flusher, ok := responseWriter.(http.Flusher); ok {
			flusher.Flush()
		}
		return nil
	}
}

func (transformer *sseTransformer) copy() error {
	for {
		fragment, err := transformer.reader.ReadSlice('\n')
		if len(fragment) > 0 {
			if handleErr := transformer.handleLine(fragment, !errors.Is(err, bufio.ErrBufferFull)); handleErr != nil {
				return handleErr
			}
		}
		switch {
		case err == nil:
			continue
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			return transformer.finish()
		default:
			return fmt.Errorf("read SSE stream: %w", err)
		}
	}
}

func (transformer *sseTransformer) handleLine(line []byte, complete bool) error {
	if transformer.passingThrough {
		if err := transformer.write(line); err != nil {
			return err
		}
		if complete && isBlankLine(line) {
			transformer.passingThrough = false
		}
		return nil
	}
	if !complete || transformer.frame.Len()+len(line) > transformer.maxFrameBytes {
		transformer.oversizedEvents++
		if err := transformer.writePending(false); err != nil {
			return err
		}
		if err := transformer.write(transformer.frame.Bytes()); err != nil {
			return err
		}
		transformer.frame.Reset()
		if err := transformer.write(line); err != nil {
			return err
		}
		transformer.passingThrough = !complete || !isBlankLine(line)
		return nil
	}
	if _, err := transformer.frame.Write(line); err != nil {
		return fmt.Errorf("buffer SSE frame: %w", err)
	}
	if complete && isBlankLine(line) {
		frame := append([]byte(nil), transformer.frame.Bytes()...)
		transformer.frame.Reset()
		return transformer.processFrame(frame)
	}
	return nil
}

func (transformer *sseTransformer) processFrame(frame []byte) error {
	payload, _, _, ok := singleSSEData(frame)
	if !ok {
		if err := transformer.writePending(false); err != nil {
			return err
		}
		return transformer.write(frame)
	}
	observation, err := transformer.observer.Observe(payload)
	if err != nil {
		return fmt.Errorf("observe SSE response: %w", err)
	}
	transformer.imagesObserved += observation.Images
	if observation.UsageBearing {
		transformer.usageEvents++
		if err := transformer.writePending(false); err != nil {
			return err
		}
		transformer.pending = frame
		return nil
	}
	if err := transformer.writePending(observation.Terminal); err != nil {
		return err
	}
	return transformer.write(frame)
}

func (transformer *sseTransformer) finish() error {
	if transformer.frame.Len() > 0 {
		if err := transformer.writePending(false); err != nil {
			return err
		}
		if err := transformer.write(transformer.frame.Bytes()); err != nil {
			return err
		}
	}
	return transformer.writePending(true)
}

func (transformer *sseTransformer) writePending(final bool) error {
	if transformer.pending == nil {
		return nil
	}
	pending := transformer.pending
	transformer.pending = nil
	if final {
		pending = transformer.rewriteTerminalUsage(pending)
	}
	return transformer.write(pending)
}

func (transformer *sseTransformer) rewriteTerminalUsage(frame []byte) []byte {
	payload, start, end, ok := singleSSEData(frame)
	if !ok {
		return frame
	}
	updated, changed, err := transformer.observer.FillMissing(payload)
	if err != nil || !changed {
		return frame
	}
	transformer.changed = true
	rewritten := make([]byte, 0, len(frame)-len(payload)+len(updated))
	rewritten = append(rewritten, frame[:start]...)
	rewritten = append(rewritten, updated...)
	rewritten = append(rewritten, frame[end:]...)
	return rewritten
}

func (transformer *sseTransformer) write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	written, err := transformer.writer.Write(data)
	if err != nil {
		return fmt.Errorf("write SSE stream: %w", err)
	}
	if written != len(data) {
		return io.ErrShortWrite
	}
	if err := transformer.flush(); err != nil {
		return err
	}
	return nil
}
