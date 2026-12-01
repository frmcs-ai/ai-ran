// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrm

import (
	"context"
	"testing"
	"time"
)

func TestManagerConfigurationFailsClosed(t *testing.T) {
	valid := Config{MaxUEs: 64, DRBBudget: 32, PRBCeiling: 273, MetricsPublishInterval: 500 * time.Millisecond, QoSHintEntries: 17,
		SlicePolicy: SliceAdmissionPolicy{Unknown: UnknownSliceReject}}
	if err := New(valid, nil, nil).Start(context.Background()); err != nil {
		t.Fatalf("explicit configuration rejected: %v", err)
	}

	cases := map[string]Config{
		"max UEs":          {DRBBudget: 32, PRBCeiling: 273, MetricsPublishInterval: time.Second, QoSHintEntries: 17},
		"DRB budget":       {MaxUEs: 64, PRBCeiling: 273, MetricsPublishInterval: time.Second, QoSHintEntries: 17},
		"PRB ceiling":      {MaxUEs: 64, DRBBudget: 32, MetricsPublishInterval: time.Second, QoSHintEntries: 17},
		"publish interval": {MaxUEs: 64, DRBBudget: 32, PRBCeiling: 273, QoSHintEntries: 17},
		"QoS hint entries": {MaxUEs: 64, DRBBudget: 32, PRBCeiling: 273, MetricsPublishInterval: time.Second},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if err := New(cfg, nil, nil).Start(context.Background()); err == nil {
				t.Fatal("incomplete configuration was silently defaulted")
			}
		})
	}
}
