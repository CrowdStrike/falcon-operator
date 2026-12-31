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
)

// credentials are the values the components authenticate with. They live only in this value for the length of a
// reconcile and are never written back to the resource.
type credentials struct {
	ClientID          string
	ClientSecret      string
	CID               *string
	ProvisioningToken string
}

// loadCredentials reads the FalconSecret named by spec. When it is not enabled, the values set inline in spec are used,
// which is kept for backward compatibility only.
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

// apiConfig returns the gofalcon configuration for the Falcon API, or nil without a client ID and secret.
func (c credentials) apiConfig(api *falconv1alpha1.FalconClusterGuardFalconAPI) *falcon.ApiConfig {
	if c.ClientID == "" || c.ClientSecret == "" {
		return nil
	}
	return c.componentFalconAPI(api).ApiConfig()
}

// sensorConfig returns the sensor settings the components read: the spec's, with the provisioning token and CID from
// the credentials. A CID in the FalconSecret wins over falcon.cid.
func (c credentials) sensorConfig(spec falconv1alpha1.FalconClusterGuardFalconSensor) falconv1alpha1.FalconSensor {
	sensor := falconv1alpha1.FalconSensor{
		CID:     spec.CID,
		APD:     spec.APD,
		APH:     spec.APH,
		APP:     spec.APP,
		Billing: spec.Billing,
		PToken:  c.ProvisioningToken,
		Tags:    spec.Tags,
		Trace:   spec.Trace,
	}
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
	api := &falconv1alpha1.FalconAPI{ClientId: c.ClientID, ClientSecret: c.ClientSecret}
	if spec != nil {
		api.CloudRegion = spec.CloudRegion
		api.HostOverride = spec.HostOverride
		if spec.CID != nil {
			cid := *spec.CID
			api.CID = &cid
		}
	}
	if c.CID != nil {
		cid := *c.CID
		api.CID = &cid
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
