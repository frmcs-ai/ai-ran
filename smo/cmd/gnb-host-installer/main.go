// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
// A prebuilt, CGO-free Linux host installer. Never builds on the target.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/mmt/mmt-studio-gnb/smo/internal/hostinstall"
)

func main() {
	config := flag.String("config", "", "absolute host manifest path")
	digest := flag.String("config-sha256", "", "reviewed host manifest SHA256")
	operation := flag.String("operation", "", "plan | apply | verify | refresh-package-index | activate-controls")
	transaction := flag.String("apt-transaction", "", "internal APT archive guard transaction")
	transactionDigest := flag.String("apt-transaction-sha256", "", "internal APT archive guard pin")
	flag.Parse()
	if *transaction != "" || *transactionDigest != "" {
		if flag.NArg() != 0 || *config != "" || *digest != "" || *operation != "" {
			fmt.Fprintln(os.Stderr, "APT hook invocation cannot include installation flags")
			os.Exit(2)
		}
		var input hostinstall.APTTransaction
		if err := hostinstall.ReadPinnedJSON(*transaction, *transactionDigest, 4<<20, &input); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := hostinstall.VerifyAPTArchives(input, os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if flag.NArg() != 0 || *config == "" || *digest == "" || *operation == "" {
		fmt.Fprintln(os.Stderr, "-config, -config-sha256 and -operation are mandatory; installation is never implicit")
		os.Exit(2)
	}
	cfg, err := hostinstall.Load(*config, *digest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	engine := hostinstall.Engine{Config: cfg, Digest: *digest, Runner: hostinstall.Executor{}}
	report, err := engine.Execute(ctx, *operation)
	if encodeErr := json.NewEncoder(os.Stdout).Encode(report); encodeErr != nil {
		fmt.Fprintln(os.Stderr, encodeErr)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
