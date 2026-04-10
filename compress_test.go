package traefik_response_transform_plugin

import (
	"bytes"
	"compress/gzip"
	"testing"
)

func TestDecodeEncode_identity(t *testing.T) {
	raw := []byte("hello world")
	out, err := decodeBody(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, raw) {
		t.Fatalf("got %q want %q", out, raw)
	}
	back, err := encodeBody(out, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back, raw) {
		t.Fatalf("encode round-trip: got %q want %q", back, raw)
	}
}

func TestDecodeEncode_gzip(t *testing.T) {
	plain := []byte("hello gzip")
	var gzipped bytes.Buffer
	gw := gzip.NewWriter(&gzipped)
	if _, err := gw.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	dec, err := decodeBody(gzipped.Bytes(), encodingGzip)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("decode: got %q want %q", dec, plain)
	}

	enc, err := encodeBody(dec, encodingGzip)
	if err != nil {
		t.Fatal(err)
	}
	dec2, err := decodeBody(enc, encodingGzip)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec2, plain) {
		t.Fatalf("round-trip: got %q want %q", dec2, plain)
	}
}

func TestDecodeEncode_deflate(t *testing.T) {
	plain := []byte("hello deflate")
	enc, err := encodeBody(plain, encodingDeflate)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := decodeBody(enc, encodingDeflate)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("got %q want %q", dec, plain)
	}
}

func TestEncodingSupported(t *testing.T) {
	for _, enc := range []string{"", "identity", "gzip", "deflate", "GZIP"} {
		if !encodingSupported(enc) {
			t.Errorf("expected supported: %q", enc)
		}
	}
	if encodingSupported("br") {
		t.Error("brotli should not be supported")
	}
}
