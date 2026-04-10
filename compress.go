package traefik_response_transform_plugin

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"fmt"
	"io"
	"strings"
)

// Content-Encoding values we support for response body decode/encode.
const (
	encodingIdentity = "identity"
	encodingGzip     = "gzip"
	encodingDeflate  = "deflate"
)

func normalizeEncoding(enc string) string {
	return strings.TrimSpace(strings.ToLower(enc))
}

// decodeBody returns uncompressed bytes for the given Content-Encoding.
func decodeBody(raw []byte, encoding string) ([]byte, error) {
	enc := normalizeEncoding(encoding)
	switch enc {
	case "", encodingIdentity:
		return raw, nil
	case encodingGzip:
		r, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return io.ReadAll(r)
	case encodingDeflate:
		fr := flate.NewReader(bytes.NewReader(raw))
		defer fr.Close()
		return io.ReadAll(fr)
	default:
		return nil, fmt.Errorf("unsupported Content-Encoding: %q", encoding)
	}
}

// encodeBody compresses data to match the original response encoding.
func encodeBody(data []byte, encoding string) ([]byte, error) {
	enc := normalizeEncoding(encoding)
	switch enc {
	case "", encodingIdentity:
		return data, nil
	case encodingGzip:
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	case encodingDeflate:
		var buf bytes.Buffer
		w, err := flate.NewWriter(&buf, flate.DefaultCompression)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	default:
		return nil, fmt.Errorf("unsupported Content-Encoding: %q", encoding)
	}
}

func encodingSupported(enc string) bool {
	switch normalizeEncoding(enc) {
	case "", encodingIdentity, encodingGzip, encodingDeflate:
		return true
	default:
		return false
	}
}
