package config

import "testing"

// TestFsObservationPolicyDefaultsOn guards the read-before-write switch: it is
// on unless the user turns it off.
func TestFsObservationPolicyDefaultsOn(t *testing.T) {
	if !defaultConfig().FsObservationPolicy {
		t.Fatal("fs_observation_policy should default to true")
	}
}
