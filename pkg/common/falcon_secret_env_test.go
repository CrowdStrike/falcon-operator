package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestFalconSecretEnv(t *testing.T) {
	got := FalconSecretEnv("AGENT_CLIENT_ID", "falcon-secret", "falcon-client-id", false)

	assert.Equal(t, "AGENT_CLIENT_ID", got.Name)
	require.NotNil(t, got.ValueFrom)
	ref := got.ValueFrom.SecretKeyRef
	require.NotNil(t, ref)
	assert.Equal(t, "falcon-secret", ref.Name)
	assert.Equal(t, "falcon-client-id", ref.Key)
	require.NotNil(t, ref.Optional)
	assert.False(t, *ref.Optional)
	assert.Empty(t, got.Value, "the value must come from the Secret, never be inlined")

	opt := FalconSecretEnv("FALCONCTL_OPT_PROVISIONING_TOKEN", "falcon-secret", "falcon-provisioning-token", true)
	assert.True(t, *opt.ValueFrom.SecretKeyRef.Optional)
}

func TestSyncEnvVars(t *testing.T) {
	names := []string{ProvisioningTokenEnvName, AgentClientIDEnvName, AgentClientSecretEnvName}
	tok := FalconSecretEnv(ProvisioningTokenEnvName, "s", "falcon-provisioning-token", true)
	other := corev1.EnvVar{Name: "HTTP_PROXY", Value: "p"}

	got, changed := SyncEnvVars([]corev1.EnvVar{other}, []corev1.EnvVar{tok}, names)
	assert.True(t, changed)
	assert.Equal(t, []corev1.EnvVar{other, tok}, got, "added, others untouched")

	got, changed = SyncEnvVars(got, []corev1.EnvVar{tok}, names)
	assert.False(t, changed, "already in sync")
	assert.Equal(t, []corev1.EnvVar{other, tok}, got)

	moved := FalconSecretEnv(ProvisioningTokenEnvName, "renamed", "falcon-provisioning-token", true)
	got, changed = SyncEnvVars(got, []corev1.EnvVar{moved}, names)
	assert.True(t, changed, "a renamed Secret is a change")
	assert.Equal(t, "renamed", got[1].ValueFrom.SecretKeyRef.Name)

	got, changed = SyncEnvVars(got, nil, names)
	assert.True(t, changed, "leaving falconSecret removes the managed variable")
	assert.Equal(t, []corev1.EnvVar{other}, got)
}
