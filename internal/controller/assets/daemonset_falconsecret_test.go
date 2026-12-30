package assets

import (
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

func sensorNode(autopilot bool, fs falconv1alpha1.FalconSecret) *falconv1alpha1.FalconNodeSensor {
	n := &falconv1alpha1.FalconNodeSensor{}
	n.Name = "test"
	n.Spec.InstallNamespace = "falcon-system"
	n.Spec.Node.Tolerations = &[]corev1.Toleration{}
	n.Spec.Node.GKE.Enabled = ptr.To(autopilot)
	n.Spec.FalconSecret = fs
	return n
}

func sensorContainer(t *testing.T, n *falconv1alpha1.FalconNodeSensor) corev1.Container {
	t.Helper()
	ds := Daemonset("test", "img:1", "sa", n)
	require.Len(t, ds.Spec.Template.Spec.Containers, 1)
	return ds.Spec.Template.Spec.Containers[0]
}

func TestDaemonset_InlineValuesUseOperatorOwnedSecret(t *testing.T) {
	c := sensorContainer(t, sensorNode(false, falconv1alpha1.FalconSecret{}))

	require.Len(t, c.EnvFrom, 2)
	assert.Equal(t, "test-config", c.EnvFrom[0].ConfigMapRef.Name)
	assert.Equal(t, "test-config-secret", c.EnvFrom[1].SecretRef.Name)
	assert.Len(t, c.Env, 1, "only POD_NODE_NAME")
}

// Catches: the operator-owned Secret still being loaded when the user's Secret is used, or the user's Secret being
// loaded whole on a cluster where only the provisioning token is needed.
func TestDaemonset_FalconSecretReadsProvisioningTokenFromUserSecret(t *testing.T) {
	c := sensorContainer(t, sensorNode(false, falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-system", SecretName: "my-creds"}))

	require.Len(t, c.EnvFrom, 1, "only the ConfigMap: no operator-owned Secret")
	assert.Equal(t, "test-config", c.EnvFrom[0].ConfigMapRef.Name)
	assert.Nil(t, c.EnvFrom[0].SecretRef)

	var token *corev1.EnvVar
	for i := range c.Env {
		if c.Env[i].Name == common.ProvisioningTokenEnvName {
			token = &c.Env[i]
		}
	}
	require.NotNil(t, token, "env = %+v", c.Env)
	ref := token.ValueFrom.SecretKeyRef
	assert.Equal(t, "my-creds", ref.Name)
	assert.Equal(t, "falcon-provisioning-token", ref.Key)
	assert.True(t, *ref.Optional, "a Secret without a token must still start the sensor")
	assert.Empty(t, token.Value)
}

// Catches: the Autopilot secretRef pointing at the operator-owned <cm>-secret, which the WorkloadAllowlist rejects.
func TestDaemonset_AutopilotLoadsUserSecretWhole(t *testing.T) {
	c := sensorContainer(t, sensorNode(true, falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-system", SecretName: "falcon-node-sensor-secret"}))

	require.Len(t, c.EnvFrom, 2)
	require.NotNil(t, c.EnvFrom[0].ConfigMapRef)
	assert.Equal(t, common.GKEAutoPilotConfigMapName, c.EnvFrom[0].ConfigMapRef.Name)
	require.NotNil(t, c.EnvFrom[1].SecretRef)
	assert.Equal(t, "falcon-node-sensor-secret", c.EnvFrom[1].SecretRef.Name)
	assert.Nil(t, c.EnvFrom[1].SecretRef.Optional, "the Helm chart's secretRef is required")
	require.Len(t, c.Env, 1, "no per-key env on Autopilot, as before: only POD_NODE_NAME")
	assert.Equal(t, "POD_NODE_NAME", c.Env[0].Name)
}

// Without falconSecret the Autopilot pod keeps the shape the allowlist accepted before the credentials moved.
func TestDaemonset_AutopilotWithoutFalconSecretKeepsConfigMapOnly(t *testing.T) {
	c := sensorContainer(t, sensorNode(true, falconv1alpha1.FalconSecret{}))

	require.Len(t, c.EnvFrom, 1)
	assert.Equal(t, common.GKEAutoPilotConfigMapName, c.EnvFrom[0].ConfigMapRef.Name)
}
