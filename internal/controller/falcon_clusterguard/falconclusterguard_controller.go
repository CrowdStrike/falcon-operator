package controllers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	commonctrl "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/common/image"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	"github.com/crowdstrike/falcon-operator/internal/controller/components/clusterguard_controller"
	"github.com/crowdstrike/falcon-operator/internal/controller/components/image_analyzer"
	"github.com/crowdstrike/falcon-operator/internal/controller/components/node_sensor"
	"github.com/crowdstrike/falcon-operator/internal/controller/predicates"
	"github.com/crowdstrike/falcon-operator/internal/controller/secretwatch"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/falcon_secret"
	"github.com/crowdstrike/falcon-operator/version"
	"github.com/go-logr/logr"
	arv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// A failed reconcile is retried after failureBackoffBase, doubling on each consecutive failure up to
// failureBackoffMax. A successful reconcile resets the backoff.
const (
	failureBackoffBase = time.Second
	failureBackoffMax  = 5 * time.Minute
)

// legacyConflictRequeue is how often a legacy resource that blocks installation is re-checked. Legacy resources are
// not watched, so this is the only way installation resumes once they are gone.
const legacyConflictRequeue = 10 * time.Second

// singletonConflictRequeue is how often a FalconClusterGuard blocked by another one is re-checked. A reconcile only
// fires for the FalconClusterGuard that changed, so this is how the blocked one notices the other was deleted.
const singletonConflictRequeue = 30 * time.Second

// FalconClusterGuardReconciler reconciles a FalconClusterGuard object
type FalconClusterGuardReconciler struct {
	client.Client
	Reader               client.Reader
	RuntimeScheme        *runtime.Scheme
	OpenShift            bool
	CertManagerInstalled bool
	Recorder             events.EventRecorder
	// SecretCache is a metadata-only cache of every Secret. When set, the controller reconciles a resource when the
	// Secret its falconSecret names is written, so a rotation reaches the pods through the operator's copies.
	SecretCache    cache.Cache
	secretProblems commonctrl.FalconSecretWarner
	deprecations   commonctrl.DeprecationWarner
	log            logr.Logger
}

// SetupWithManager sets up the controller with the Manager.
func (r *FalconClusterGuardReconciler) SetupWithManager(mgr ctrl.Manager) error {
	labelPredicate := predicates.CrowdStrikeLabel()
	b := ctrl.NewControllerManagedBy(mgr).
		// Every pass writes conditions to the FalconClusterGuard status, so status-only updates are ignored to keep
		// those writes from triggering another reconcile.
		For(&falconv1alpha1.FalconClusterGuard{}, builder.WithPredicates(predicates.IgnoreStatusUpdates())).
		Owns(&corev1.Namespace{}, builder.WithPredicates(labelPredicate)).
		Owns(&corev1.ConfigMap{}, builder.WithPredicates(labelPredicate)).
		Owns(&corev1.Secret{}, builder.WithPredicates(labelPredicate)).
		Owns(&corev1.ServiceAccount{}, builder.WithPredicates(labelPredicate)).
		Owns(&corev1.Service{}, builder.WithPredicates(labelPredicate)).
		Owns(&rbacv1.ClusterRoleBinding{}, builder.WithPredicates(labelPredicate)).
		Owns(&rbacv1.RoleBinding{}, builder.WithPredicates(labelPredicate)).
		// Workload status changes are reconciled on purpose: the readiness conditions then update as soon as a
		// rollout progresses, instead of at the next not-ready requeue.
		Owns(&appsv1.Deployment{}, builder.WithPredicates(labelPredicate)).
		Owns(&appsv1.DaemonSet{}, builder.WithPredicates(labelPredicate)).
		Owns(&arv1.ValidatingWebhookConfiguration{}, builder.WithPredicates(labelPredicate)).
		WithOptions(controller.Options{
			RateLimiter: workqueue.NewTypedItemExponentialFailureRateLimiter[reconcile.Request](failureBackoffBase, failureBackoffMax),
		}).
		Owns(&falconv1alpha1.InstallGuardOwner{}, builder.WithPredicates(labelPredicate))
	// An Owns watch on a kind whose CRD is missing fails manager start, so these are added only when cert-manager
	// was found at startup.
	if r.CertManagerInstalled {
		b = b.Owns(&certv1.Certificate{}, builder.WithPredicates(labelPredicate)).
			Owns(&certv1.Issuer{}, builder.WithPredicates(labelPredicate))
	}
	if r.SecretCache != nil {
		b = b.WatchesRawSource(secretwatch.Source(r.SecretCache, secretwatch.ClusterGuards(mgr.GetClient())))
	}
	return b.Complete(r)
}

