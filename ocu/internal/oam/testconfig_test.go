package oam

import (
	"testing"
	"time"
)

func testRESTConfig(addr, node string) RESTConfig {
	return RESTConfig{
		BindAddr:          addr,
		NodeName:          node,
		ReadHeaderTimeout: time.Second,
		ReadTimeout:       time.Second,
		WriteTimeout:      time.Second,
		IdleTimeout:       time.Second,
		ShutdownTimeout:   time.Second,
	}
}

func mustVES(t *testing.T, url string) *VESClient {
	t.Helper()
	v, err := NewVESClient(VESConfig{Enable: true, URL: url, HTTPTimeout: time.Second}, discardLog{})
	if err != nil {
		t.Fatalf("NewVESClient: %v", err)
	}
	return v
}
