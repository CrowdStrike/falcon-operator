package falcon_secret

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// Keys of the user's falconSecret Secret.
const (
	ClientIDKey          = "falcon-client-id"
	ClientSecretKey      = "falcon-client-secret"
	CIDKey               = "falcon-cid"
	ProvisioningTokenKey = "falcon-provisioning-token"
)

func GetFalconCredsFromSecret(secret *corev1.Secret) (clientId, clientSecret string) {
	if clientIdFromSecret, exists := secret.Data[ClientIDKey]; exists {
		clientId = strings.TrimSpace(string(clientIdFromSecret))
	}

	if clientSecretFromSecret, exists := secret.Data[ClientSecretKey]; exists {
		clientSecret = strings.TrimSpace(string(clientSecretFromSecret))
	}

	return clientId, clientSecret
}

func GetFalconCIDFromSecret(secret *corev1.Secret) (cid *string) {
	if cidFromSecret, exists := secret.Data[CIDKey]; exists {
		trimmedCID := strings.TrimSpace(string(cidFromSecret))
		if trimmedCID == "" {
			return nil
		}
		cid = &trimmedCID
	}

	return cid
}

func GetFalconProvisioningTokenFromSecret(secret *corev1.Secret) (provisioningToken string) {
	if provisioningTokenFromSecret, exists := secret.Data[ProvisioningTokenKey]; exists {
		provisioningToken = strings.TrimSpace(string(provisioningTokenFromSecret))
	}

	return provisioningToken
}