// GetK8sClient returns the Kubernetes client
func (r *FalconClusterGuardReconciler) GetK8sClient() client.Client {
	return r.Client
}

// GetK8sReader returns the Kubernetes API reader
func (r *FalconClusterGuardReconciler) GetK8sReader() client.Reader {
	return r.Reader
}

// GetScheme returns the runtime scheme
func (r *FalconClusterGuardReconciler) GetScheme() *runtime.Scheme {
	return r.RuntimeScheme
}

// GetLog returns the reconciler logger
func (r *FalconClusterGuardReconciler) GetLog() logr.Logger {
	return r.log
}

//+kubebuilder:rbac:groups=falcon.crowdstrike.com,resources=falconclusterguards,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=falcon.crowdstrike.com,resources=falconclusterguards/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=falcon.crowdstrike.com,resources=falconclusterguards/finalizers,verbs=update
//+kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups=cert-manager.io,resources=certificates;issuers,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=resourcequotas,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups="apps",resources=deployments,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="apps",resources=daemonsets,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="admissionregistration.k8s.io",resources=validatingwebhookconfigurations,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterrolebindings,verbs=create;get;list;update;watch;delete
//+kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,verbs=get;list;watch
//+kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=rolebindings,verbs=create;get;list;update;watch;delete
//+kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles,verbs=create;get;list;update;watch;delete
//+kubebuilder:rbac:groups="coordination.k8s.io",resources=leases,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;update
//+kubebuilder:rbac:groups="security.openshift.io",resources=securitycontextconstraints,resourceNames=privileged,verbs=use
//+kubebuilder:rbac:groups=falcon.crowdstrike.com,resources=installguardowners,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
func (r *FalconClusterGuardReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	r.log = log.FromContext(ctx)

	falconClusterGuard := &falconv1alpha1.FalconClusterGuard{}
	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, req.NamespacedName, falconClusterGuard)
	if err != nil {
		if apierrors.IsNotFound(err) {
			r.log.V(1).Info("FalconClusterGuard resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}

		r.log.Error(err, "Failed to get FalconClusterGuard resource")
		return ctrl.Result{}, err
	}

	r.log.Info("Reconciling FalconClusterGuard")

	r.warnDeprecatedFields(falconClusterGuard)

	// Recorded before any status write re-fetches falconClusterGuard, so conditions never claim a newer generation than
	// the spec read here.
	generation := falconClusterGuard.GetGeneration()

	if falconClusterGuard.GetDeletionTimestamp() != nil {
		return r.finalize(ctx, req, falconClusterGuard)
	}

	if meta.FindStatusCondition(falconClusterGuard.Status.Conditions, falconv1alpha1.ConditionSuccess) == nil {
		if err := r.setCondition(ctx, req, falconClusterGuard, generation,
			falconv1alpha1.ConditionPending, metav1.ConditionFalse,
			falconv1alpha1.ReasonReqNotMet, "FalconClusterGuard progressing"); err != nil {
			return ctrl.Result{}, err
		}
	}

	if falconClusterGuard.Status.Version != version.Get() {
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			if err := common.GetNamespacedObject(ctx, r.Client, r.Reader, req.NamespacedName, falconClusterGuard); err != nil {
				return err
			}
			falconClusterGuard.Status.Version = version.Get()
			return r.Status().Update(ctx, falconClusterGuard)
		})
		if err != nil {
			r.log.Error(err, "Failed to update FalconClusterGuard status version")
			return ctrl.Result{}, err
		}
	}

	// Checked before the finalizer is added, so deleting a blocked FalconClusterGuard never runs node cleanup.
	if reason, err := r.singletonConflict(ctx, falconClusterGuard); err != nil {
		return ctrl.Result{}, err
	} else if reason != "" {
		r.log.Info("Not installing FalconClusterGuard", "reason", reason)
		if err := r.setCondition(ctx, req, falconClusterGuard, generation,
			falconv1alpha1.ConditionSuccess, metav1.ConditionFalse, falconv1alpha1.ReasonConflict, reason); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: singletonConflictRequeue}, nil
	}

	// Checked before anything that calls the CrowdStrike API, since a legacy resource can take minutes to clean up.
	if reason, err := r.legacyConflict(ctx, falconClusterGuard); err != nil {
		return ctrl.Result{}, err
	} else if reason != "" {
		r.log.Info("Waiting to install FalconClusterGuard", "reason", reason)
		if err := r.setCondition(ctx, req, falconClusterGuard, generation,
			falconv1alpha1.ConditionSuccess, metav1.ConditionFalse, falconv1alpha1.ReasonReqNotMet, reason); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: legacyConflictRequeue}, nil
	}

	// The image analyzer cannot run without the Falcon API client credentials.
	var requiredKeys []string
	if falconClusterGuard.Spec.ImageAnalyzer.IsEnabled() {
		requiredKeys = []string{falcon_secret.ClientIDKey, falcon_secret.ClientSecretKey}
	}
	if stop, err := r.falconSecretReport().Check(ctx, r.Client, r.Reader, req, r.log, falconClusterGuard,
		&falconClusterGuard.Status.Conditions, falconClusterGuard.Spec.FalconSecret, requiredKeys...); stop || err != nil {
		return ctrl.Result{}, err
	}

	// Credentials are read into a local value, never onto the resource.
	creds, err := r.loadCredentials(ctx, &falconClusterGuard.Spec)
	if err != nil {
		r.log.Error(err, "Failed to read the FalconSecret")
		return ctrl.Result{}, err
	}

	apiConfig := creds.apiConfig(falconClusterGuard.Spec.FalconAPI)
	cid, err := resolveCID(ctx, &falconClusterGuard.Spec, creds, apiConfig)
	if err != nil {
		r.log.Error(err, "Failed to resolve Falcon CID")
		return ctrl.Result{}, err
	}

	crowdStrikeRegistry := falconClusterGuard.Spec.Registry.Type == falconv1alpha1.RegistryTypeFalconClusterGuardCrowdStrike
	if crowdStrikeRegistry && apiConfig == nil {
		return ctrl.Result{}, errors.New("registry.type crowdstrike requires Falcon API credentials: enable falconSecret with a Secret that has falcon-client-id and falcon-client-secret")
	}

	imgCfg := image.Config{
		Image:               falconClusterGuard.Spec.Image,
		APIConfig:           apiConfig,
		Version:             falconClusterGuard.Spec.Version,
		RelatedImageEnvVar:  "RELATED_IMAGE_CLUSTER_GUARD",
		BuildStage:          string(falconClusterGuard.Spec.Internal.GetBuildStage()),
		CrowdStrikeRegistry: crowdStrikeRegistry,
	}

	// Image being set will override other image-based settings.
	// When registry.type is crowdstrike and Falcon API credentials are configured, the image is discovered from the
	// CrowdStrike registry. Otherwise a related image (e.g. set by OLM in disconnected OpenShift environments) is used.
	// To pin a specific version, set Spec.Image explicitly.
	var imageURI string
	if !image.Discover(imgCfg) {
		if cleared, err := r.clearDiscoveredImage(ctx, falconClusterGuard); err != nil || cleared {
			return ctrl.Result{RequeueAfter: time.Second}, err
		}
		var err error
		imageURI, err = image.URI(ctx, r, imgCfg, &falconClusterGuard.Status, falconClusterGuard)
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to set Falcon Cluster Guard Image version: %v", err)
		}
	} else {
		if !meta.IsStatusConditionPresentAndEqual(falconClusterGuard.Status.Conditions, falconv1alpha1.ConditionImageReady, metav1.ConditionTrue) {
			// Without a discovered image, any tag in status came from image or a related image; discard it so the
			// version lock does not pin the registry image to it.
			falconClusterGuard.Status.Sensor = nil
			uri, err := image.URI(ctx, r, imgCfg, &falconClusterGuard.Status, falconClusterGuard)
			if err != nil {
				return ctrl.Result{}, fmt.Errorf("cannot find Falcon Registry URI: %w", err)
			}
			r.log.Info("Discovered Falcon Cluster Guard image from the CrowdStrike registry", "image", uri)
			meta.SetStatusCondition(&falconClusterGuard.Status.Conditions, metav1.Condition{
				Status:             metav1.ConditionTrue,
				Reason:             falconv1alpha1.ReasonDiscovered,
				Message:            uri,
				Type:               falconv1alpha1.ConditionImageReady,
				ObservedGeneration: generation,
			})
			if err := r.Status().Update(ctx, falconClusterGuard); err != nil {
				return ctrl.Result{}, err
			}
			// Status-only updates do not trigger a reconcile, so requeue to continue with the discovered image.
			return ctrl.Result{RequeueAfter: time.Second}, nil
		}
		var err error
		imageURI, err = image.URI(ctx, r, imgCfg, &falconClusterGuard.Status, falconClusterGuard)
		if err != nil {
			return ctrl.Result{}, err
		}
		if updated, err := r.syncDiscoveredImage(ctx, falconClusterGuard, generation, imageURI); err != nil || updated {
			return ctrl.Result{RequeueAfter: time.Second}, err
		}
	}

	if err := commonctrl.ReconcileNamespace(ctx, r, req, falconClusterGuard, &falconClusterGuard.Status, falconClusterGuard.Spec.InstallNamespace,
		common.ClusterGuardComponentName); err != nil {
		if strings.Contains(err.Error(), "is terminating") {
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}
		return ctrl.Result{}, err
	}

	imagePullSecrets := falconClusterGuard.Spec.ImagePullSecrets
	if crowdStrikeRegistry {
		if err := r.reconcileImagePullSecret(ctx, req, falconClusterGuard, apiConfig); err != nil {
			return ctrl.Result{}, err
		}
		csSecret := corev1.LocalObjectReference{Name: common.FalconPullSecretName}
		if len(imagePullSecrets) == 0 || imagePullSecrets[0].Name != csSecret.Name {
			imagePullSecrets = append([]corev1.LocalObjectReference{csSecret}, imagePullSecrets...)
		}
	}

	base := components.BaseConfig{
		Request:              req,
		Owner:                falconClusterGuard,
		Generation:           generation,
		Status:               &falconClusterGuard.Status,
		InstallNamespace:     falconClusterGuard.Spec.InstallNamespace,
		Image:                imageURI,
		ImagePullPolicy:      falconClusterGuard.Spec.ImagePullPolicy,
		ImagePullSecrets:     imagePullSecrets,
		Cid:                  cid,
		ClusterName:          falconClusterGuard.GetClusterName(),
		Falcon:               creds.sensorConfig(falconClusterGuard.Spec.Falcon),
		OpenShift:            r.OpenShift,
		CertManager:          falconClusterGuard.Spec.CertManager,
		CertManagerInstalled: r.CertManagerInstalled,
	}

	clusterGuardControllerEnabled := falconClusterGuard.Spec.ClusterGuardControllerConfig.IsEnabled()
	nodeSensorEnabled := falconClusterGuard.Spec.NodeSensor.IsEnabled()
	imageAnalyzerEnabled := falconClusterGuard.Spec.ImageAnalyzer.IsEnabled()

	// Build every component config before any of them runs.
	controllerBase, nodeBase := base, base
	controllerBase.Falcon = falconClusterGuard.Spec.ClusterGuardControllerConfig.Falcon.ApplyTo(base.Falcon)
	nodeBase.Falcon = falconClusterGuard.Spec.NodeSensor.Falcon.ApplyTo(base.Falcon)
	clusterGuardController := clusterguard_controller.New(r, clusterguard_controller.Config{
		BaseConfig:                   controllerBase,
		ClusterGuardControllerConfig: falconClusterGuard.Spec.ClusterGuardControllerConfig,
	})
	nodeSensor := node_sensor.New(r, node_sensor.Config{
		BaseConfig:                    nodeBase,
		FalconAPI:                     creds.componentFalconAPI(falconClusterGuard.Spec.FalconAPI),
		NodeSensor:                    falconClusterGuard.Spec.NodeSensor,
		ClusterGuardControllerEnabled: clusterGuardControllerEnabled,
	})
	imageAnalyzer := image_analyzer.New(r, image_analyzer.Config{
		BaseConfig:        base,
		ImageAnalyzerSpec: falconClusterGuard.Spec.ImageAnalyzer,
		FalconAPI:         creds.componentFalconAPI(falconClusterGuard.Spec.FalconAPI),
	})

	// The finalizer guarantees node cleanup runs before the CR, and with it the sensor DaemonSet, is deleted. In
	// cert-manager mode it also lets finalize delete the Secrets cert-manager wrote, which carry no owner reference.
	if nodeSensorEnabled || base.UseCertManager() {
		if err := r.setFinalizer(ctx, falconClusterGuard, true); err != nil {
			return ctrl.Result{}, err
		}
	}

	// cert-manager mode was turned off: CertManagerReady is still set from the last pass, and reconcileCertManager
	// removes it below. This runs once, before any self-signed Secret is written.
	if r.CertManagerInstalled && !falconClusterGuard.Spec.CertManager.IsEnabled() &&
		meta.FindStatusCondition(falconClusterGuard.Status.Conditions, falconv1alpha1.ConditionCertManagerReady) != nil {
		objs := append(clusterGuardController.CertManagerObjects(), imageAnalyzer.CertManagerObjects()...)
		if err := r.leaveCertManager(ctx, falconClusterGuard, objs...); err != nil {
			return ctrl.Result{}, err
		}
	}

	var cmCerts []*certv1.Certificate
	if clusterGuardControllerEnabled {
		cmCerts = append(cmCerts, clusterGuardController.WebhookCertificate())
	}
	if imageAnalyzerEnabled {
		cmCerts = append(cmCerts, imageAnalyzer.TLSCertificate())
	}
	if ready, result, err := r.reconcileCertManager(ctx, req, falconClusterGuard, base, clusterGuardControllerEnabled, cmCerts...); err != nil || !ready {
		return result, err
	}

	// Disabled components are cleaned up in place; Cleanup is a no-op once their resources are gone.
	if clusterGuardControllerEnabled {
		if !base.UseCertManager() {
			if err := r.reconcileAPITLSSecrets(ctx, req, falconClusterGuard); err != nil {
				return ctrl.Result{}, err
			}
		}
		if result, err := clusterGuardController.Reconcile(ctx); err != nil || result.RequeueAfter > 0 {
			return r.componentResult(ctx, req, falconClusterGuard, result, err)
		}
	} else if err := clusterGuardController.Cleanup(ctx); err != nil {
		return ctrl.Result{}, err
	}

	if nodeSensorEnabled {
		if result, err := nodeSensor.Reconcile(ctx); err != nil || result.RequeueAfter > 0 {
			return r.componentResult(ctx, req, falconClusterGuard, result, err)
		}
	} else {
		if result, err := nodeSensor.Cleanup(ctx); err != nil || result.RequeueAfter > 0 {
			return result, err
		}
		if !base.UseCertManager() {
			if err := r.setFinalizer(ctx, falconClusterGuard, false); err != nil {
				return ctrl.Result{}, err
			}
		}
	}

	if imageAnalyzerEnabled {
		if result, err := imageAnalyzer.Reconcile(ctx); err != nil || result.RequeueAfter > 0 {
			return r.componentResult(ctx, req, falconClusterGuard, result, err)
		}
	} else if err := imageAnalyzer.Cleanup(ctx); err != nil {
		return ctrl.Result{}, err
	}

	// Components report workloads that are not ready yet through their conditions instead of a requeue,
	// so installation only counts as complete once every enabled component reports ready.
	var readyConditions []string
	if clusterGuardControllerEnabled {
		readyConditions = append(readyConditions, falconv1alpha1.ConditionClusterGuardControllerReady)
	}
	if nodeSensorEnabled {
		readyConditions = append(readyConditions, falconv1alpha1.ConditionNodeSensorReady)
	}
	if imageAnalyzerEnabled {
		readyConditions = append(readyConditions, falconv1alpha1.ConditionImageAnalyzerReady)
	}
	if base.UseCertManager() {
		readyConditions = append(readyConditions, falconv1alpha1.ConditionCertManagerReady)
	}
	// Every enabled component wrote its Secret, so a conflict an earlier reconcile reported is gone.
	if err := r.falconSecretReport().Report(ctx, r.Client, req, r.log, falconClusterGuard, &falconClusterGuard.Status.Conditions,
		nil, commonctrl.SecretConflictReasons...); err != nil {
		return ctrl.Result{}, err
	}

	if ready, reason, message := componentsReadiness(falconClusterGuard.Status.Conditions, readyConditions); !ready {
		r.logNotReady(falconClusterGuard.Status.Conditions, readyConditions)
		if err := r.setCondition(ctx, req, falconClusterGuard, generation,
			falconv1alpha1.ConditionSuccess, metav1.ConditionFalse, reason, message); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: commonctrl.WorkloadNotReadyRequeue}, nil
	}

	// Logged at info level only when the current generation first becomes ready, so later reconciles triggered by
	// watch events do not repeat it.
	success := meta.FindStatusCondition(falconClusterGuard.Status.Conditions, falconv1alpha1.ConditionSuccess)
	wasReady := success != nil && success.Status == metav1.ConditionTrue &&
		success.ObservedGeneration == generation

	if err := r.setCondition(ctx, req, falconClusterGuard, generation,
		falconv1alpha1.ConditionSuccess, metav1.ConditionTrue,
		falconv1alpha1.ReasonInstallSucceeded, "FalconClusterGuard installation completed"); err != nil {
		return ctrl.Result{}, err
	}

	if wasReady {
		r.log.V(1).Info("FalconClusterGuard reconciled", "components", readyConditions)
	} else {
		r.log.Info("FalconClusterGuard is ready", "components", readyConditions)
	}
	return ctrl.Result{}, nil
}

