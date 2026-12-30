package clusterguard_controller

import (
	"context"
	"reflect"
	"strconv"

	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
)

// The clusterguard controller process itself creates and manages the following ConfigMaps at runtime:
//   - falcon-kac-aid   – stores the sensor AID (agent ID) after registration
//   - falcon-kac-meta  – stores cluster metadata (e.g. ClusterName discovered by the sensor)
//   - falcon-kac-pol   – stores policy data pulled from the Falcon platform
//   - falcon-kac-state – stores internal sensor state
//
// These are not managed by the operator; do not attempt to reconcile or delete them.

// configMap builds the ConfigMap for the clusterguard controller. The sensitive keys are left out; see sensitiveData.
func (a *ClusterGuardController) configMap() *corev1.ConfigMap {
	data := a.controllerEnv()
	pkgcommon.SplitSensitiveEnv(data)

	cm := assets.SensorConfigMap(pkgcommon.ClusterGuardControllerConfigMapName, a.cfg.InstallNamespace, pkgcommon.ClusterGuardControllerComponentName, data)
	a.withAppLabels(cm.Labels)
	return cm
}

// sensitiveData returns the sensitive keys of the controller configuration, which are kept in a Secret.
func (a *ClusterGuardController) sensitiveData() map[string][]byte {
	return pkgcommon.SplitSensitiveEnv(a.controllerEnv())
}

// controllerEnv returns the full controller environment, including the sensitive keys.
func (a *ClusterGuardController) controllerEnv() map[string]string {
	cfg := a.cfg.ClusterGuardControllerConfig

	// Start with sensor environment variables from the Falcon sensor config
	data := pkgcommon.MakeSensorEnvMap(a.cfg.Falcon)

	// Default FALCONCTL_OPT_TRACE to warn if not explicitly configured
	if _, set := data["FALCONCTL_OPT_TRACE"]; !set {
		data["FALCONCTL_OPT_TRACE"] = "warn"
	}

	// Add admission-specific configuration
	data["FALCON_MODE"] = "fcg_controller"
	data["__CS_ADMISSION_CONTROL_ENABLED"] = strconv.FormatBool(cfg.GetAdmissionControlEnabled())
	data["__CS_WATCH_EVENTS_ENABLED"] = strconv.FormatBool(cfg.GetWatcherEnabled())
	data["__CS_VISIBILITY_CONFIGMAPS_ENABLED"] = strconv.FormatBool(cfg.GetConfigMapWatcherEnabled())
	data["__CS_SNAPSHOTS_ENABLED"] = strconv.FormatBool(cfg.GetSnapshotsEnabled())
	data["__CS_SNAPSHOT_INTERVAL"] = cfg.GetSnapshotsInterval().String()
	data["__CS_GRPC_API_ENABLED"] = "true"
	// IAR managed by FalconClusterGuard always runs in InstallNamespace. Set it regardless of
	// imageAnalyzer.enabled so toggling IAR does not change the ConfigMap and roll the Deployment.
	data["__CS_IAR_NAMESPACE"] = a.cfg.InstallNamespace
	if cfg.TLSVersionMinimum != nil {
		data["__CS_TLS_PROTOCOL_MIN"] = *cfg.TLSVersionMinimum
	}
	data["FALCONCTL_OPT_CID"] = a.cfg.Cid
	return data
}

// configChecksumAnnotation on the Deployment pod template records the operator-managed config the pods last rolled
// out with.
const configChecksumAnnotation = "checksum/config"

// configChecksum hashes the desired data of both operator-managed ConfigMaps and the sensitive Secret's resourceVersion,
// so a cluster name or credential change also rolls the pods. It never hashes the sensitive data itself.
func (a *ClusterGuardController) configChecksum() string {
	data := a.configMap().Data
	if a.cfg.ClusterName != nil {
		data[pkgcommon.FalconAdmissionClusterNameConfigMapName+"/ClusterName"] = *a.cfg.ClusterName
	}
	if a.cfg.UsesFalconSecret() {
		// The pods read the user's Secret, so its version is what rolls them.
		data[a.cfg.FalconSecret.SecretName+"/resourceVersion"] = a.cfg.FalconSecretVersion
	} else {
		data[pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardControllerConfigMapName)+"/resourceVersion"] = a.sensitiveVersion
	}
	return pkgcommon.ConfigMapChecksum(&corev1.ConfigMap{Data: data})
}

