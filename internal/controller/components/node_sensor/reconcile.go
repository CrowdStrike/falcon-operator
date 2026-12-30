package node_sensor

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Config struct {
	components.BaseConfig
	FalconAPI  *falconv1alpha1.FalconAPI
	NodeSensor falconv1alpha1.FalconClusterGuardNodeSpec
	// ClusterGuardControllerEnabled mounts the Cluster Guard Controller API mTLS secrets into the sensor pods.
	ClusterGuardControllerEnabled bool
}

// withAppLabels adds the node sensor app.kubernetes.io labels to l.
func (n *NodeSensor) withAppLabels(l map[string]string, appName string) map[string]string {
	maps.Copy(l, pkgcommon.AppLabels(appName, n.cfg.Request.Name, pkgcommon.FalconKernelSensor))
	return l
}

type NodeSensor struct {
	r   k8sutils.Reconciler
	cfg Config
	// sensitiveVersion is the resourceVersion of the sensitive Secret, set by reconcileSensitiveSecret.
	sensitiveVersion string
}

func New(r k8sutils.Reconciler, cfg Config) *NodeSensor {
	return &NodeSensor{r: r, cfg: cfg}
}

// Reconcile runs all node sensor reconciliation steps in order.
// The FalconFinalizer is managed by the FalconClusterGuard controller, which calls Cleanup on CR deletion.
func (n *NodeSensor) Reconcile(ctx context.Context) (ctrl.Result, error) {
	if err := n.reconcileServiceAccount(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := n.reconcilePriorityClass(ctx); err != nil {
		return ctrl.Result{}, err
	}
	// The Secret must exist before the ConfigMap loses the sensitive keys, so a pod started from the old template
	// still finds the credentials in one of them.
	if n.cfg.UsesFalconSecret() {
		// The user's Secret replaces the operator-owned one an earlier version created.
		if err := k8sutils.DeleteControlledSecret(ctx, n.r, n.r.GetK8sReader(), n.cfg.Owner,
			pkgcommon.ClusterGuardNodeSensorConfigMapName, n.cfg.InstallNamespace); err != nil {
			return ctrl.Result{}, err
		}
	} else if err := n.reconcileSensitiveSecret(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := n.reconcileConfigMap(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := n.reconcileClusterRoleBinding(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := n.reconcileProxyService(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := n.reconcileDaemonSet(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := n.reconcileCleanupServiceAccount(ctx); err != nil {
		return ctrl.Result{}, err
	}

	// A DaemonSet that is not ready yet is reported through the condition rather than a requeue, so the
	// remaining components still reconcile; the FalconClusterGuard controller requeues until it is ready.
	ds := n.sensorDaemonSetRef()
	status, err := k8sutils.DaemonSetStatus(ctx, n.r, client.ObjectKeyFromObject(ds))
	if err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, k8sutils.ConditionsSet(n.r, ctx, n.cfg.Request, n.r.GetLog(), n.cfg.Owner, n.cfg.Status,
		status.Condition(falconv1alpha1.ConditionNodeSensorReady, "Node sensor DaemonSet is ready", n.cfg.Generation))
}

// skipNodeCleanup reports whether the user disabled removal of /opt/CrowdStrike from the nodes.
func (n *NodeSensor) skipNodeCleanup() bool {
	return n.cfg.NodeSensor.DisableCleanup != nil && *n.cfg.NodeSensor.DisableCleanup
}

func (n *NodeSensor) sensorDaemonSetRef() *appsv1.DaemonSet {
	return &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorDaemonSetName, Namespace: n.cfg.InstallNamespace}}
}

func (n *NodeSensor) cleanupDaemonSetRef() *appsv1.DaemonSet {
	return &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName, Namespace: n.cfg.InstallNamespace}}
}

func (n *NodeSensor) proxyServiceRef() *corev1.Service {
	return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardProxyServiceName, Namespace: n.cfg.InstallNamespace}}
}

// Cleanup removes the node sensor when the component is disabled or the FalconClusterGuard is being deleted.
// If the sensor DaemonSet (or an in-progress cleanup DaemonSet) exists, node cleanup runs first and
// Cleanup requeues until it finishes. It is a no-op once the resources are gone.
func (n *NodeSensor) Cleanup(ctx context.Context) (ctrl.Result, error) {
	sensorDS := n.sensorDaemonSetRef()
	sensorFound, err := components.GetOwned(ctx, n.r, n.cfg.Owner, sensorDS)
	if err != nil {
		return ctrl.Result{}, err
	}
	cleanupDS := n.cleanupDaemonSetRef()
	cleanupFound, err := components.GetOwned(ctx, n.r, n.cfg.Owner, cleanupDS)
	if err != nil {
		return ctrl.Result{}, err
	}
	if sensorFound || cleanupFound {
		existing := cleanupDS
		if sensorFound {
			existing = sensorDS
		}
		if result, err := n.runNodeCleanup(ctx, existing); err != nil || result.RequeueAfter > 0 {
			return result, err
		}
	}

	ns := n.cfg.InstallNamespace
	objs := []client.Object{
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorConfigMapName, Namespace: ns}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardNodeSensorConfigMapName), Namespace: ns}},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorClusterRoleBindingName}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorServiceAccountName, Namespace: ns}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorCleanupServiceAccountName, Namespace: ns}},
		&schedulingv1.PriorityClass{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorPriorityClassName}},
		n.proxyServiceRef(),
	}
	if pc := n.cfg.NodeSensor.PriorityClass.Name; pc != "" && pc != pkgcommon.ClusterGuardNodeSensorPriorityClassName {
		objs = append(objs, &schedulingv1.PriorityClass{ObjectMeta: metav1.ObjectMeta{Name: pc}})
	}
	if err := components.DeleteOwned(ctx, n.r, n.cfg.Owner, objs...); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, k8sutils.ConditionsRemove(n.r, ctx, n.cfg.Request, n.r.GetLog(), n.cfg.Owner, n.cfg.Status,
		falconv1alpha1.ConditionNodeSensorReady)
}