// finalize runs node cleanup and deletes the certificate Secrets, then removes the FalconFinalizer while the
// FalconClusterGuard is being deleted. It runs before the setup in Reconcile, such as resolving the CID and the image
// or reconciling the namespace, so a failure there cannot block deletion. Node cleanup takes the image and pull
// secrets from the existing sensor DaemonSet, so the config only carries what the spec provides directly.
func (r *FalconClusterGuardReconciler) finalize(ctx context.Context, req ctrl.Request, fcg *falconv1alpha1.FalconClusterGuard) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(fcg, common.FalconFinalizer) {
		return ctrl.Result{}, nil
	}
	r.log.Info("FalconClusterGuard is being deleted, running finalization logic")
	base := components.BaseConfig{
		Request:              req,
		Owner:                fcg,
		Generation:           fcg.GetGeneration(),
		Status:               &fcg.Status,
		InstallNamespace:     fcg.Spec.InstallNamespace,
		CertManager:          fcg.Spec.CertManager,
		CertManagerInstalled: r.CertManagerInstalled,
	}
	nodeSensor := node_sensor.New(r, node_sensor.Config{BaseConfig: base, NodeSensor: fcg.Spec.NodeSensor})
	if result, err := nodeSensor.Cleanup(ctx); err != nil || result.RequeueAfter > 0 {
		return result, err
	}
	// Garbage collection removes the Certificates and Issuers but not the Secrets cert-manager wrote. The
	// Certificates are deleted first so cert-manager does not write the Secrets again.
	if err := clusterguard_controller.New(r, clusterguard_controller.Config{BaseConfig: base}).CleanupCertManager(ctx); err != nil {
		return ctrl.Result{}, err
	}
	if err := image_analyzer.New(r, image_analyzer.Config{BaseConfig: base}).CleanupCertManager(ctx); err != nil {
		return ctrl.Result{}, err
	}
	// Removing the finalizer lets the API server delete the CR, so no status update follows.
	return ctrl.Result{}, r.setFinalizer(ctx, fcg, false)
}

