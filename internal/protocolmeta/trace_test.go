// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package protocolmeta

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func TestAllCheckedInProcedureConstantsHaveNames(t *testing.T) {
	for _, protocol := range []string{"ngap", "f1ap", "e1ap", "e2ap", "xnap"} {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", "codecs", "gen", protocol, protocol+"_constants.go"), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			v := gen.Specs[0].(*ast.ValueSpec)
			name := v.Names[0].Name
			if strings.HasPrefix(name, "Max") {
				break
			}
			code, err := strconv.ParseInt(v.Values[0].(*ast.BasicLit).Value, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			if got := Procedure(protocol, code); got != strings.TrimPrefix(name, "Id") {
				t.Errorf("%s/%d: %s != %s", protocol, code, got, name)
			}
			count++
		}
		if count == 0 {
			t.Fatal("empty procedure catalog", protocol)
		}
	}
	if got := Procedure("ngap", 65535); got != "unknown-procedure-65535" {
		t.Fatal(got)
	}
}

func TestMessageEvidenceSurvivesRingWithoutInventingAssociationHealth(t *testing.T) {
	var out bytes.Buffer
	ring, _ := logpkg.NewRing(4)
	log := logpkg.Module(logpkg.New(logpkg.Config{Service: "cu", Level: "DEBUG", Format: "json", Out: &out, ExtraHandlers: []slog.Handler{ring.Handler()}}), "ngap.transport")
	detail := logpkg.MessageContext{Interface: "ng", From: "CU-CP", To: "AMF", LocalEndpoint: "192.0.2.1:1234", RemoteEndpoint: "192.0.2.2:38412", Procedure: "NGSetup", ProcedureCode: 21, Outcome: "initiating-message", Stage: "queued", Stream: 0, Bytes: 56}
	Trace(log, detail, nil)
	entry := contract.FromLogger(ring.Tail(1, time.Time{})[0])
	if entry.Association != nil {
		t.Fatal("message invented connection-health evidence")
	}
	if entry.MessageContext == nil || *entry.MessageContext != detail {
		t.Fatalf("lost message evidence: %+v", entry)
	}
	if !strings.Contains(entry.Message, "from=CU-CP to=AMF") || !strings.Contains(entry.Message, "queued") {
		t.Fatal(entry.Message)
	}
	if err := entry.MessageContext.Validate(); err != nil {
		t.Fatal(err)
	}
	detail.Stage = "queue-rejected"
	Trace(log, detail, errors.New("queue full"))
	failed := ring.Tail(1, time.Time{})[0]
	if failed.Level != "WARN" || !strings.Contains(failed.Message, "message-not-queued") {
		t.Fatal(failed)
	}
}
