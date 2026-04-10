package traefik_response_transform_plugin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateConfig(t *testing.T) {
	cfg := CreateConfig()
	if cfg == nil {
		t.Fatal("nil config")
	}
	if cfg.LastModified {
		t.Error("expected LastModified false by default")
	}
	if len(cfg.Monitoring.Methods) != 1 || cfg.Monitoring.Methods[0] != http.MethodGet {
		t.Errorf("methods: %#v", cfg.Monitoring.Methods)
	}
	if len(cfg.Monitoring.Types) != 1 || cfg.Monitoring.Types[0] != "text/html" {
		t.Errorf("types: %#v", cfg.Monitoring.Types)
	}
}

func TestNew_invalidRegex(t *testing.T) {
	_, err := New(context.Background(), http.HandlerFunc(nil), &Config{
		Rewrites: []RewriteRule{{Regex: "(", Replacement: ""}},
	}, "t")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestNew_invalidHeaderAction(t *testing.T) {
	_, err := New(context.Background(), http.HandlerFunc(nil), &Config{
		ResponseHeaders: []HeaderRule{{Name: "X", Action: "nope"}},
	}, "t")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestNew_emptyName(t *testing.T) {
	_, err := New(context.Background(), http.HandlerFunc(nil), &Config{
		ResponseHeaders: []HeaderRule{{Name: "  ", Action: "set"}},
	}, "t")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestServeHTTP_bodyRewrite(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<html>foo</html>`))
	})
	h, err := New(context.Background(), next, &Config{
		Rewrites: []RewriteRule{
			{Regex: "foo", Replacement: "bar"},
		},
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
		LastModified: false,
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), "bar") || strings.Contains(string(body), "foo") {
		t.Fatalf("body: %s", body)
	}
	if res.Header.Get("Content-Length") == "" {
		t.Error("expected Content-Length")
	}
}

func TestServeHTTP_responseHeadersOnly(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`ok`))
	})
	h, err := New(context.Background(), next, &Config{
		ResponseHeaders: []HeaderRule{
			{Name: "X-Extra", Value: "yes", Action: "set"},
		},
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
		LastModified: true,
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("X-Extra") != "yes" {
		t.Fatalf("X-Extra: %q", res.Header.Get("X-Extra"))
	}
}

func TestServeHTTP_gzipBackend(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		encoded, err := encodeBody([]byte(`hello foo`), encodingGzip)
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Encoding", encodingGzip)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encoded)
	})
	h, err := New(context.Background(), next, &Config{
		Rewrites: []RewriteRule{{Regex: "foo", Replacement: "bar"}},
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := &http.Client{
		Transport: &http.Transport{DisableCompression: true},
	}
	res, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	decoded, err := decodeBody(body, res.Header.Get("Content-Encoding"))
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != "hello bar" {
		t.Fatalf("decoded %q", decoded)
	}
	if res.Header.Get("Content-Encoding") != encodingGzip {
		t.Fatalf("encoding %q", res.Header.Get("Content-Encoding"))
	}
}

func TestServeHTTP_skipWrongMethod(t *testing.T) {
	var sawMethod string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawMethod = r.Method
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("x"))
	})
	h, err := New(context.Background(), next, &Config{
		Rewrites: []RewriteRule{{Regex: "x", Replacement: "y"}},
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	req, _ := http.NewRequest(http.MethodPost, srv.URL, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if sawMethod != http.MethodPost {
		t.Fatal("next not invoked")
	}
	if string(body) != "x" {
		t.Fatalf("body should be unchanged: %q", body)
	}
}

func TestServeHTTP_skipWrongContentType(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("foo"))
	})
	h, err := New(context.Background(), next, &Config{
		Rewrites: []RewriteRule{{Regex: "foo", Replacement: "bar"}},
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if string(body) != "foo" {
		t.Fatalf("expected pass-through body foo, got %q", body)
	}
}

func TestServeHTTP_websocketPassThrough(t *testing.T) {
	var nextCalled bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusSwitchingProtocols)
	})
	h, err := New(context.Background(), next, &Config{
		Rewrites: []RewriteRule{{Regex: "x", Replacement: "y"}},
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if !nextCalled {
		t.Fatal("next not called")
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestServeHTTP_removeHeader(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Old", "gone")
		w.WriteHeader(http.StatusOK)
	})
	h, err := New(context.Background(), next, &Config{
		ResponseHeaders: []HeaderRule{
			{Name: "X-Old", Action: "remove"},
		},
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("X-Old") != "" {
		t.Fatalf("header still set: %q", res.Header.Get("X-Old"))
	}
}

func TestServeHTTP_lastModifiedStripped(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Last-Modified", "Wed, 01 Jan 2020 00:00:00 GMT")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("a"))
	})
	h, err := New(context.Background(), next, &Config{
		ResponseHeaders: []HeaderRule{
			{Name: "X-T", Value: "1", Action: "set"},
		},
		LastModified: false,
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
	}, "test")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Last-Modified") != "" {
		t.Error("Last-Modified should be stripped")
	}
}

func TestNew_nilConfig(t *testing.T) {
	h, err := New(context.Background(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), nil, "t")
	if err != nil {
		t.Fatal(err)
	}
	if h == nil {
		t.Fatal("nil handler")
	}
}