// componentsReadiness summarises the Ready conditions of the enabled components. While any of them is not True,
// ready is false and reason is ReasonFailed if one of them reports a failure, or ReasonProgressing otherwise.
func componentsReadiness(conditions []metav1.Condition, condTypes []string) (ready bool, reason, message string) {
	var notReady []string
	reason = falconv1alpha1.ReasonProgressing
	for _, t := range condTypes {
		c := meta.FindStatusCondition(conditions, t)
		if c != nil && c.Status == metav1.ConditionTrue {
			continue
		}
		notReady = append(notReady, t)
		if c != nil && c.Reason == falconv1alpha1.ReasonFailed {
			reason = falconv1alpha1.ReasonFailed
		}
	}
	if len(notReady) == 0 {
		return true, "", ""
	}
	return false, reason, "Waiting for " + strings.Join(notReady, ", ")
}

// logNotReady logs the condition of each enabled component that is not ready yet, so every requeue while
// waiting records what is being waited on.
func (r *FalconClusterGuardReconciler) logNotReady(conditions []metav1.Condition, condTypes []string) {
	for _, t := range condTypes {
		c := meta.FindStatusCondition(conditions, t)
		switch {
		case c == nil:
			r.log.Info("FalconClusterGuard component is not ready", "condition", t,
				"requeueAfter", commonctrl.WorkloadNotReadyRequeue)
		case c.Status != metav1.ConditionTrue:
			r.log.Info("FalconClusterGuard component is not ready", "condition", t, "reason", c.Reason,
				"message", c.Message, "requeueAfter", commonctrl.WorkloadNotReadyRequeue)
		}
	}
}

