// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Get issues a NETCONF <get> with the given filter. Returns the raw
// <rpc-reply>…</rpc-reply> frame (caller decodes per model).
func (c *Client) Get(ctx context.Context, filter string) ([]byte, error) {
	inner := `<get/>`
	if filter != "" {
		inner = fmt.Sprintf(`<get><filter type="subtree">%s</filter></get>`, filter)
	}
	_, ch, err := c.sendRPC(inner)
	if err != nil {
		return nil, err
	}
	return c.waitRPC(ctx, ch)
}

// GetConfig issues a NETCONF <get-config>. `source` is the datastore
// ("running" by default).
func (c *Client) GetConfig(ctx context.Context, source, filter string) ([]byte, error) {
	started := time.Now()
	if err := c.awaitReady(ctx); err != nil {
		c.log.Warnf("[o1/cm] get-config blocked target=%s source=%s elapsed=%s error=%v", c.target.Name, source, time.Since(started), err)
		return nil, err
	}
	if source == "" {
		source = "running"
	}
	inner := fmt.Sprintf(`<get-config><source><%[1]s/></source>`, source)
	if filter != "" {
		inner += fmt.Sprintf(`<filter type="subtree">%s</filter>`, filter)
	}
	inner += `</get-config>`
	id, ch, err := c.sendRPC(inner)
	if err != nil {
		return nil, err
	}
	reply, err := c.waitRPC(ctx, ch)
	if err != nil {
		c.log.Warnf("[o1/cm] get-config failed target=%s source=%s message_id=%s elapsed=%s error=%v",
			c.target.Name, source, id, time.Since(started), err)
		return nil, err
	}
	c.log.Debugf("[o1/cm] get-config complete target=%s source=%s message_id=%s elapsed=%s response_bytes=%d rpc_error=%t",
		c.target.Name, source, id, time.Since(started), len(reply), isRPCError(reply))
	return reply, nil
}

// EditConfig issues a NETCONF <edit-config> with the implicit
// default-operation="merge" (RFC 6241 §7.2). `target` is the
// datastore (typically "candidate" if the device supports it, else
// "running"). `config` is the NETCONF XML content of <config> (RFC
// 6241 clause 7.2); callers render RFC 7951 documents with libs/o1xml.
func (c *Client) EditConfig(ctx context.Context, target, config string) error {
	return c.editConfig(ctx, target, config, "")
}

// EditConfigReplace issues an <edit-config> with
// default-operation="replace" — incoming scalars overwrite existing
// values on the device. Used by the SMO intent reconciler so a
// declared desired state actually takes effect.
func (c *Client) EditConfigReplace(ctx context.Context, target, config string) error {
	return c.editConfig(ctx, target, config, "replace")
}

func (c *Client) editConfig(ctx context.Context, target, config, defaultOp string) error {
	started := time.Now()
	if err := c.awaitReady(ctx); err != nil {
		c.log.Warnf("[o1/cm] edit-config blocked target=%s datastore=%s elapsed=%s error=%v", c.target.Name, target, time.Since(started), err)
		return err
	}
	if target == "" {
		target = "running"
	}
	if config == "" {
		return errors.New("o1/cm: edit-config: empty config")
	}
	inner := fmt.Sprintf(
		`<edit-config><target><%[1]s/></target>`, target)
	if defaultOp != "" {
		inner += fmt.Sprintf(`<default-operation>%s</default-operation>`, defaultOp)
	}
	inner += fmt.Sprintf(`<config>%s</config></edit-config>`, config)
	id, ch, err := c.sendRPC(inner)
	if err != nil {
		return err
	}
	reply, err := c.waitRPC(ctx, ch)
	if err != nil {
		c.log.Warnf("[o1/cm] edit-config failed target=%s datastore=%s operation=%s message_id=%s elapsed=%s error=%v",
			c.target.Name, target, defaultOp, id, time.Since(started), err)
		return err
	}
	if isRPCError(reply) {
		c.log.Errorf("[o1/cm] edit-config rejected target=%s datastore=%s operation=%s message_id=%s elapsed=%s response_bytes=%d",
			c.target.Name, target, defaultOp, id, time.Since(started), len(reply))
		return fmt.Errorf("o1/cm: edit-config failed target=%s message_id=%s %s", c.target.Name, id, rpcErrorSummary(reply))
	}
	c.log.Infof("[o1/cm] edit-config accepted target=%s datastore=%s operation=%s message_id=%s elapsed=%s request_bytes=%d",
		c.target.Name, target, defaultOp, id, time.Since(started), len(config))
	return nil
}

