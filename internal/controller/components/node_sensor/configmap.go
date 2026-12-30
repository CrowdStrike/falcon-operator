package node_sensor

import (
	"context"
	"reflect"

	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
)

// configMap builds the ConfigMap for the node sensor. The sensitive keys are left out; see sensitiveData.
// The name is a fixed cluster-wide constant — see rbac.go serviceAccount() for rationale.
func (n *NodeSensor) configMap() *corev1.ConfigMap {
	data := n.sensorEnv()
	pkgcommon.SplitSensitiveEnv(data)

	cm := assets.SensorConfigMap(pkgcommon.ClusterGuardNodeSensorConfigMapName, n.cfg.InstallNamespace, pkgcommon.ClusterGuardComponentName, data)
	n.withAppLabels(cm.Labels, pkgcommon.ClusterGuardNodeSensorAppName)
	return cm
}

// sensitiveData returns the sensitive keys of the node sensor configuration, which are kept in a Secret.
func (n *NodeSensor) sensitiveData() map[string][]byte {
	return pkgcommon.SplitSensitiveEnv(n.sensorEnv())
}

// sensorEnv returns the full node sensor environment, including the sensitive keys.
func (n *NodeSensor) sensorEnv() map[string]string {
	// Start with sensor environment variables from the Falcon sensor config
	data := pkgcommon.MakeSensorEnvMap(n.cfg.Falcon)

	// Default FALCONCTL_OPT_TRACE to info if not explicitly configured
	if _, set := data["FALCONCTL_OPT_TRACE"]; !set {
		data["FALCONCTL_OPT_TRACE"] = "info"
	}

	// Add node sensor-specific configuration
	data["FALCON_MODE"] = "daemonset"
	data["__CS_ENABLE_K8S_METADATA_SERVICE"] = "true"

	if n.cfg.ClusterName != nil {
		data["FALCON_CLUSTER_NAME"] = *n.cfg.ClusterName
	}

	// CID can be overridden by the controller
	if n.cfg.Cid != "" {
		data["FALCONCTL_OPT_CID"] = n.cfg.Cid
	}
	return data
}

// syncConfigMap creates or updates a ConfigMap when its Data has drifted.
func (n *NodeSensor) syncConfigMap(ctx context.Context, cm *corev1.ConfigMap, logLabel string) error {
	existing := &corev1.ConfigMap{}
	found, err := k8sutils.GetOrCreate(ctx, n.r, n.cfg.Request, n.cfg.Owner, n.cfg.Status, cm, existing,
		types.NamespacedName{Name: cm.Name, Namespace: cm.Namespace},
		"Failed to get "+logLabel+" ConfigMap")
	if !found || err != nil {
		return err
	}
	if !reflect.DeepEqual(cm.Data, existing.Data) {
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			if err := pkgcommon.GetNamespacedObject(ctx, n.r, n.r.GetK8sReader(),
				types.NamespacedName{Name: cm.Name, Namespace: cm.Namespace}, existing); err != nil {
				return err
			}
			for k, v := range cm.Data {
				if existing.Data[k] != v {
					n.r.GetLog().V(1).Info("Updating "+logLabel+" ConfigMap: value changed", "key", k, "old", existing.Data[k], "new", v)
				}
			}
			existing.Data = cm.Data
			existing.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ConfigMap"))
			return k8sutils.Update(n.r, ctx, n.cfg.Request, n.r.GetLog(), n.cfg.Owner, n.cfg.Status, existing)
		})
		return err
	}
	return nil
}

func (n *NodeSensor) reconcileConfigMap(ctx context.Context) error {
	cm := n.configMap()
	return n.syncConfigMap(ctx, cm, "FalconClusterGuard sensor")
}

// secretName returns the name of the operator-owned Secret holding the sensitive keys split from the ConfigMap. On GKE
// Autopilot the WorkloadAllowlist lists the sensor container's envFrom by name, so it is the name the allowlist expects
// there.
func (n *NodeSensor) secretName() string {
	if n.autopilot() {
		return pkgcommon.ClusterGuardGKEAutoPilotSecretName
	}
	return pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardNodeSensorConfigMapName)
}

// autopilot reports whether the node sensor runs on GKE Autopilot.
func (n *NodeSensor) autopilot() bool {
	return n.cfg.NodeSensor.GKE.Enabled != nil && *n.cfg.NodeSensor.GKE.Enabled
}

// reconcileSensitiveSecret syncs the Secret holding the sensitive keys and records its resourceVersion, which the
// DaemonSet's config checksum includes so a credential change rolls the pods.
func (n *NodeSensor) reconcileSensitiveSecret(ctx context.Context) error {
	version, err := k8sutils.SyncSecret(ctx, n.r, n.r.GetK8sReader(), n.r.GetScheme(), n.cfg.Owner,
		n.secretName(), n.cfg.InstallNamespace, pkgcommon.ClusterGuardComponentName, n.sensitiveData())
	if err != nil {
		return err
	}
	n.sensitiveVersion = version
	return nil
}

// configChecksum hashes the ConfigMap data and the sensitive Secret's resourceVersion, never the sensitive data itself.
func (n *NodeSensor) configChecksum() string {
	cm := n.configMap()
	cm.Data[n.secretName()+"/resourceVersion"] = n.sensitiveVersion
	return pkgcommon.ConfigMapChecksum(cm)
}
