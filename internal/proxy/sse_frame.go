package proxy

import "bytes"

func singleSSEData(frame []byte) ([]byte, int, int, bool) {
	dataLines := 0
	var payload []byte
	var payloadStart, payloadEnd int
	for offset := 0; offset < len(frame); {
		lineEnd := bytes.IndexByte(frame[offset:], '\n')
		if lineEnd < 0 {
			lineEnd = len(frame) - offset
		} else {
			lineEnd++
		}
		line := frame[offset : offset+lineEnd]
		contentEnd := trimLineEnding(line)
		if bytes.HasPrefix(line[:contentEnd], []byte("data:")) {
			dataLines++
			if dataLines > 1 {
				return nil, 0, 0, false
			}
			payloadStart = offset + len("data:")
			if payloadStart < offset+contentEnd && frame[payloadStart] == ' ' {
				payloadStart++
			}
			payloadEnd = offset + contentEnd
			payload = frame[payloadStart:payloadEnd]
		}
		offset += lineEnd
	}
	if dataLines != 1 {
		return nil, 0, 0, false
	}
	return payload, payloadStart, payloadEnd, true
}

func trimLineEnding(line []byte) int {
	end := len(line)
	if end > 0 && line[end-1] == '\n' {
		end--
	}
	if end > 0 && line[end-1] == '\r' {
		end--
	}
	return end
}

func isBlankLine(line []byte) bool {
	return bytes.Equal(line, []byte("\n")) || bytes.Equal(line, []byte("\r\n"))
}
