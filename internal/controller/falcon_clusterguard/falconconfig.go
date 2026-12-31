package controllers

import (
	"context"
	"errors"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	falcon_api "github.com/crowdstrike/falcon-operator/pkg/falcon_api"
	"github.com/crowdstrike/falcon-operator/pkg/falcon_secret"
	"github.com/crowdstrike/gofalcon/falcon"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

// credentials are the values read from the falconSecret, or from the spec when falconSecret is disabled.
type credentials struct {
	ClientID          string
	ClientSecret      string
	CID               *string
	ProvisioningToken string
}

// loadCredentials reads the falconSecret, or the inline spec values when it is disabled.
func (r *FalconClusterGuardReconciler) loadCredentials(ctx context.Context, spec *falconv1alpha1.FalconClusterGuardSpec) (credentials, error) {
	if !spec.FalconSecret.Enabled {
		creds := credentials{ProvisioningToken: spec.Falcon.PToken}
		if spec.FalconAPI != nil {
			creds.ClientID, creds.ClientSecret = spec.FalconAPI.ClientId, spec.FalconAPI.ClientSecret
		}
		return creds, nil
	}
	secret := &corev1.Secret{}
	name := types.NamespacedName{Name: spec.FalconSecret.SecretName, Namespace: spec.FalconSecret.Namespace}
	if err := common.GetNamespacedObject(ctx, r.Client, r.Reader, name, secret); err != nil {
		return credentials{}, err
	}
	clientID, clientSecret := falcon_secret.GetFalconCredsFromSecret(secret)
	return credentials{
		ClientID:          clientID,
		ClientSecret:      clientSecret,
		CID:               falcon_secret.GetFalconCIDFromSecret(secret),
		ProvisioningToken: falcon_secret.GetFalconProvisioningTokenFromSecret(secret),
	}, nil
}

// sensorConfig returns the sensor settings the components read: the spec's, with the provisioning token and CID from
// the credentials. A CID in the FalconSecret wins over falcon.cid.
func (c credentials) sensorConfig(spec falconv1alpha1.FalconClusterGuardFalconSensor) falconv1alpha1.FalconSensor {
	sensor := falconv1alpha1.FalconSensor(spec)
	sensor.PToken = c.ProvisioningToken
	if c.CID != nil {
		sensor.CID = c.CID
	}
	return sensor
}

// componentFalconAPI returns the Falcon API settings the components read: the spec's, with the client ID and secret
// and CID from the credentials, or nil when there is nothing to configure. A CID in the FalconSecret wins over
// falcon_api.cid.
func (c credentials) componentFalconAPI(spec *falconv1alpha1.FalconClusterGuardFalconAPI) *falconv1alpha1.FalconAPI {
	if spec == nil && c == (credentials{}) {
		return nil
	}
	api := &falconv1alpha1.FalconAPI{}
	if spec != nil {
		api = (*falconv1alpha1.FalconAPI)(spec.DeepCopy())
	}
	api.ClientId, api.ClientSecret = c.ClientID, c.ClientSecret
	if c.CID != nil {
		api.CID = ptr.To(*c.CID)
	}
	return api
}

// resolveCID returns the CID from the FalconSecret, falcon.cid or falcon_api.cid in that order, and otherwise looks
// it up with the Falcon API.
func resolveCID(ctx context.Context, spec *falconv1alpha1.FalconClusterGuardSpec, creds credentials, apiConfig *falcon.ApiConfig) (string, error) {
	switch {
	case creds.CID != nil:
		return *creds.CID, nil
	case spec.Falcon.CID != nil:
		return *spec.Falcon.CID, nil
	case spec.FalconAPI != nil && spec.FalconAPI.CID != nil:
		return *spec.FalconAPI.CID, nil
	case apiConfig == nil:
		return "", errors.New("cannot resolve CID: set falcon.cid, or enable falconSecret with Falcon API credentials to look it up")
	}
	return falcon_api.FalconCID(ctx, nil, apiConfig)
}
