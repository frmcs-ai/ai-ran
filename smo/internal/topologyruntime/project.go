// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package topologyruntime

import (
	"fmt"
	"sort"

	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// Projection is a deterministic runtime view of one canonical document.
// O1Targets and ObservabilityTargets contain remote active components only;
// locally configured SMO observability targets are merged by Controller.
type Projection struct {
	Revision             uint64
	O1Targets            []targets.Target
	ObservabilityTargets []observability.Target
}

// Project is pure: it validates the complete graph and maps only components
// explicitly referenced by lifecycle-active gNB records. Names, roles,
// endpoints, credentials, scopes, and gNB relationships are never inferred.
func Project(document topology.Document) (Projection, error) {
	if err := document.Validate(); err != nil {
		return Projection{}, fmt.Errorf("topologyruntime: invalid topology: %w", err)
	}

	activeGNBsByComponent := make(map[string]map[string]struct{})
	for _, gnb := range document.GNBs {
		if gnb.Lifecycle != topology.LifecycleActive {
			continue
		}
		references := make([]string, 0, 1+len(gnb.CUUPComponents)+len(gnb.DUComponents)+len(gnb.RICComponents))
		if gnb.CUCPComponent != "" {
			references = append(references, gnb.CUCPComponent)
		}
		references = append(references, gnb.CUUPComponents...)
		references = append(references, gnb.DUComponents...)
		references = append(references, gnb.RICComponents...)
		for _, componentID := range references {
			gnbIDs := activeGNBsByComponent[componentID]
			if gnbIDs == nil {
				gnbIDs = make(map[string]struct{})
				activeGNBsByComponent[componentID] = gnbIDs
			}
			gnbIDs[gnb.ID] = struct{}{}
		}
	}

	projection := Projection{Revision: document.Revision}
	for _, component := range document.Components {
		gnbSet, active := activeGNBsByComponent[component.ID]
		if !active {
			continue
		}
		gnbIDs := make([]string, 0, len(gnbSet))
		for id := range gnbSet {
			gnbIDs = append(gnbIDs, id)
		}
		sort.Strings(gnbIDs)

		role, err := projectRole(component.Role)
		if err != nil {
			return Projection{}, err
		}
		credentialRef, err := projectO1Credential(component.O1)
		if err != nil {
			return Projection{}, err
		}
		bearerTokenFile, err := projectObservabilityCredential(component.Observability)
		if err != nil {
			return Projection{}, err
		}

		runtimeTarget := targets.Target{
			Name:               component.ID,
			Role:               role,
			Scope:              string(component.Observability.Scope),
			GNBIDs:             append([]string(nil), gnbIDs...),
			Addr:               component.O1.Address,
			User:               component.O1.Username,
			AuthMode:           string(component.O1.AuthMode),
			CredentialRef:      credentialRef,
			HostKey:            component.O1.HostKey,
			SnapshotURL:        component.Observability.SnapshotURL,
			EffectiveConfigURL: component.Observability.EffectiveConfigURL,
			OperatorURL:        component.LocalOperator.URL,
			BearerTokenFile:    bearerTokenFile,
		}
		observabilityTarget := observability.Target{
			Name:               component.ID,
			Role:               string(component.Role),
			Scope:              string(component.Observability.Scope),
			Source:             observability.SourceHTTP,
			GNBIDs:             append([]string(nil), gnbIDs...),
			SnapshotURL:        component.Observability.SnapshotURL,
			EffectiveConfigURL: component.Observability.EffectiveConfigURL,
			OperatorURL:        component.LocalOperator.URL,
			BearerTokenFile:    bearerTokenFile,
		}
		if err := observability.ValidateTarget(observabilityTarget); err != nil {
			return Projection{}, fmt.Errorf("topologyruntime: project component %q: %w", component.ID, err)
		}
		projection.O1Targets = append(projection.O1Targets, runtimeTarget)
		projection.ObservabilityTargets = append(projection.ObservabilityTargets, observabilityTarget)
	}
	sort.Slice(projection.O1Targets, func(i, j int) bool {
		return projection.O1Targets[i].Name < projection.O1Targets[j].Name
	})
	sort.Slice(projection.ObservabilityTargets, func(i, j int) bool {
		return projection.ObservabilityTargets[i].Name < projection.ObservabilityTargets[j].Name
	})
	return projection, nil
}

func projectRole(role topology.Role) (targets.Role, error) {
	switch role {
	case topology.RoleOCUCP:
		return targets.RoleOCUCP, nil
	case topology.RoleOCUUP:
		return targets.RoleOCUUP, nil
	case topology.RoleODU:
		return targets.RoleODU, nil
	case topology.RoleRIC:
		return targets.RoleRIC, nil
	default:
		return "", fmt.Errorf("topologyruntime: unsupported component role %q", role)
	}
}

func projectO1Credential(endpoint topology.O1Endpoint) (string, error) {
	switch endpoint.AuthMode {
	case topology.AuthPasswordFile:
		return endpoint.PasswordFile, nil
	case topology.AuthPrivateKeyFile:
		return endpoint.PrivateKeyFile, nil
	default:
		return "", fmt.Errorf("topologyruntime: unsupported O1 auth mode %q", endpoint.AuthMode)
	}
}

func projectObservabilityCredential(endpoint topology.ObservabilityEndpoint) (string, error) {
	switch endpoint.AuthMode {
	case topology.ObservabilityAuthNone:
		return "", nil
	case topology.ObservabilityAuthBearerFile:
		return endpoint.BearerTokenFile, nil
	default:
		return "", fmt.Errorf("topologyruntime: unsupported observability auth mode %q", endpoint.AuthMode)
	}
}