// falconSecretReport reports credential problems on the FalconClusterGuard.
func (r *FalconClusterGuardReconciler) falconSecretReport() commonctrl.FalconSecretReport {
	return commonctrl.FalconSecretReport{Recorder: r.Recorder, Warner: &r.secretProblems}
}

// componentResult returns the result of a component reconcile that stopped. A Secret of the name the component
// writes that the operator does not manage is reported on the FalconClusterGuard, since the user fixes it.
func (r *FalconClusterGuardReconciler) componentResult(ctx context.Context, req ctrl.Request, fcg *falconv1alpha1.FalconClusterGuard,
	result ctrl.Result, err error) (ctrl.Result, error) {
	if commonctrl.AsFalconSecretProblem(err) == nil {
		return result, err
	}
	sync, err := r.falconSecretReport().Synced(ctx, r.Client, req, r.log, fcg, &fcg.Status.Conditions, err)
	return sync.Result(), err
}

// warnDeprecatedFields warns about credentials set inline in the FalconClusterGuard spec. They are still used for
// backward compatibility, but are stored in plain text and will be deprecated in an upcoming release.
func (r *FalconClusterGuardReconciler) warnDeprecatedFields(fcg *falconv1alpha1.FalconClusterGuard) {
	fields := commonctrl.ClusterGuardInlineSecretFields("spec", &fcg.Spec)
	if r.deprecations.Warn(r.Recorder, fcg, fields) {
		r.log.Info("WARNING: "+commonctrl.DeprecationMessage(fields), "fields", fields)
	}
}
