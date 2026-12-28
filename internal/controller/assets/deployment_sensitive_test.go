package assets

import (
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

// The legacy Image Analyzer container must load the Secret holding the credentials split out of its ConfigMap, after the
// ConfigMap, under the name the controller syncs it as.
func TestImageAnalyzerDeployment_LoadsSensitiveSecret(t *testing.T) {
	fia := &falconv1alpha1.FalconImageAnalyzer{}
	fia.Spec.ImageAnalyzerConfig.IARAgentService.Port = 8443

	dep := ImageAnalyzerDeployment("test-fia", "test-ns", "test-component", "example.com/image:1", fia)

	envFrom := dep.Spec.Template.Spec.Containers[0].EnvFrom
	if len(envFrom) != 2 {
		t.Fatalf("envFrom = %+v, want the ConfigMap and the Secret", envFrom)
	}
	if envFrom[0].ConfigMapRef == nil || envFrom[0].ConfigMapRef.Name != "test-fia-config" {
		t.Errorf("envFrom[0] = %+v, want the ConfigMap test-fia-config", envFrom[0])
	}
	want := corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "test-fia-config-secret"}}
	if envFrom[1].SecretRef == nil || *envFrom[1].SecretRef != want {
		t.Errorf("envFrom[1] = %+v, want a required secretRef to test-fia-config-secret", envFrom[1])
	}
}
