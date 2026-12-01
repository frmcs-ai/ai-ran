// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package localid

import "testing"

func TestValidate(t *testing.T) {
	t.Parallel()

	for _, value := range []string{
		"du-1",
		"cu_cp.01",
		"RIC_A",
		"a",
		".hidden",
		"trailing.",
		"embedded..dots",
	} {
		value := value
		t.Run("valid_"+value, func(t *testing.T) {
			t.Parallel()
			if err := Validate(value); err != nil {
				t.Fatalf("Validate(%q): %v", value, err)
			}
			if !Valid(value) {
				t.Fatalf("Valid(%q) = false", value)
			}
		})
	}

	for _, value := range []string{
		"",
		".",
		"..",
		"../du-1",
		"du-1/../cu-1",
		`..\du-1`,
		`du-1\cu-1`,
		"/var/lib/gnb",
		`C:\gnb\du-1`,
		"du:stream",
		"du 1",
		"du\n1",
	} {
		value := value
		t.Run("invalid", func(t *testing.T) {
			t.Parallel()
			if err := Validate(value); err == nil {
				t.Fatalf("Validate(%q) unexpectedly succeeded", value)
			}
			if Valid(value) {
				t.Fatalf("Valid(%q) = true", value)
			}
		})
	}
}
