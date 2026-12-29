package falcon

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/falcon_api"
	"github.com/crowdstrike/gofalcon/falcon"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	types "k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
)

const (
	isKubernetes            = "true"
	agentRunmode            = "watcher"
	agentMaxConsumerThreads = "1"
)

// sensitiveVersionAnnotation records the resourceVersion of the sensitive Secret on the pod template, so a credential
// change rolls the pods. Never the credentials themselves, which anyone who can read the Deployment could see.
const sensitiveVersionAnnotation = "falcon.sensitive.version"

// reconcileConfigMap syncs the sensitive Secret, then the ConfigMap, and reports whether an existing ConfigMap changed.
// The Secret goes first so that a pod started from the old template, which does not load it yet, still finds the
// credentials in the ConfigMap. It also returns the resourceVersion of the Secret.
func (r *FalconImageAnalyzerReconciler) reconcileConfigMap(ctx context.Context, req ctrl.Request, log logr.Logger, falconImageAnalyzer *falconv1alpha1.FalconImageAnalyzer) (bool, string, error) {
	name := falconImageAnalyzer.Name + "-config"
	cm, sensitive, err := r.newConfigMap(ctx, name, falconImageAnalyzer)
	if err != nil {
		return false, "", err
	}

	sensitiveVersion, err := r.reconcileSensitiveSecret(ctx, falconImageAnalyzer, sensitive)
	if err != nil {
		return false, "", err
	}

	updated, err := r.applyConfigMap(ctx, req, log, falconImageAnalyzer, cm)
	return updated, sensitiveVersion, err
}

// applyConfigMap creates the ConfigMap, or updates it when its Data has drifted, and reports whether it did the latter.
func (r *FalconImageAnalyzerReconciler) applyConfigMap(ctx context.Context, req ctrl.Request, log logr.Logger, falconImageAnalyzer *falconv1alpha1.FalconImageAnalyzer, cm *corev1.ConfigMap) (bool, error) {
	existingCM := &corev1.ConfigMap{}
	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: cm.Name, Namespace: falconImageAnalyzer.Spec.InstallNamespace}, existingCM)
	if err != nil && apierrors.IsNotFound(err) {
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconImageAnalyzer, &falconImageAnalyzer.Status, cm)
		if err != nil {
			return false, err
		}

		return false, nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconImageAnalyzer ConfigMap")
		return false, err
	}

	if !reflect.DeepEqual(cm.Data, existingCM.Data) {
		existingCM.Data = cm.Data
		if err := k8sutils.Update(r.Client, ctx, req, log, falconImageAnalyzer, &falconImageAnalyzer.Status, existingCM); err != nil {
			return false, err
		}
		return true, nil
	}

	return false, nil

}

// reconcileSensitiveSecret syncs the Secret holding the sensitive keys of the configuration and returns its
// resourceVersion, which the Deployment records on its pod template so that a credential change rolls the pods.
func (r *FalconImageAnalyzerReconciler) reconcileSensitiveSecret(ctx context.Context, falconImageAnalyzer *falconv1alpha1.FalconImageAnalyzer, sensitive map[string][]byte) (string, error) {
	return k8sutils.SyncSensitiveSecret(ctx, r.Client, r.Reader, r.Scheme, falconImageAnalyzer,
		falconImageAnalyzer.Name+"-config", falconImageAnalyzer.Spec.InstallNamespace, common.FalconImageAnalyzer, sensitive)
}

