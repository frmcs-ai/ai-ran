// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

func (e *Engine) Execute(ctx context.Context, operation string) (report Report, err error) {
	if err := e.Config.Validate(); err != nil {
		return report, err
	}
	if e.Runner == nil {
		e.Runner = Executor{}
	}
	if operation == "plan" || operation == "verify" {
		report = e.Plan(ctx)
		report.Operation = operation
		if report.Result == "blocked" || (operation == "verify" && report.Result != "ready") {
			return report, errors.New("host requirements are not satisfied")
		}
		return report, nil
	}
	switch operation {
	case "apply", "refresh-package-index", "activate-controls":
	default:
		return report, errors.New("operation must be plan, apply, verify, refresh-package-index or activate-controls")
	}
	if err := e.inspectPlatform(); err != nil {
		return report, err
	}
	unlock, err := acquireLock(e.Config.WorkRoot)
	if err != nil {
		return report, err
	}
	defer unlock()
	if err := ensurePrivateDirectory(e.Config.ReceiptDirectory); err != nil {
		return report, err
	}
	report = Report{SchemaVersion: Schema, HostID: e.Config.HostID, ManifestSHA256: e.Digest, Operation: operation, StartedAt: time.Now().UTC(), Items: []Item{}}
	defer func() {
		report.FinishedAt = time.Now().UTC()
		if err != nil {
			report.Result = "failed"
			report.Error = err.Error()
		}
		if _, statErr := os.Stat("/var/run/reboot-required"); statErr == nil {
			report.RebootRequired = true
		}
		raw, encodeErr := json.MarshalIndent(report, "", "  ")
		if encodeErr != nil {
			err = errors.Join(err, encodeErr)
			return
		}
		var nonce [16]byte
		if _, randomErr := rand.Read(nonce[:]); randomErr != nil {
			err = errors.Join(err, randomErr)
			return
		}
		path := filepath.Join(e.Config.ReceiptDirectory, report.StartedAt.Format("20060102T150405.000000000Z")+"-"+hex.EncodeToString(nonce[:])+".json")
		owner := rootOwner()
		owner.Mode = "0600"
		if receiptErr := publishExclusive(path, append(raw, '\n'), owner); receiptErr != nil {
			err = errors.Join(err, fmt.Errorf("installation receipt could not be saved: %w", receiptErr))
			report.Result = "failed"
			report.Error = err.Error()
		}
	}()
	if operation == "refresh-package-index" {
		_, err = e.command(ctx, "apt-get", "-o", "APT::Update::Error-Mode=any", "-o", "Acquire::AllowInsecureRepositories=false", "-o", "Acquire::AllowDowngradeToInsecureRepositories=false", "update")
		if err == nil {
			report.Result = "index-refreshed"
		}
		return report, err
	}
	report = e.Plan(ctx)
	report.Operation = operation
	if report.Result == "blocked" {
		return report, errors.New("preflight blocked; no package/account/configuration changes applied")
	}
	if operation != "apply" && report.Result != "ready" {
		return report, errors.New("apply host requirements before activating controls")
	}
	switch operation {
	case "apply":
		err = e.apply(ctx, &report)
		if err == nil {
			after := e.Plan(ctx)
			report.Items = after.Items
			report.Result = after.Result
			if after.Result != "ready" {
				err = errors.New("post-install inventory does not match manifest")
			}
		}
	case "activate-controls":
		err = e.activateControls(ctx)
		if err == nil {
			report.Result = "control-services-active-nfs-unchanged"
		}
	}
	return report, err
}

