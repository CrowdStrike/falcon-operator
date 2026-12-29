package v1alpha1

import (
	"reflect"
	"testing"

	"k8s.io/utils/ptr"
)

func TestFalconClusterGuardFalconOverrides_ApplyTo(t *testing.T) {
	base := FalconSensor{
		CID:     ptr.To("11111111111111111111111111111111-11"),
		APD:     ptr.To(false),
		APH:     "proxy.example.com",
		APP:     ptr.To(8080),
		Billing: "default",
		PToken:  "abcd1234",
		Tags:    []string{"top"},
		Trace:   "none",
	}

	tests := []struct {
		name      string
		base      FalconSensor
		overrides FalconClusterGuardFalconOverrides
		want      FalconSensor
	}{
		{
			name:      "unset overrides keep every top-level value",
			base:      base,
			overrides: FalconClusterGuardFalconOverrides{},
			want:      base,
		},
		{
			// The provisioning token comes from the FalconSecret, so an override can never replace it.
			name: "every field can be overridden except cid and the provisioning token",
			base: base,
			overrides: FalconClusterGuardFalconOverrides{
				APD: ptr.To(true), APH: "other.example.com", APP: ptr.To(3128), Billing: "metered",
				Tags: []string{"a", "b"}, Trace: "warn",
			},
			want: FalconSensor{
				CID: base.CID, APD: ptr.To(true), APH: "other.example.com", APP: ptr.To(3128), Billing: "metered",
				PToken: "abcd1234", Tags: []string{"a", "b"}, Trace: "warn",
			},
		},
		{
			name:      "apd false overrides a top-level true",
			base:      FalconSensor{APD: ptr.To(true)},
			overrides: FalconClusterGuardFalconOverrides{APD: ptr.To(false)},
			want:      FalconSensor{APD: ptr.To(false)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.overrides.ApplyTo(tt.base); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ApplyTo() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
