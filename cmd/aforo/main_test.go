package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProbe(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()
	if err := probe(srv.URL, time.Second); err != nil {
		t.Fatalf("ready instance: %v", err)
	}
	status = http.StatusServiceUnavailable // draining or a dependency down
	if err := probe(srv.URL, time.Second); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("503 must fail the probe, got %v", err)
	}
	srv.Close()
	if err := probe(srv.URL, time.Second); err == nil {
		t.Fatal("a closed port must fail the probe")
	}
}

func TestProbeURL(t *testing.T) {
	t.Setenv("AFORO_PORT", "")
	if got := probeURL(); got != "http://127.0.0.1:8080/readyz" {
		t.Fatal(got)
	}
	t.Setenv("AFORO_PORT", "20480")
	if got := probeURL(); got != "http://127.0.0.1:20480/readyz" {
		t.Fatal(got)
	}
}
