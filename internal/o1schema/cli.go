// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1schema

import (
	"flag"
	"fmt"
	"os"

	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
)

// Main is the command line of an NE's o1-schema tool:
//
//	yang      the vendor YANG module
//	audit     the startup audit table of one startup document
//	datastore an O1 datastore with the vendor containers filled from a
//	          startup document that still carries the sections
//	strip     a startup document with the O1-managed keys removed
func Main(m *o1scope.Module, args []string) {
	if len(args) < 1 {
		usage()
	}
	switch args[0] {
	case "yang":
		fs := flag.NewFlagSet("yang", flag.ExitOnError)
		src := fs.String("config-src", m.ConfigSrc, "directory of the configuration package sources (field descriptions)")
		out := fs.String("o", "", "output file (stdout when empty)")
		_ = fs.Parse(args[1:])
		docs, err := FieldDocs(*src)
		fatal(err)
		write(*out, RenderYANG(m, docs))
	case "audit":
		fs := flag.NewFlagSet("audit", flag.ExitOnError)
		startup := fs.String("startup", "", "startup document to audit (the values shown are its values)")
		out := fs.String("o", "", "output file (stdout when empty)")
		_ = fs.Parse(args[1:])
		if *startup == "" {
			fatal(fmt.Errorf("-startup is required"))
		}
		doc, err := LoadYAML(*startup)
		fatal(err)
		write(*out, RenderAudit(m, *startup, doc))
	case "datastore":
		fs := flag.NewFlagSet("datastore", flag.ExitOnError)
		startup := fs.String("startup", "", "startup document carrying the sections to move")
		base := fs.String("base", "", "existing O1 datastore (RFC 7951 JSON) to extend")
		out := fs.String("o", "", "output file (stdout when empty)")
		_ = fs.Parse(args[1:])
		if *startup == "" || *base == "" {
			fatal(fmt.Errorf("-startup and -base are required"))
		}
		doc, err := LoadYAML(*startup)
		fatal(err)
		raw, err := os.ReadFile(*base)
		fatal(err)
		rendered, err := RenderDatastore(m, doc, raw)
		fatal(err)
		write(*out, rendered)
	case "strip":
		fs := flag.NewFlagSet("strip", flag.ExitOnError)
		startup := fs.String("startup", "", "startup document to strip")
		out := fs.String("o", "", "output file (stdout when empty)")
		_ = fs.Parse(args[1:])
		if *startup == "" {
			fatal(fmt.Errorf("-startup is required"))
		}
		raw, err := os.ReadFile(*startup)
		fatal(err)
		write(*out, StripStartup(m, string(raw)))
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: o1-schema yang|audit|datastore|strip [flags]")
	os.Exit(2)
}

func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "o1-schema:", err)
		os.Exit(1)
	}
}

func write(path, content string) {
	if path == "" {
		fmt.Print(content)
		return
	}
	fatal(os.WriteFile(path, []byte(content), 0o644))
}
