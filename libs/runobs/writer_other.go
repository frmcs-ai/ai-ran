//go:build !linux

package runobs

import "errors"

func watchCaptureWriter(dir, output string, limit int) (*captureWriter, error) {
	return nil, errors.New("source-owned capture writer notifications require Linux")
}
