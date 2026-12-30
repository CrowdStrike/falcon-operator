package clusterguard_controller

import (
	"context"
	"maps"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Config holds the inputs needed to reconcile the clusterguard controller component.
type Config struct {
	components.BaseConfig
	ClusterGuardControllerConfig falconv1alpha1.FalconClusterGuardController
}

// ClusterGuardController owns the reconciliation of all clusterguard controller sub-resources.
type ClusterGuardController struct {
	r   k8sutils.Reconciler
	cfg Config
	// sensitiveVersion is the resourceVersion of the sensitive Secret, set by reconcileSensitiveSecret.
	sensitiveVersion string
}

// New returns a ClusterGuardController ready to reconcile.
func New(r k8sutils.Reconciler, cfg Config) *ClusterGuardController {
	return &ClusterGuardController{r: r, cfg: cfg}
}

// withAppLabels adds the cg-controller app.kubernetes.io labels to l.
func (a *ClusterGuardController) withAppLabels(l map[string]string) map[string]string {
	maps.Copy(l, pkgcommon.AppLabels(pkgcommon.ClusterGuardComponentName, a.cfg.Request.Name, pkgcommon.ClusterGuardControllerAppComponent))
	return l
}

// Reconcile runs all clusterguard controller reconciliation steps in order.
func (a *ClusterGuardController) Reconcile(ctx context.Context) (ctrl.Result, error) {
	log := a.r.GetLog()

	if err := a.reconcileServiceAccount(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileClusterRoleBinding(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileRole(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileRoleBinding(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileResourceQuota(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileInstallGuardOwner(ctx); err != nil {
		return ctrl.Result{}, err
	}
	// The Secret must exist before the ConfigMap loses the sensitive keys, so a pod started from the old template
	// still finds the credentials in one of them. A change to either rolls the pods through the Deployment's config
	// checksum.
	if a.cfg.UsesFalconSecret() {
		// The user's Secret replaces the operator-owned one an earlier version created.
		if err := k8sutils.DeleteControlledSecret(ctx, a.r, a.r.GetK8sReader(), a.cfg.Owner,
			pkgcommon.ClusterGuardControllerConfigMapName, a.cfg.InstallNamespace); err != nil {
			return ctrl.Result{}, err
		}
	} else if err := a.reconcileSensitiveSecret(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileConfigMap(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileClusterNameConfigMap(ctx); err != nil {
		return ctrl.Result{}, err
	}
	// In cert-manager mode, cert-manager writes the webhook Secret and cainjector writes the caBundle.
	var caBundle []byte
	if !a.cfg.UseCertManager() {
		tlsSecret, err := a.reconcileTLSSecret(ctx)
		if err != nil {
			return ctrl.Result{}, err
		}
		caBundle = tlsSecret.Data["ca.crt"]
	}
	webhookServiceUpdated, err := a.reconcileWebhookService(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	apiServiceUpdated, err := a.reconcileAPIService(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	webhookUpdated, err := a.reconcileValidatingWebhook(ctx, caBundle)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := a.reconcileDeployment(ctx); err != nil {
		return ctrl.Result{}, err
	}

	if webhookServiceUpdated || apiServiceUpdated || webhookUpdated {
		pod, err := k8sutils.GetReadyPod(a.r.GetK8sReader(), ctx, a.cfg.InstallNamespace,
			client.MatchingLabels{"app": pkgcommon.ClusterGuardServiceApp})
		if err != nil && err != k8sutils.ErrNoWebhookServicePodReady {
			log.Error(err, "Failed to find Ready FalconClusterGuard pod")
			return ctrl.Result{}, err
		}
		if pod.Name == "" {
			log.Info("Looking for a Ready FalconClusterGuard pod", "namespace", a.cfg.InstallNamespace)
			return ctrl.Result{RequeueAfter: 5 * time.Second}, a.updateReadyCondition(ctx)
		}
		return ctrl.Result{}, a.triggerRollingDeployment(ctx)
	}

	return ctrl.Result{}, a.updateReadyCondition(ctx)
}

// updateReadyCondition reports the Deployment's readiness as the ClusterGuardControllerReady condition. A Deployment
// that is not ready yet is reported through the condition rather than a requeue, so the remaining components still
// reconcile; the FalconClusterGuard controller requeues until it is ready.
func (a *ClusterGuardController) updateReadyCondition(ctx context.Context) error {
	status, err := k8sutils.DeploymentStatus(ctx, a.r,
		types.NamespacedName{Name: pkgcommon.ClusterGuardControllerDeploymentName, Namespace: a.cfg.InstallNamespace})
	if err != nil {
		return err
	}
	return k8sutils.ConditionsSet(a.r, ctx, a.cfg.Request, a.r.GetLog(), a.cfg.Owner, a.cfg.Status,
		status.Condition(falconv1alpha1.ConditionClusterGuardControllerReady, "Cluster Guard Controller is ready", a.cfg.Generation))
}
