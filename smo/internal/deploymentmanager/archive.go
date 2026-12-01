// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DeterministicTarGzip packs a directory into a reproducible tar-gzip
// artifact: sorted entries, zero timestamps, no owner, no symbolic links.
func DeterministicTarGzip(source, destination string) error {
	entries := []string{}
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == source {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			return fmt.Errorf("artifact source contains forbidden entry %s", path)
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		entries = append(entries, relative)
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(entries)
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	zipped := gzip.NewWriter(output)
	zipped.Header.ModTime = time.Unix(0, 0)
	zipped.Header.OS = 255
	writer := tar.NewWriter(zipped)
	complete := false
	defer func() {
		if !complete {
			_ = writer.Close()
			_ = zipped.Close()
			_ = output.Close()
			_ = os.Remove(destination)
		}
	}()
	for _, relative := range entries {
		full := filepath.Join(source, relative)
		info, err := os.Lstat(full)
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relative)
		header.ModTime, header.AccessTime, header.ChangeTime = time.Unix(0, 0), time.Time{}, time.Time{}
		header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
		// Mode bits are the checkout's, not the package's: a WSL /mnt/c tree
		// reads 0777 and an EC2 clone 0664, and the registered digest must
		// not depend on which host ran the packager. Content never needs
		// execute bits (configuration documents); directories are 0755.
		if info.IsDir() {
			header.Mode = 0o755
		} else {
			header.Mode = 0o644
		}
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			file, err := os.Open(full)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(writer, file)
			closeErr := file.Close()
			if err := errors.Join(copyErr, closeErr); err != nil {
				return err
			}
		}
	}
	err = errors.Join(writer.Close(), zipped.Close(), output.Sync(), output.Close())
	complete = err == nil
	return err
}

// ExtractTarGzip unpacks an artifact into destination, refusing absolute
// paths, traversal, links and special files.
func ExtractTarGzip(archivePath, destination string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	cleanDestination := filepath.Clean(destination)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		clean := filepath.Clean(filepath.FromSlash(header.Name))
		if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return errors.New("artifact contains an unsafe path")
		}
		target := filepath.Join(cleanDestination, clean)
		if target != cleanDestination && !strings.HasPrefix(target, cleanDestination+string(filepath.Separator)) {
			return errors.New("artifact entry escapes destination")
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			if header.Size < 0 {
				return errors.New("artifact contains an invalid file size")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, os.FileMode(header.Mode)&0o750)
			if err != nil {
				return err
			}
			_, copyErr := io.CopyN(out, reader, header.Size)
			syncErr := out.Sync()
			closeErr := out.Close()
			if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
				return err
			}
		default:
			return fmt.Errorf("artifact entry %q uses forbidden type %d", header.Name, header.Typeflag)
		}
	}
	return nil
}

// FileSHA256 hashes a regular, non-symbolic-link file.
func FileSHA256(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("path must be a regular non-symbolic-link file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
