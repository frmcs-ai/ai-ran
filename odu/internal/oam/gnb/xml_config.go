// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// XML-config plumbing shared by handover, network-config, and other
// gNB ports. Mirrors ems-gnb/models/xml_config.py.
//
// The Python reference uses ElementTree's `{*}<tag>` namespace
// wildcard so write-back doesn't have to track per-prefix
// namespaces. We reproduce that with beevik/etree's
// FindElements("//<tag>") which already matches by local-name when
// no prefix is given.

package gnb

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/beevik/etree"
)

// ConfigPaths bundles the file-key lookups the Flask reference
// pulled from config.json. Override per-deployment; production code
// pulls these from the host's etc directory.
type ConfigPaths struct {
	DUGNBConfigFile string
	DUMEConfigFile  string
	CUGNBConfigFile string
	CUMEConfigFile  string
	ETH0Path        string
	GNBSWVersion    string
	UpgradeDir      string
	SysConfigCU     string
	SysConfigDU     string
	XMLTemplateDir  string
}

// DefaultConfigPaths matches the ems-gnb config.json defaults.
func DefaultConfigPaths() ConfigPaths {
	return ConfigPaths{
		DUGNBConfigFile: "/du/config/gnb_config.xml",
		DUMEConfigFile:  "/du/config/me_config.xml",
		CUGNBConfigFile: "/cu/config/gnb_config.xml",
		CUMEConfigFile:  "/cu/config/me_config.xml",
		ETH0Path:        "/etc/systemd/network/eth0.network",
		GNBSWVersion:    "/raptor/etc/raptor2_software_version.txt",
		UpgradeDir:      "/tmp/ems-upgrade",
		SysConfigCU:     "/cu/config/sys_config.txt",
		SysConfigDU:     "/du/config/sys_config.txt",
		XMLTemplateDir:  "/etc/raptor2/templates",
	}
}

// Paths is the package-level singleton. Override at startup with
// SetPaths() if a config.json-style override file is consulted.
var (
	pathsMu sync.RWMutex
	paths   = DefaultConfigPaths()
)

// SetPaths mutates the package-level config paths.
func SetPaths(p ConfigPaths) {
	pathsMu.Lock()
	defer pathsMu.Unlock()
	paths = p
}

// Paths returns a copy of the current ConfigPaths.
func Paths() ConfigPaths {
	pathsMu.RLock()
	defer pathsMu.RUnlock()
	return paths
}

// FieldEntry maps a logical config key (e.g. "ChannelBwMHz") to the
// file + parent-tag + child-tag that holds it.
type FieldEntry struct {
	FileKey string
	Parent  string
	Child   string
}

// FieldRegistry mirrors the FIELD_REGISTRY dict in xml_config.py.
// Add new logical keys here as they're surfaced in the EMS UI.
var FieldRegistry = map[string]FieldEntry{
	"ChannelBwMHz":      {FileKey: "du_gnb_config_file", Parent: "dlFreqInfo", Child: "bSChannelBwDL"},
	"FrequencyBand":     {FileKey: "du_gnb_config_file", Parent: "dlFreqInfo", Child: "nrFreqBand"},
	"SubCarrierSpacing": {FileKey: "du_gnb_config_file", Parent: "subCarrierCfg", Child: "subCarrierSpacing"},
	"DlCenterFreq":      {FileKey: "du_gnb_config_file", Parent: "l1-CfgInfo", Child: "nDlCenterFreq"},
	"UlCenterFreq":      {FileKey: "du_gnb_config_file", Parent: "l1-CfgInfo", Child: "nUlCenterFreq"},
	"MCC":               {FileKey: "du_gnb_config_file", Parent: "pLMNInfoList", Child: "MCC"},
	"MNC":               {FileKey: "du_gnb_config_file", Parent: "pLMNInfoList", Child: "MNC"},
	"SST":               {FileKey: "du_gnb_config_file", Parent: "pLMNInfoList", Child: "sst"},
	"SD":                {FileKey: "du_gnb_config_file", Parent: "pLMNInfoList", Child: "sd"},
	"DlMimo":            {FileKey: "du_gnb_config_file", Parent: "macCfgCmn", Child: "dlNumAntPorts"},
	"UlMimo":            {FileKey: "du_gnb_config_file", Parent: "macCfgCmn", Child: "ulNumOfAntPorts"},
	"CellId":            {FileKey: "du_me_config_file", Parent: "NRCellDU", Child: "nCI"},
	"PCI":               {FileKey: "du_me_config_file", Parent: "NRCellDU", Child: "nRPCI"},
	"TAC":               {FileKey: "du_me_config_file", Parent: "NRCellDU", Child: "nRTAC"},
	"TxPower":           {FileKey: "du_me_config_file", Parent: "NRSectorCarrier", Child: "configuredMaxTxPower"},
	"GnbId":             {FileKey: "du_me_config_file", Parent: "GNBDUFunction", Child: "gNBId"},
	"AmfIp":             {FileKey: "cu_me_config_file", Parent: "EP_NgC", Child: "remoteAddress"},
}

