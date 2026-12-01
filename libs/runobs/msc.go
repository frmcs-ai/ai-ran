// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// MSCConfig is optional deployment policy. No renderer is discovered from PATH
// and no public rendering service is used. Rendering is not conformance checking.
type MSCConfig struct {
	JavaPath       string        `yaml:"java_path"`
	JarPath        string        `yaml:"jar_path"`
	JarSHA256      string        `yaml:"jar_sha256"`
	Timeout        time.Duration `yaml:"timeout"`
	MaxMessages    int           `yaml:"max_messages"`
	MaxInputBytes  int64         `yaml:"max_input_bytes"`
	MaxOutputBytes int64         `yaml:"max_output_bytes"`
	MaxHeapMB      int           `yaml:"max_heap_mb"`
	MaxConcurrent  int           `yaml:"max_concurrent"`
}

func (c *MSCConfig) Validate() error {
	if c == nil {
		return nil
	}
	if !filepath.IsAbs(c.JavaPath) || !filepath.IsAbs(c.JarPath) || !sha256Pattern.MatchString(c.JarSHA256) || c.Timeout <= 0 || c.MaxMessages <= 0 || c.MaxInputBytes <= 0 || c.MaxOutputBytes <= 0 || c.MaxHeapMB <= 0 || c.MaxConcurrent <= 0 {
		return errors.New("MSC requires explicit absolute Java/JAR paths, SHA256 and positive time/message/byte/heap/concurrency limits")
	}
	return nil
}

type MSCMessage struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Label       string `json:"label"`
}

// Labels are data only. Strip diagram directives, link/HTML markup and control
// syntax. Participant identifiers and hyperlinks are generated, never supplied.
func diagramLabel(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" .,:_/-=()#", r) {
			return r
		}
		return ' '
	}, s)
}
func MSCSource(messages []MSCMessage, limit int) (string, error) {
	if len(messages) == 0 || len(messages) > limit {
		return "", errors.New("select a nonempty bounded message window")
	}
	var out strings.Builder
	out.WriteString("@startuml\nhide footbox\nautonumber\ntitle Capture observations - not proof of peer acceptance\n")
	participants := map[string]string{}
	identities := map[string]bool{}
	for _, m := range messages {
		if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(diagramLabel(m.Source)) == "" || strings.TrimSpace(diagramLabel(m.Destination)) == "" || identities[m.ID] {
			return "", errors.New("each MSC message requires packet identity and unambiguous endpoints")
		}
		identities[m.ID] = true
		for _, endpoint := range []string{m.Source, m.Destination} {
			if _, ok := participants[endpoint]; !ok {
				alias := "p" + strconv.Itoa(len(participants))
				participants[endpoint] = alias
				fmt.Fprintf(&out, "participant \"%s\" as %s\n", diagramLabel(endpoint), alias)
			}
		}
	}
	for i, m := range messages {
		// Fragment-only links cannot leak packet data to an external host.
		fmt.Fprintf(&out, "%s -> %s : [[#packet-%d %s]]\n", participants[m.Source], participants[m.Destination], i, diagramLabel(m.Label))
	}
	out.WriteString("note over " + participants[messages[0].Source] + " : Cross-host clock alignment not established.\n@enduml\n")
	return out.String(), nil
}
func RenderMSC(ctx context.Context, c *MSCConfig, messages []MSCMessage) (string, []byte, error) {
	if c == nil {
		return "", nil, errors.New("private PlantUML renderer is not configured")
	}
	if err := c.Validate(); err != nil {
		return "", nil, err
	}
	source, err := MSCSource(messages, c.MaxMessages)
	if err != nil {
		return "", nil, err
	}
	if int64(len(source)) > c.MaxInputBytes {
		return "", nil, errors.New("MSC source exceeds configured input limit")
	}
	hash, err := fileSHA256(c.JarPath)
	if err != nil || hash != c.JarSHA256 {
		return "", nil, errors.New("PlantUML JAR missing or hash mismatch")
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	// Do not inherit JAVA_TOOL_OPTIONS or user classpath/plugin injection.
	cmd := exec.CommandContext(ctx, c.JavaPath, "-Xmx"+strconv.Itoa(c.MaxHeapMB)+"m", "-Djava.awt.headless=true", "-DPLANTUML_SECURITY_PROFILE=SANDBOX", "-jar", c.JarPath, "-pipe", "-tsvg", "-charset", "UTF-8")
	cmd.Env = []string{"PLANTUML_SECURITY_PROFILE=SANDBOX"}
	cmd.Stdin = strings.NewReader(source)
	output := limitedBuffer{limit: c.MaxOutputBytes}
	stderr := limitedBuffer{limit: c.MaxOutputBytes}
	cmd.Stdout = &output
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return source, nil, fmt.Errorf("private PlantUML renderer failed: %w", err)
	}
	if output.exceeded {
		return source, nil, errors.New("MSC exceeds configured SVG size limit")
	}
	if !strings.Contains(output.String(), "<svg") {
		return source, nil, errors.New("renderer did not return SVG")
	}
	return source, append([]byte(nil), output.Bytes()...), nil
}
