// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestRunPasswordTool(t *testing.T) {
	var out bytes.Buffer
	handled, err := runPasswordTool([]string{"hash-password"}, strings.NewReader("configured-secret\n"), &out)
	if err != nil {
		t.Fatalf("hash-password: %v", err)
	}
	if !handled {
		t.Fatal("hash-password command was not handled")
	}
	if err := bcrypt.CompareHashAndPassword(bytes.TrimSpace(out.Bytes()), []byte("configured-secret")); err != nil {
		t.Fatalf("emitted bcrypt hash does not verify: %v", err)
	}
}

func TestRunPasswordToolRejectsEmptyAndMultiline(t *testing.T) {
	for _, input := range []string{"", "\n", "first\nsecond\n"} {
		if handled, err := runPasswordTool([]string{"hash-password"}, strings.NewReader(input), &bytes.Buffer{}); !handled || err == nil {
			t.Fatalf("input %q: handled=%v err=%v", input, handled, err)
		}
	}
}

func TestRunPasswordToolIgnoresNormalSMOArgs(t *testing.T) {
	handled, err := runPasswordTool([]string{"-config", "smo.yaml"}, strings.NewReader(""), &bytes.Buffer{})
	if handled || err != nil {
		t.Fatalf("normal args: handled=%v err=%v", handled, err)
	}
}
