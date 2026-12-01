// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"time"
)

// TLSConfig — common TLS options for outbound HTTP clients (A1, O2,
// VES). Mirrored across subsystems for consistency.
type TLSConfig struct {
	Enable            bool   `yaml:"enable"`
	CACertFile        string `yaml:"ca_cert_file"`     // PEM bundle
	ClientCertFile    string `yaml:"client_cert_file"` // mTLS client cert
	ClientKeyFile     string `yaml:"client_key_file"`
	InsecureSkipVerify bool  `yaml:"insecure_skip_verify"`
}

// NewHTTPClient builds an http.Client configured with the given
// timeout + TLSConfig. Empty TLSConfig falls back to the default
// transport (system roots only).
func NewHTTPClient(timeout time.Duration, t TLSConfig) (*http.Client, error) {
	if !t.Enable {
		return &http.Client{Timeout: timeout}, nil
	}
	tlsCfg := &tls.Config{InsecureSkipVerify: t.InsecureSkipVerify}
	if t.CACertFile != "" {
		caBytes, err := os.ReadFile(t.CACertFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caBytes) {
			return nil, errors.New("oam/http: bad CA bundle")
		}
		tlsCfg.RootCAs = pool
	}
	if t.ClientCertFile != "" && t.ClientKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(t.ClientCertFile, t.ClientKeyFile)
		if err != nil {
			return nil, err
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: tlsCfg,
		},
	}, nil
}