// newConfigMap builds the ConfigMap together with the sensitive keys of its configuration. They are kept out of the
// ConfigMap so that anyone who can read ConfigMaps cannot read them.
func (r *FalconImageAnalyzerReconciler) newConfigMap(ctx context.Context, name string, falconImageAnalyzer *falconv1alpha1.FalconImageAnalyzer) (*corev1.ConfigMap, map[string][]byte, error) {
	var err error
	data := map[string]string{}
	cid := ""

	// AGENT_HELM_VERSION must be set to >= 1.1.17 for latest IAR features
	data["AGENT_HELM_VERSION"] = "1.1.17"

	if fa := falconImageAnalyzer.Spec.FalconAPI; fa != nil {
		cid, err = falcon_api.FalconCID(ctx, fa.CID, fa.ApiConfig())
		if err != nil {
			return &corev1.ConfigMap{}, nil, err
		}

		if fa.ClientId != "" {
			data["AGENT_CLIENT_ID"] = fa.ClientId
		}

		if fa.ClientSecret != "" {
			data["AGENT_CLIENT_SECRET"] = fa.ClientSecret
		}

		// cloud region is required
		data["AGENT_REGION"] = falcon.Cloud(fa.CloudRegion).String()
	}

	if falconImageAnalyzer.Spec.ImageAnalyzerConfig.ClusterName != "" {
		data["AGENT_CLUSTER_NAME"] = falconImageAnalyzer.Spec.ImageAnalyzerConfig.ClusterName
	}

	if len(falconImageAnalyzer.Spec.ImageAnalyzerConfig.RegistryConfig.Credentials) > 0 {
		for _, v := range falconImageAnalyzer.Spec.ImageAnalyzerConfig.RegistryConfig.Credentials {
			data["AGENT_REGISTRY_CREDENTIALS"] = fmt.Sprintf("%s:%s", v.Namespace, v.SecretName)
		}
	}

	if len(falconImageAnalyzer.Spec.ImageAnalyzerConfig.Exclusions.Namespaces) > 0 {
		data["AGENT_NAMESPACE_EXCLUSIONS"] = strings.Join(falconImageAnalyzer.Spec.ImageAnalyzerConfig.Exclusions.Namespaces, ",")
	}

	if len(falconImageAnalyzer.Spec.ImageAnalyzerConfig.Exclusions.Registries) > 0 {
		data["AGENT_REGISTRY_EXCLUSIONS"] = strings.Join(falconImageAnalyzer.Spec.ImageAnalyzerConfig.Exclusions.Registries, ",")
	}

	if len(falconImageAnalyzer.Spec.ImageAnalyzerConfig.Exclusions.ImageNames) > 0 {
		data["AGENT_IMAGE_EXCLUSIONS"] = strings.Join(falconImageAnalyzer.Spec.ImageAnalyzerConfig.Exclusions.ImageNames, ",")
	}

	data["AGENT_DEBUG"] = strconv.FormatBool(falconImageAnalyzer.Spec.ImageAnalyzerConfig.EnableDebug)

	data["LOG_VERBOSITY"] = falconImageAnalyzer.Spec.ImageAnalyzerConfig.LogVerbosity

	// Registry auto-discovery configuration
	data["SECRETS_AUTODISCOVER_ENABLED"] = strconv.FormatBool(falconImageAnalyzer.Spec.ImageAnalyzerConfig.RegistryConfig.AutoDiscoverCredentials)

	data["IAR_AGENT_SERVICE_PORT"] = strconv.Itoa(int(falconImageAnalyzer.Spec.ImageAnalyzerConfig.IARAgentService.Port))

	if falconImageAnalyzer.Spec.ImageAnalyzerConfig.KAC.Namespace != "" {
		data["__CS_KAC_NAMESPACE"] = falconImageAnalyzer.Spec.ImageAnalyzerConfig.KAC.Namespace
	}

	data["IS_KUBERNETES"] = isKubernetes
	data["AGENT_CID"] = cid
	data["AGENT_RUNMODE"] = agentRunmode
	data["AGENT_MAX_CONSUMER_THREADS"] = agentMaxConsumerThreads
	data["AGENT_TEMP_MOUNT_SIZE"] = "20Gi"
	if falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeSizeLimit != "" {
		data["AGENT_TEMP_MOUNT_SIZE"] = falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeSizeLimit
	}

	sensitive := common.SplitSensitiveEnv(data)

	return assets.SensorConfigMap(name, falconImageAnalyzer.Spec.InstallNamespace, common.FalconImageAnalyzer, data), sensitive, nil
}
