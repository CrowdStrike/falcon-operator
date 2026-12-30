package assets

import (
	"github.com/go-logr/logr"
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

func envNamed(c corev1.Container, name string) *corev1.EnvVar {
	for i := range c.Env {
		if c.Env[i].Name == name {
			return &c.Env[i]
		}
	}
	return nil
}

func assertKeyRef(t *testing.T, c corev1.Container, env, secret, key string, optional bool) {
	t.Helper()
	e := envNamed(c, env)
	if e == nil || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
		t.Fatalf("container %s: env %s = %+v, want a secretKeyRef", c.Name, env, e)
	}
	ref := e.ValueFrom.SecretKeyRef
	if ref.Name != secret || ref.Key != key || ref.Optional == nil || *ref.Optional != optional || e.Value != "" {
		t.Errorf("container %s: env %s = %+v, want secret %s key %s optional=%v", c.Name, env, e, secret, key, optional)
	}
}

func assertNoSecretRef(t *testing.T, c corev1.Container) {
	t.Helper()
	for _, e := range c.EnvFrom {
		if e.SecretRef != nil {
			t.Errorf("container %s: envFrom %+v has a secretRef; the operator-owned Secret must not be loaded", c.Name, c.EnvFrom)
		}
	}
}

var userFalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: "test-ns", SecretName: "user-creds"}

// Catches: the image analyzer still loading <name>-config-secret, or reading the credentials from a different key.
func TestImageAnalyzerDeployment_FalconSecretReadsCredentialsFromUserSecret(t *testing.T) {
	fia := &falconv1alpha1.FalconImageAnalyzer{}
	fia.Spec.ImageAnalyzerConfig.IARAgentService.Port = 8443
	fia.Spec.FalconSecret = userFalconSecret

	c := ImageAnalyzerDeployment("test-fia", "test-ns", "test-component", "example.com/image:1", fia).Spec.Template.Spec.Containers[0]

	assertNoSecretRef(t, c)
	assertKeyRef(t, c, "AGENT_CLIENT_ID", "user-creds", "falcon-client-id", false)
	assertKeyRef(t, c, "AGENT_CLIENT_SECRET", "user-creds", "falcon-client-secret", false)
}

func TestImageAnalyzerDeploymentFromConfig_FalconSecretReadsCredentialsFromUserSecret(t *testing.T) {
	dep, err := ImageAnalyzerDeploymentFromConfig("iar", "test-ns", "comp", "img:1", corev1.PullIfNotPresent, nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{}, userFalconSecret)
	if err != nil {
		t.Fatal(err)
	}
	c := dep.Spec.Template.Spec.Containers[0]
	assertNoSecretRef(t, c)
	assertKeyRef(t, c, "AGENT_CLIENT_ID", "user-creds", "falcon-client-id", false)
	assertKeyRef(t, c, "AGENT_CLIENT_SECRET", "user-creds", "falcon-client-secret", false)

	dep, _ = ImageAnalyzerDeploymentFromConfig("iar", "test-ns", "comp", "img:1", corev1.PullIfNotPresent, nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{}, falconv1alpha1.FalconSecret{})
	if !loadsOwned(dep.Spec.Template.Spec.Containers[0], "cm-secret") {
		t.Errorf("without falconSecret the owned Secret is loaded: %+v", dep.Spec.Template.Spec.Containers[0].EnvFrom)
	}
}

func loadsOwned(c corev1.Container, name string) bool {
	for _, e := range c.EnvFrom {
		if e.SecretRef != nil && e.SecretRef.Name == name {
			return true
		}
	}
	return false
}

func TestSideCarDeployment_FalconSecretReadsProvisioningTokenFromUserSecret(t *testing.T) {
	port := int32(4433)
	fc := &falconv1alpha1.FalconContainer{}
	fc.Spec.Injector.ListenPort = &port
	fc.Spec.FalconSecret = userFalconSecret

	c := SideCarDeployment("injector", "test-ns", "comp", "img:1", fc).Spec.Template.Spec.Containers[0]

	assertNoSecretRef(t, c)
	assertKeyRef(t, c, "FALCONCTL_OPT_PROVISIONING_TOKEN", "user-creds", "falcon-provisioning-token", true)

	fc.Spec.FalconSecret = falconv1alpha1.FalconSecret{}
	c = SideCarDeployment("injector", "test-ns", "comp", "img:1", fc).Spec.Template.Spec.Containers[0]
	if !loadsOwned(c, "falcon-sidecar-injector-config-secret") {
		t.Errorf("without falconSecret the owned Secret is loaded: %+v", c.EnvFrom)
	}
	if envNamed(c, "FALCONCTL_OPT_PROVISIONING_TOKEN") != nil {
		t.Error("without falconSecret the token is not read from env")
	}
}

func TestAdmissionDeployment_FalconSecretReadsProvisioningTokenInEveryContainer(t *testing.T) {
	port := int32(4443)
	fa := &falconv1alpha1.FalconAdmission{}
	fa.Spec.AdmissionConfig.ContainerPort = &port
	fa.Spec.FalconSecret = userFalconSecret

	dep := AdmissionDeployment("kac", "test-ns", "comp", "img:1", fa, logr.Discard())

	if len(dep.Spec.Template.Spec.Containers) < 2 {
		t.Fatalf("containers = %d", len(dep.Spec.Template.Spec.Containers))
	}
	for _, c := range dep.Spec.Template.Spec.Containers {
		assertNoSecretRef(t, c)
		assertKeyRef(t, c, "FALCONCTL_OPT_PROVISIONING_TOKEN", "user-creds", "falcon-provisioning-token", true)
	}
}
