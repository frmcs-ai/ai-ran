// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestShippedRICProfilesAreComplete(t *testing.T) {
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(here), "..", "..", ".."))
	for _, rel := range []string{
		filepath.Join("deployments", "dev-loopback", "ric.yaml"),
	} {
		t.Run(rel, func(t *testing.T) {
			cfg, err := LoadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("RIC policy: %v", err)
			}
		})
	}

	t.Run("deployments/helm/gnb/templates/_configs.tpl", func(t *testing.T) {
		path := filepath.Join(root, "deployments", "helm", "gnb", "templates", "_configs.tpl")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		const startMarker = `{{- define "gnb.config.ric" -}}`
		const endMarker = `{{- end -}}`
		text := string(raw)
		start := strings.Index(text, startMarker)
		if start < 0 {
			t.Fatal("RIC Helm config block not found")
		}
		body := text[start+len(startMarker):]
		end := strings.Index(body, endMarker)
		if end < 0 {
			t.Fatal("RIC Helm config end marker not found")
		}
		body = body[:end]
		for from, to := range map[string]string{
			`{{ .Values.ports.e2 }}`:                  "36421",
			`{{ .Values.sctp.receiveFragmentBytes }}`: "65536",
			`{{ .Values.sctp.maxMessageBytes }}`:      "4194304",
			`{{ .Values.sctp.receiveQueueEntries }}`:  "256",
			`{{ .Values.sctp.sendQueueEntries }}`:     "256",
		} {
			body = strings.ReplaceAll(body, from, to)
		}

		var cfg Config
		dec := yaml.NewDecoder(strings.NewReader(body))
		dec.KnownFields(true)
		if err := dec.Decode(&cfg); err != nil {
			t.Fatalf("strict Helm RIC decode: %v", err)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Helm RIC policy: %v", err)
		}
	})
}
