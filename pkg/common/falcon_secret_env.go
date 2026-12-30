package common

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
)

// Keys of the user-supplied falconSecret Secret that the workloads read.
const (
	FalconSecretClientIDKey          = "falcon-client-id"
	FalconSecretClientSecretKey      = "falcon-client-secret"
	FalconSecretProvisioningTokenKey = "falcon-provisioning-token"
)

// Environment variables the workloads read from the falconSecret Secret.
const (
	ProvisioningTokenEnvName = "FALCONCTL_OPT_PROVISIONING_TOKEN"
	AgentClientIDEnvName     = "AGENT_CLIENT_ID"
	AgentClientSecretEnvName = "AGENT_CLIENT_SECRET"
)

// FalconSecretEnv returns an environment variable that reads key of the user's Secret secretName. The pod resolves the
// value itself, so the operator never copies it.
func FalconSecretEnv(envName, secretName, key string, optional bool) corev1.EnvVar {
	return corev1.EnvVar{
		Name: envName,
		ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
				Key:                  key,
				Optional:             &optional,
			},
		},
	}
}

// SyncEnvVars returns env with the variables named in managed replaced by desired, and reports whether that changed
// anything. Variables not in managed, such as proxy settings, are left as they are. The managed variables are kept
// after the others, in the order of desired.
func SyncEnvVars(env, desired []corev1.EnvVar, managed []string) ([]corev1.EnvVar, bool) {
	isManaged := make(map[string]bool, len(managed))
	for _, n := range managed {
		isManaged[n] = true
	}
	var current []corev1.EnvVar
	result := make([]corev1.EnvVar, 0, len(env)+len(desired))
	for _, e := range env {
		if isManaged[e.Name] {
			current = append(current, e)
			continue
		}
		result = append(result, e)
	}
	result = append(result, desired...)
	if len(current) == 0 && len(desired) == 0 {
		return env, false
	}
	if equality.Semantic.DeepEqual(current, desired) {
		return env, false
	}
	return result, true
}

// FalconSecretEnvNames are the variables the operator sets from the user's falconSecret Secret.
var FalconSecretEnvNames = []string{ProvisioningTokenEnvName, AgentClientIDEnvName, AgentClientSecretEnvName}

// FalconSecretEnvOf returns the variables of env named in FalconSecretEnvNames.
func FalconSecretEnvOf(env []corev1.EnvVar) []corev1.EnvVar {
	var out []corev1.EnvVar
	for _, e := range env {
		for _, n := range FalconSecretEnvNames {
			if e.Name == n {
				out = append(out, e)
			}
		}
	}
	return out
}