// syncConfigMap creates or updates a ConfigMap when its Data has drifted.
func (a *ClusterGuardController) syncConfigMap(ctx context.Context, cm *corev1.ConfigMap, logLabel string) error {
	existing := &corev1.ConfigMap{}
	found, err := k8sutils.GetOrCreate(ctx, a.r, a.cfg.Request, a.cfg.Owner, a.cfg.Status, cm, existing,
		types.NamespacedName{Name: cm.Name, Namespace: cm.Namespace},
		"Failed to get "+logLabel+" ConfigMap")
	if !found || err != nil {
		return err
	}
	if !reflect.DeepEqual(cm.Data, existing.Data) {
		return retry.RetryOnConflict(retry.DefaultRetry, func() error {
			if err := pkgcommon.GetNamespacedObject(ctx, a.r, a.r.GetK8sReader(),
				types.NamespacedName{Name: cm.Name, Namespace: cm.Namespace}, existing); err != nil {
				return err
			}
			for k, v := range cm.Data {
				if existing.Data[k] != v {
					a.r.GetLog().V(1).Info("Updating "+logLabel+" ConfigMap: value changed", "key", k, "old", existing.Data[k], "new", v)
				}
			}
			existing.Data = cm.Data
			existing.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ConfigMap"))
			return k8sutils.Update(a.r, ctx, a.cfg.Request, a.r.GetLog(), a.cfg.Owner, a.cfg.Status, existing)
		})
	}
	return nil
}

// reconcileConfigMap reconciles the clusterguard controller ConfigMap.
func (a *ClusterGuardController) reconcileConfigMap(ctx context.Context) error {
	cm := a.configMap()
	return a.syncConfigMap(ctx, cm, "FalconClusterGuard")
}

// reconcileSensitiveSecret syncs the Secret holding the sensitive keys and records its resourceVersion, which the
// Deployment's config checksum includes so a credential change rolls the pods.
func (a *ClusterGuardController) reconcileSensitiveSecret(ctx context.Context) error {
	version, err := k8sutils.SyncSensitiveSecret(ctx, a.r, a.r.GetK8sReader(), a.r.GetScheme(), a.cfg.Owner,
		pkgcommon.ClusterGuardControllerConfigMapName, a.cfg.InstallNamespace, pkgcommon.ClusterGuardControllerComponentName, a.sensitiveData())
	if err != nil {
		return err
	}
	a.sensitiveVersion = version
	return nil
}

// clusterNameConfigMap builds the cluster name ConfigMap.
func (a *ClusterGuardController) clusterNameConfigMap() *corev1.ConfigMap {
	cm := assets.SensorConfigMap(
		pkgcommon.FalconAdmissionClusterNameConfigMapName,
		a.cfg.InstallNamespace,
		pkgcommon.ClusterGuardControllerComponentName,
		map[string]string{"ClusterName": *a.cfg.ClusterName},
	)
	a.withAppLabels(cm.Labels)
	return cm
}

// reconcileClusterNameConfigMap creates or updates the cluster name ConfigMap when
// ClusterName is set, or removes the ClusterName key when it is unset.
func (a *ClusterGuardController) reconcileClusterNameConfigMap(ctx context.Context) error {
	if a.cfg.ClusterName == nil {
		return a.removeClusterNameConfigMapKey(ctx)
	}
	return a.syncConfigMap(ctx, a.clusterNameConfigMap(), "FalconClusterGuard ClusterName")
}

// removeClusterNameConfigMapKey deletes the ClusterName key from the cluster name
// ConfigMap if it exists.
func (a *ClusterGuardController) removeClusterNameConfigMapKey(ctx context.Context) error {
	existing := &corev1.ConfigMap{}
	err := pkgcommon.GetNamespacedObject(ctx, a.r, a.r.GetK8sReader(),
		types.NamespacedName{
			Name:      pkgcommon.FalconAdmissionClusterNameConfigMapName,
			Namespace: a.cfg.InstallNamespace,
		}, existing)
	if err != nil {
		return nil
	}
	if _, exists := existing.Data["ClusterName"]; !exists {
		return nil
	}
	delete(existing.Data, "ClusterName")
	existing.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ConfigMap"))
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		return k8sutils.Update(a.r, ctx, a.cfg.Request, a.r.GetLog(), a.cfg.Owner, a.cfg.Status, existing)
	})
}