// runNodeCleanup deletes the sensor DaemonSet and runs node cleanup, requeueing until every cleanup pod has finished
// or failed to start. The cleanup DaemonSet copies its settings from existing (the sensor DaemonSet, or the cleanup
// DaemonSet once that is gone), since resolving them from the spec can fail during deletion.
func (n *NodeSensor) runNodeCleanup(ctx context.Context, existing *appsv1.DaemonSet) (ctrl.Result, error) {
	if n.skipNodeCleanup() {
		n.r.GetLog().Info("Skipping node cleanup because it is disabled", "disableCleanup", true)
		return ctrl.Result{}, components.DeleteOwned(ctx, n.r, n.cfg.Owner, n.sensorDaemonSetRef(), n.cleanupDaemonSetRef())
	}
	if err := n.useSettingsOf(ctx, existing); err != nil {
		return ctrl.Result{}, err
	}
	done, err := n.finalize(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !done {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

// useSettingsOf copies the image, pull settings, tolerations and node affinity of ds into the config. The sensor
// DaemonSet's pull secrets are on its ServiceAccount, so they are read from there.
func (n *NodeSensor) useSettingsOf(ctx context.Context, ds *appsv1.DaemonSet) error {
	spec := ds.Spec.Template.Spec
	if len(spec.Containers) == 0 {
		return nil
	}
	n.cfg.Image = spec.Containers[0].Image
	n.cfg.ImagePullPolicy = spec.Containers[0].ImagePullPolicy
	n.cfg.ImagePullSecrets = spec.ImagePullSecrets
	n.cfg.NodeSensor.Tolerations = &spec.Tolerations
	n.cfg.NodeSensor.NodeAffinity = corev1.NodeAffinity{}
	if spec.Affinity != nil && spec.Affinity.NodeAffinity != nil {
		n.cfg.NodeSensor.NodeAffinity = *spec.Affinity.NodeAffinity
	}
	if len(spec.ImagePullSecrets) > 0 || spec.ServiceAccountName == "" {
		return nil
	}
	sa := &corev1.ServiceAccount{}
	if err := n.r.GetK8sReader().Get(ctx, types.NamespacedName{Name: spec.ServiceAccountName, Namespace: ds.Namespace}, sa); err != nil {
		return client.IgnoreNotFound(err)
	}
	n.cfg.ImagePullSecrets = sa.ImagePullSecrets
	return nil
}

// finalize deletes the sensor DaemonSet whatever its state, then runs the cleanup DaemonSet. A cleanup pod counts as
// finished once it is running (its init container has removed /opt/CrowdStrike) or once it fails to start, for
// example with ErrImageNeverPull, so a cleanup that cannot run never blocks deletion. Node cleanup also ends when no
// node needs it, or once no node has finished for nodeSensor.cleanupTimeout. Progress is reported in the
// NodeSensorReady condition. Safe to call on every reconcile — delete and DaemonSet creation are
// idempotent.
func (n *NodeSensor) finalize(ctx context.Context) (bool, error) {
	log := n.r.GetLog()

	// The ServiceAccount is created first so that, once the sensor DaemonSet is deleted, only creating the cleanup
	// DaemonSet can fail before it exists to carry the image into later passes.
	if err := n.reconcileCleanupServiceAccount(ctx); err != nil {
		return false, err
	}
	if err := components.DeleteOwned(ctx, n.r, n.cfg.Owner, n.sensorDaemonSetRef()); err != nil {
		return false, err
	}
	if err := n.reconcileCleanupDaemonSet(ctx); err != nil {
		// Without either DaemonSet, the next pass has nothing to run node cleanup from and skips it.
		if found, getErr := components.GetOwned(ctx, n.r, n.cfg.Owner, n.cleanupDaemonSetRef()); getErr == nil && !found {
			log.Error(err, "Unable to create the cleanup DaemonSet, so node cleanup will be skipped and /opt/CrowdStrike "+
				"will not be removed from the nodes. See the troubleshooting section of the node sensor documentation.")
		}
		return false, err
	}

	daemonset := &appsv1.DaemonSet{}
	if err := pkgcommon.GetNamespacedObject(ctx, n.r, n.r.GetK8sReader(),
		types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName, Namespace: n.cfg.InstallNamespace}, daemonset); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("Cleanup DaemonSet not found yet, requeueing...")
			return false, nil
		}
		return false, err
	}

	pods := corev1.PodList{}
	cleanupListOptions := &client.ListOptions{
		LabelSelector: labels.SelectorFromSet(labels.Set{"app": pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName}),
		Namespace:     n.cfg.InstallNamespace,
	}
	if err := n.r.List(ctx, &pods, cleanupListOptions); err != nil {
		if err = n.r.GetK8sReader().List(ctx, &pods, cleanupListOptions); err != nil {
			return false, err
		}
	}

	timeout := n.cfg.NodeSensor.GetCleanupTimeout()
	// The wait is measured from the last node that finished, so a cleanup that is still making progress is not cut short.
	lastProgress := daemonset.CreationTimestamp.Time
	var finished int32
	var failedNodes []string
	for _, pod := range pods.Items {
		switch pod.Status.Phase {
		case corev1.PodRunning, corev1.PodSucceeded:
		case corev1.PodFailed:
			failedNodes = append(failedNodes, fmt.Sprintf("%s: pod %s failed", pod.Spec.NodeName, pod.Name))
		default:
			failure := k8sutils.PodStartFailure(&pod)
			if failure == "" {
				continue
			}
			failedNodes = append(failedNodes, fmt.Sprintf("%s: pod %s %s", pod.Spec.NodeName, pod.Name, failure))
		}
		finished++
		if t := cleanupFinishedAt(&pod); t.After(lastProgress) {
			lastProgress = t
		}
	}
	slices.Sort(failedNodes)

	var idle time.Duration
	if !lastProgress.IsZero() {
		idle = time.Since(lastProgress)
	}
	st := daemonset.Status
	nodeCount := st.DesiredNumberScheduled
	// Until the DaemonSet controller has synced the cleanup DaemonSet, its status says nothing about the pods.
	synced := st.ObservedGeneration > 0 && st.ObservedGeneration >= daemonset.Generation
	switch {
	case !synced && idle < timeout:
		n.reportCleanupProgress(ctx, "waiting for the cleanup DaemonSet to start")
		log.Info("Waiting for the cleanup DaemonSet to start")
		return false, nil
	case !synced:
		log.Info("Timed out waiting for the cleanup DaemonSet to start, proceeding with deletion", "cleanupTimeout", timeout)
	case nodeCount == 0:
		log.Info("No nodes match the cleanup DaemonSet, so there is nothing to clean up")
	case finished < nodeCount && idle < timeout:
		n.reportCleanupProgress(ctx, fmt.Sprintf("%d of %d nodes finished, waiting up to %s for the next node", finished, nodeCount, timeout))
		log.Info("Waiting for cleanup pods", "finished", finished, "nodes", nodeCount, "failed", failedNodes)
		return false, nil
	case finished < nodeCount:
		log.Info("No node finished cleanup within cleanupTimeout, proceeding with deletion. /opt/CrowdStrike was not removed "+
			"from the remaining nodes. See the troubleshooting section of the node sensor documentation for more information.",
			"cleanupTimeout", timeout, "finished", finished, "nodes", nodeCount)
	}
	if len(failedNodes) > 0 {
		log.Info("Some cleanup pods failed to start, so /opt/CrowdStrike may not have been removed from their nodes. "+
			"See the troubleshooting section of the node sensor documentation for more information.", "failed", failedNodes)
	}

	log.Info("Node cleanup finished, deleting cleanup DaemonSet")
	if err := components.DeleteOwned(ctx, n.r, n.cfg.Owner, n.cleanupDaemonSetRef()); err != nil {
		return false, err
	}

	return true, nil
}

