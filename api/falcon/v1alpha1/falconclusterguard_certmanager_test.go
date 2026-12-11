package v1alpha1

import (
	"testing"

	"k8s.io/utils/ptr"
)

func TestFalconClusterGuardCertManager_IsEnabled(t *testing.T) {
	tests := []struct {
		name string
		cm   *FalconClusterGuardCertManager
		want bool
	}{
		{name: "nil receiver", cm: nil, want: false},
		{name: "unset", cm: &FalconClusterGuardCertManager{}, want: false},
		{name: "false", cm: &FalconClusterGuardCertManager{Enabled: ptr.To(false)}, want: false},
		{name: "true", cm: &FalconClusterGuardCertManager{Enabled: ptr.To(true)}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cm.IsEnabled(); got != tt.want {
				t.Errorf("IsEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}