func (e *Engine) apply(ctx context.Context, report *Report) error {
	missing := map[string]bool{}
	for _, item := range report.Items {
		if item.Kind == "package" && item.Status == "missing" {
			missing[item.Name] = true
		}
	}
	packages := []Package{}
	for _, pkg := range e.Config.Packages {
		if missing[pkg.Name] {
			packages = append(packages, pkg)
		}
	}
	if len(packages) > 0 {
		for _, pkg := range packages {
			if err := e.checkPackageArchive(ctx, pkg); err != nil {
				return err
			}
		}
		// Re-simulate immediately before installation; the configured APT sources
		// may have changed since plan. Reject upgrades/removals in the proposed
		// transaction. APT's own locks serialize package database operations;
		// operators must keep the reviewed repository snapshot unchanged.
		output, err := e.command(ctx, "apt-get", aptArguments(packages, true)...)
		if err != nil {
			return errors.New("APT simulation failed before apply")
		}
		if err := validateTransaction(output, packages); err != nil {
			return err
		}
		guardArgs, err := e.aptGuardArguments(packages)
		if err != nil {
			return err
		}
		restore, err := blockPackageServiceStarts()
		if err != nil {
			return err
		}
		_, installErr := e.command(ctx, "apt-get", append(guardArgs, aptArguments(packages, false)...)...)
		if err := errors.Join(installErr, restore()); err != nil {
			return fmt.Errorf("package transaction failed; inspect receipt/dpkg state, no automatic rollback: %w", err)
		}
	}
	for _, account := range e.Config.Accounts {
		status, detail := e.accountStatus(ctx, account)
		if status == "blocked" {
			return errors.New(detail)
		}
		if status == "present" {
			continue
		}
		if _, err := e.command(ctx, "getent", "group", account.Name); err != nil {
			if _, err := e.command(ctx, "groupadd", "--system", "--gid", strconv.Itoa(account.GID), account.Name); err != nil {
				return fmt.Errorf("create group %s: %w", account.Name, err)
			}
		}
		if _, err := e.command(ctx, "useradd", "--system", "--no-create-home", "--uid", strconv.Itoa(account.UID), "--gid", strconv.Itoa(account.GID), "--home-dir", account.Home, "--shell", account.Shell, account.Name); err != nil {
			return fmt.Errorf("create account %s: %w", account.Name, err)
		}
	}
	directories := append([]Directory{}, e.Config.Directories...)
	sort.Slice(directories, func(i, j int) bool { return len(directories[i].Path) < len(directories[j].Path) })
	for _, dir := range directories {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, detail := inspectTarget(dir.Path, dir.Owner, true)
		if status == "blocked" {
			return errors.New(detail)
		}
		if status == "present" {
			continue
		}
		if err := createDirectory(dir.Path, dir.Owner); err != nil {
			return fmt.Errorf("create declared directory %s: %w", dir.Path, err)
		}
	}
	for _, file := range e.Config.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, detail := e.fileStatus(file)
		if status == "blocked" {
			return errors.New(detail)
		}
		if status != "missing" {
			continue
		}
		body, err := readRegular(file.Source, e.Config.Limits.FileBytes)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(body)
		if hex.EncodeToString(digest[:]) != file.SHA256 {
			return fmt.Errorf("source changed before installation: %s", file.Source)
		}
		if err := publishExclusive(file.Destination, body, file.Owner); err != nil {
			return fmt.Errorf("publish %s without overwrite: %w", file.Destination, err)
		}
	}
	// Installing unit files does not daemon-reload, enable or start anything.
	return nil
}

func (e *Engine) activateControls(ctx context.Context) error {
	controls := []Unit{}
	for _, unit := range e.Config.Units {
		if unit.Role == "o2-deployment-manager" || unit.Role == "release-coordinator" {
			controls = append(controls, unit)
		}
	}
	if len(controls) == 0 {
		return errors.New("no deployment manager or release coordinator units declared")
	}
	// Deployment manager first, coordinator second; no NF role is eligible for this action.
	sort.SliceStable(controls, func(i, j int) bool { return controls[i].Role < controls[j].Role })
	for _, unit := range controls {
		if _, err := e.command(ctx, "systemd-analyze", "verify", unit.File); err != nil {
			return fmt.Errorf("unit verification failed: %s", unit.Name)
		}
	}
	if _, err := e.command(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	for _, unit := range controls {
		if _, err := e.command(ctx, "systemctl", "enable", "--now", unit.Name); err != nil {
			return fmt.Errorf("activate control %s: %w", unit.Name, err)
		}
		if _, err := e.command(ctx, "systemctl", "is-active", "--quiet", unit.Name); err != nil {
			return fmt.Errorf("control not active: %s", unit.Name)
		}
	}
	return nil
}
