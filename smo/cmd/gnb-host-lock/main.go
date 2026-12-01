// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
// Builder-side lock generation only; never installs packages or starts NFs.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mmt/mmt-studio-gnb/smo/internal/hostinstall"
)

func main() {
	seed := flag.String("seed", "", "absolute builder seed JSON")
	digest := flag.String("seed-sha256", "", "reviewed seed SHA256")
	output := flag.String("output", "", "new absolute locked manifest path")
	flag.Parse()
	if flag.NArg() != 0 || *seed == "" || *digest == "" || !filepath.IsAbs(*output) {
		fmt.Fprintln(os.Stderr, "-seed, -seed-sha256 and absolute -output required")
		os.Exit(2)
	}
	var cfg hostinstall.Config
	if err := hostinstall.ReadPinnedJSON(*seed, *digest, 4<<20, &cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	engine := hostinstall.Engine{Config: cfg, Runner: hostinstall.Executor{}}
	locked, err := engine.Lock(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	body, err := json.MarshalIndent(locked, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	body = append(body, '\n')
	file, err := os.OpenFile(*output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_, err = file.Write(body)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		fmt.Fprintln(os.Stderr, "could not publish complete lock; inspect output before use", err, closeErr)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "Locked manifest written. Review and sign/pin it with the prebuilt installation bundle; no target was modified.")
	fmt.Fprintf(os.Stderr, "manifest SHA256: %x\n", sha256.Sum256(body))
}
