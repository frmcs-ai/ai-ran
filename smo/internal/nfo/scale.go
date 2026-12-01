// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nfo

import (
	"context"
	"errors"
	"fmt"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
)

// Scale requests a Scale VNF task on the named instance (ETSI GS NFV-SOL
// 003 clause 5.4.5): positive steps SCALE_OUT, negative SCALE_IN. It
// returns the operation occurrence id; a deployment manager whose VNFD
// declares no scaling aspects answers 422, surfaced as the error.
func (o *Orchestrator) Scale(ctx context.Context, name, aspectID string, numSteps int32) (string, error) {
	dms, instance, err := o.locate(ctx, name)
	if err != nil {
		return "", err
	}
	kind := vnflcm.SCALEOUT
	if numSteps < 0 {
		kind = vnflcm.SCALEIN
		numSteps = -numSteps
	}
	steps := int(numSteps)
	return dms.Scale(ctx, instance.Id, vnflcm.ScaleVnfRequest{Type: kind, AspectId: &aspectID, NumberOfSteps: &steps})
}

// Heal requests a Heal VNF task on the named instance (clause 5.4.9).
func (o *Orchestrator) Heal(ctx context.Context, name string, params map[string]any) (string, error) {
	dms, instance, err := o.locate(ctx, name)
	if err != nil {
		return "", err
	}
	request := vnflcm.HealVnfRequest{}
	if len(params) > 0 {
		additional := vnflcm.KeyValuePairs(params)
		request.AdditionalParams = &additional
	}
	return dms.Heal(ctx, instance.Id, request)
}

// locate resolves the desired entry of name to the O2dms client of its
// deployment manager and the VNF instance carrying that name.
func (o *Orchestrator) locate(ctx context.Context, name string) (*o2.VnflcmClient, vnflcm.VnfInstance, error) {
	if o.o2 == nil || !o.o2.Enabled() {
		return nil, vnflcm.VnfInstance{}, errors.New("nfo: O2 is not configured")
	}
	o.mu.RLock()
	desired, ok := o.desired[name]
	o.mu.RUnlock()
	if !ok {
		return nil, vnflcm.VnfInstance{}, errors.New("nfo: no desired entry named " + name)
	}
	dms, err := o.o2.DMS(ctx, desired.DeploymentManagerID)
	if err != nil {
		return nil, vnflcm.VnfInstance{}, err
	}
	instances, err := dms.VnfInstances(ctx, o2.FilterEq("vnfInstanceName", name))
	if err != nil {
		return nil, vnflcm.VnfInstance{}, err
	}
	if len(instances) != 1 {
		return nil, vnflcm.VnfInstance{}, fmt.Errorf("nfo: deployment manager %s holds %d VNF instances named %s", desired.DeploymentManagerID, len(instances), name)
	}
	return dms, instances[0], nil
}
