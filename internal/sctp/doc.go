// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package sctp provides the SCTP association used by F1AP and E2AP.
//
// Local TS 38.472 v19.0.0 clause 7 requires SCTP for F1-C, an IANA-assigned
// PPID in big-endian byte order, one stream pair reserved for non-UE
// signalling, at least one different pair for UE signalling, stable per-UE
// association/stream binding, and support for a multi-homed remote endpoint.
// The F1 callers enforce stream roles; this package applies the configured
// stream counts to SCTP INIT and supports a comma-separated remote address
// set for one multi-homed association.
//
// The package exposes a single shape — Client — that wraps a
// long-lived dialer goroutine. Frames are pushed in via Send and
// received via the Frames channel. A backoff-based reconnect loop
// runs whenever the underlying association dies.
package sctp
