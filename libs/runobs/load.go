// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runobs

import (
	"errors"
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

// LoadCaptureConfig rejects unknown fields and additional YAML documents.
// Deployment configuration is the only source of capture behavior.
func LoadCaptureConfig(filename string) (CaptureConfig, error) {
	file, err := os.Open(filename)
	if err != nil {
		return CaptureConfig{}, fmt.Errorf("open capture config: %w", err)
	}
	defer file.Close()
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	var cfg CaptureConfig
	if err := decoder.Decode(&cfg); err != nil {
		return CaptureConfig{}, fmt.Errorf("decode capture config: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return CaptureConfig{}, fmt.Errorf("decode trailing capture config: %w", err)
		}
		return CaptureConfig{}, errors.New("capture config must contain exactly one YAML document")
	}
	if err := cfg.Validate(); err != nil {
		return CaptureConfig{}, fmt.Errorf("validate capture config: %w", err)
	}
	return cfg, nil
}