// Commit issues a NETCONF <commit> (only meaningful with :candidate).
func (c *Client) Commit(ctx context.Context) error {
	started := time.Now()
	if err := c.awaitReady(ctx); err != nil {
		return err
	}
	id, ch, err := c.sendRPC(`<commit/>`)
	if err != nil {
		return err
	}
	reply, err := c.waitRPC(ctx, ch)
	if err != nil {
		return err
	}
	if isRPCError(reply) {
		c.log.Errorf("[o1/cm] commit rejected target=%s message_id=%s elapsed=%s response_bytes=%d",
			c.target.Name, id, time.Since(started), len(reply))
		return fmt.Errorf("o1/cm: commit failed target=%s message_id=%s %s", c.target.Name, id, rpcErrorSummary(reply))
	}
	c.log.Infof("[o1/cm] commit accepted target=%s message_id=%s elapsed=%s", c.target.Name, id, time.Since(started))
	return nil
}

// DiscardChanges rolls the :candidate datastore back to :running.
func (c *Client) DiscardChanges(ctx context.Context) error {
	_, ch, err := c.sendRPC(`<discard-changes/>`)
	if err != nil {
		return err
	}
	_, err = c.waitRPC(ctx, ch)
	return err
}

// EditCommit is a transactional helper: edit-config(candidate) +
// commit; on either failure it issues discard-changes so half-
// applied state doesn't stick.
func (c *Client) EditCommit(ctx context.Context, config string) error {
	if err := c.EditConfig(ctx, "candidate", config); err != nil {
		_ = c.DiscardChanges(ctx)
		return err
	}
	if err := c.Commit(ctx); err != nil {
		_ = c.DiscardChanges(ctx)
		return err
	}
	return nil
}

// EditCommitReplace is the replace-semantic counterpart to
// EditCommit. The SMO intent reconciler uses this so a desired
// scalar value actually overwrites the device's current value.
func (c *Client) EditCommitReplace(ctx context.Context, config string) error {
	if err := c.EditConfigReplace(ctx, "candidate", config); err != nil {
		_ = c.DiscardChanges(ctx)
		return err
	}
	if err := c.Commit(ctx); err != nil {
		_ = c.DiscardChanges(ctx)
		return err
	}
	return nil
}

// GetSchema implements RFC 6022 §3: fetches the named YANG module
// the device exposes. Returns the raw module text.
func (c *Client) GetSchema(ctx context.Context, identifier, version, format string) ([]byte, error) {
	if format == "" {
		format = "yang"
	}
	inner := fmt.Sprintf(
		`<get-schema xmlns="urn:ietf:params:xml:ns:yang:ietf-netconf-monitoring">`+
			`<identifier>%s</identifier>`+
			`<version>%s</version>`+
			`<format>%s</format></get-schema>`,
		identifier, version, format)
	_, ch, err := c.sendRPC(inner)
	if err != nil {
		return nil, err
	}
	return c.waitRPC(ctx, ch)
}

// HasCapability returns true when the peer's <hello> advertised the
// given capability URN (e.g. ":candidate", ":validate", ":startup").
func (c *Client) HasCapability(needle string) bool {
	c.mu.Lock()
	caps := c.caps
	c.mu.Unlock()
	for _, cap := range caps {
		if strings.Contains(cap, needle) {
			return true
		}
	}
	return false
}

// CloseSession issues a graceful <close-session>.
func (c *Client) CloseSession(ctx context.Context) error {
	_, ch, err := c.sendRPC(`<close-session/>`)
	if err != nil {
		return err
	}
	_, err = c.waitRPC(ctx, ch)
	return err
}

// isRPCError returns true if a reply carries an <rpc-error> element.
func isRPCError(reply []byte) bool {
	if len(reply) == 0 {
		return false
	}
	return containsSubstring(reply, []byte("<rpc-error"))
}

func containsSubstring(hay, needle []byte) bool {
	if len(needle) == 0 || len(hay) < len(needle) {
		return false
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		if equalBytes(hay[i:i+len(needle)], needle) {
			return true
		}
	}
	return false
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