// cleanupFinishedAt returns when a finished cleanup pod made progress: when its init container removed
// /opt/CrowdStrike, or, for a pod that never got that far, when it was created. Container restart times are left out so
// that a crash-looping pod does not keep restarting the wait.
func cleanupFinishedAt(pod *corev1.Pod) time.Time {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodInitialized && c.Status == corev1.ConditionTrue {
			return c.LastTransitionTime.Time
		}
	}
	return pod.CreationTimestamp.Time
}

// reportCleanupProgress sets the NodeSensorReady condition to show why deletion is waiting on node cleanup. A failed
// status update is only logged, so it cannot hold up deletion.
func (n *NodeSensor) reportCleanupProgress(ctx context.Context, progress string) {
	if err := k8sutils.ConditionsSet(n.r, ctx, n.cfg.Request, n.r.GetLog(), n.cfg.Owner, n.cfg.Status, metav1.Condition{
		Type:               falconv1alpha1.ConditionNodeSensorReady,
		Status:             metav1.ConditionFalse,
		Reason:             falconv1alpha1.ReasonProgressing,
		Message:            "Running node cleanup: " + progress,
		ObservedGeneration: n.cfg.Generation,
	}); err != nil {
		n.r.GetLog().V(1).Info("Unable to report node cleanup progress", "error", err.Error())
	}
}