func resolveFileKey(key string) (string, error) {
	p := Paths()
	switch key {
	case "du_gnb_config_file":
		return p.DUGNBConfigFile, nil
	case "du_me_config_file":
		return p.DUMEConfigFile, nil
	case "cu_gnb_config_file":
		return p.CUGNBConfigFile, nil
	case "cu_me_config_file":
		return p.CUMEConfigFile, nil
	}
	return "", fmt.Errorf("unknown file key: %s", key)
}

// ReadXMLField returns the text value at parentTag/childTag[index].
// Falls back to a non-indexed search if the requested index has no
// matching child. Mirrors xml_config.read_field.
func ReadXMLField(filePath, parentTag, childTag string, index int) (string, error) {
	doc := etree.NewDocument()
	if err := doc.ReadFromFile(filePath); err != nil {
		return "", fmt.Errorf("parse %s: %w", filePath, err)
	}
	parents := findByLocalName(doc.Root(), parentTag)
	if index < len(parents) {
		if child := firstChildByLocalName(parents[index], childTag); child != nil {
			return child.Text(), nil
		}
	}
	for _, p := range parents {
		if child := firstChildByLocalName(p, childTag); child != nil {
			return child.Text(), nil
		}
	}
	return "", fmt.Errorf("field %s/%s[%d] not found in %s",
		parentTag, childTag, index, filePath)
}

// WriteXMLField sets the text value at parentTag/childTag[index] and
// writes the document back atomically (temp file + rename). Mirrors
// xml_config.write_field with the same fallback behaviour.
func WriteXMLField(filePath, parentTag, childTag, value string, index int) error {
	doc := etree.NewDocument()
	if err := doc.ReadFromFile(filePath); err != nil {
		return fmt.Errorf("parse %s: %w", filePath, err)
	}
	parents := findByLocalName(doc.Root(), parentTag)

	var child *etree.Element
	if index < len(parents) {
		child = firstChildByLocalName(parents[index], childTag)
	}
	if child == nil {
		for _, p := range parents {
			if c := firstChildByLocalName(p, childTag); c != nil {
				child = c
				break
			}
		}
	}
	if child == nil {
		return fmt.Errorf("child %s not found under any %s in %s",
			childTag, parentTag, filePath)
	}
	child.SetText(value)
	return atomicWrite(filePath, doc)
}

func atomicWrite(path string, doc *etree.Document) error {
	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, ".xml.tmp.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	doc.Indent(2)
	if _, err := doc.WriteTo(tmp); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// findByLocalName walks the document and returns every element
// whose unqualified tag name matches. Equivalent to ".//{*}<tag>".
func findByLocalName(root *etree.Element, tag string) []*etree.Element {
	if root == nil {
		return nil
	}
	var out []*etree.Element
	var walk func(*etree.Element)
	walk = func(el *etree.Element) {
		if localName(el.Tag) == tag {
			out = append(out, el)
		}
		for _, child := range el.ChildElements() {
			walk(child)
		}
	}
	walk(root)
	return out
}

func firstChildByLocalName(parent *etree.Element, tag string) *etree.Element {
	if parent == nil {
		return nil
	}
	for _, c := range parent.ChildElements() {
		if localName(c.Tag) == tag {
			return c
		}
	}
	return nil
}

// localName strips the optional "ns:" prefix etree leaves on the
// Tag field when the document declares namespaces.
func localName(s string) string {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// ReadConfigValue looks up the FieldRegistry for `key` and returns
// the value. Returns an error when the key is unknown or the file
// path is empty.
func ReadConfigValue(key string, index int) (string, error) {
	entry, ok := FieldRegistry[key]
	if !ok {
		return "", fmt.Errorf("unknown config key: %s", key)
	}
	path, err := resolveFileKey(entry.FileKey)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("empty file path for " + entry.FileKey)
	}
	return ReadXMLField(path, entry.Parent, entry.Child, index)
}

// WriteConfigValue is the registry-driven write helper.
func WriteConfigValue(key, value string, index int) error {
	entry, ok := FieldRegistry[key]
	if !ok {
		return fmt.Errorf("unknown config key: %s", key)
	}
	path, err := resolveFileKey(entry.FileKey)
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("empty file path for " + entry.FileKey)
	}
	return WriteXMLField(path, entry.Parent, entry.Child, value, index)
}
