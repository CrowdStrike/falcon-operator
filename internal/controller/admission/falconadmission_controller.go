package controllers

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/secretwatch"
	"github.com/crowdstrike/falcon-operator/pkg/aws"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/registry/pulltoken"
	"github.com/crowdstrike/falcon-operator/pkg/tls"
	"github.com/crowdstrike/falcon-operator/version"
	"github.com/go-logr/logr"
	imagev1 "github.com/openshift/api/image/v1"
	"github.com/operator-framework/operator-lib/proxy"
	arv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

// FalconAdmissionReconciler reconciles a FalconAdmission object
type FalconAdmissionReconciler struct {
	client.Client
	Reader    client.Reader
	Scheme    *runtime.Scheme
	Recorder  events.EventRecorder
	OpenShift bool

	deprecations   k8sutils.DeprecationWarner
	secretProblems k8sutils.FalconSecretWarner

	// SecretCache is a metadata-only cache of every Secret. When set, the controller reconciles a resource when the
	// Secret its falconSecret names is written, so a rotation reaches the pods.
	SecretCache cache.Cache
}

// SetupWithManager sets up the controller with the Manager.
func (r *FalconAdmissionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	b := ctrl.NewControllerManagedBy(mgr).
		For(&falconv1alpha1.FalconAdmission{}).
		Owns(&corev1.Namespace{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&corev1.ResourceQuota{}).
		Owns(&corev1.Secret{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&arv1.ValidatingWebhookConfiguration{})
	if r.SecretCache != nil {
		b = b.WatchesRawSource(secretwatch.Source(r.SecretCache, secretwatch.Admissions(mgr.GetClient())))
	}
	return b.Complete(r)
}

func (r *FalconAdmissionReconciler) GetK8sClient() client.Client {
	return r.Client
}

func (r *FalconAdmissionReconciler) GetK8sReader() client.Reader {
	return r.Reader
}

//+kubebuilder:rbac:groups=falcon.crowdstrike.com,resources=falconadmissions,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=falcon.crowdstrike.com,resources=falconadmissions/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=falcon.crowdstrike.com,resources=falconadmissions/finalizers,verbs=update
//+kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=resourcequotas,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;update
//+kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch
//+kubebuilder:rbac:groups="",resources=replicationcontrollers,verbs=get;list;watch
//+kubebuilder:rbac:groups="apps",resources=daemonsets,verbs=get;list;watch
//+kubebuilder:rbac:groups="apps",resources=replicasets,verbs=get;list;watch
//+kubebuilder:rbac:groups="apps",resources=statefulsets,verbs=get;list;watch
//+kubebuilder:rbac:groups="batch",resources=cronjobs;jobs,verbs=get;list;watch
//+kubebuilder:rbac:groups="apps",resources=deployments,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="coordination.k8s.io",resources=leases,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="image.openshift.io",resources=imagestreams,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups="admissionregistration.k8s.io",resources=validatingwebhookconfigurations,verbs=get;list;watch;create;update;delete
//+kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=create;get;list;update;watch;delete
//+kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterrolebindings,verbs=create;get;list;update;watch;delete
//+kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=get;list;watch
//+kubebuilder:rbac:groups=admissionregistration.k8s.io,resources=mutatingwebhookconfigurations,verbs=get;list;watch
//+kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,verbs=get;list;watch
//+kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies;ingresses,verbs=get;list;watch
//+kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,verbs=get;list;watch
//+kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gatewayclasses;gateways;httproutes,verbs=get;list;watch
//+kubebuilder:rbac:groups=networking.istio.io,resources=virtualservices,verbs=get;list;watch
//+kubebuilder:rbac:groups=discovery.k8s.io,resources=endpointslices,verbs=get;list;watch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the FalconAdmission object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.14.1/pkg/reconcile
func (r *FalconAdmissionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	updated := false
	log := log.FromContext(ctx)
	log.Info("reconciling FalconAdmission")

	// Fetch the FalconAdmission instance
	falconAdmission := &falconv1alpha1.FalconAdmission{}
	err := r.Get(ctx, req.NamespacedName, falconAdmission)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// If the custom resource is not found then, it usually means that it was deleted or not created
			// In this way, we will stop the reconciliation
			log.Info("FalconAdmission resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}

		log.Error(err, "Failed to get FalconAdmission resource")
		return ctrl.Result{}, err
	}

	// Must run before injectFalconSecretData, which overwrites these fields with the falconSecret values.
	r.deprecations.Warn(r.Recorder, falconAdmission, k8sutils.InlineSecretFields(falconAdmission.Spec.FalconAPI, &falconAdmission.Spec.Falcon))

	validate, err := k8sutils.CheckRunningPodLabels(r.Reader, ctx, falconAdmission.Spec.InstallNamespace, common.CRLabels("deployment", falconAdmission.Name, common.FalconAdmissionController))
	if err != nil {
		return ctrl.Result{}, err
	}
	if !validate {
		err = k8sutils.ConditionsUpdate(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, metav1.Condition{
			Status:             metav1.ConditionFalse,
			Reason:             falconv1alpha1.ReasonReqNotMet,
			Type:               falconv1alpha1.ConditionFailed,
			Message:            "FalconAdmission must not be installed in a namespace with other workloads running. Please change the namespace in the CR configuration.",
			ObservedGeneration: falconAdmission.GetGeneration(),
		})
		if err != nil {
			return ctrl.Result{}, err
		}
		log.Error(nil, "FalconAdmission is attempting to install in a namespace with existing pods. Please update the CR configuration to a namespace that does not have workoads already running.")
		return ctrl.Result{}, nil
	}

	// Let's just set the status as Unknown when no status is available
	if len(falconAdmission.Status.Conditions) == 0 {
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			meta.SetStatusCondition(&falconAdmission.Status.Conditions, metav1.Condition{Type: falconv1alpha1.ConditionPending, Status: metav1.ConditionUnknown, Reason: "Reconciling", Message: "Starting reconciliation"})
			return r.Status().Update(ctx, falconAdmission)
		})
		if err != nil {
			log.Error(err, "Failed to update FalconAdmission status")
			return ctrl.Result{}, err
		}
	}

	if falconAdmission.Status.Version != version.Get() {
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			err := r.Get(ctx, req.NamespacedName, falconAdmission)
			if err != nil {
				return err
			}
			falconAdmission.Status.Version = version.Get()
			return r.Status().Update(ctx, falconAdmission)
		})
		if err != nil {
			log.Error(err, "Failed to update FalconAdmission status for falconAdmission.Status.Version")
			return ctrl.Result{}, err
		}
	}

	if err := r.reconcileNamespace(ctx, req, log, falconAdmission); err != nil {
		return ctrl.Result{}, err
	}

	// Image being set will override other image based settings
	if falconAdmission.Spec.Image != "" {
		if _, err := r.setImageTag(ctx, falconAdmission); err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to set Falcon Admission Image version: %v", err)
		}
	} else if os.Getenv("RELATED_IMAGE_ADMISSION_CONTROLLER") != "" && !falconAdmission.Spec.FalconAPI.IsConfigured(falconAdmission.GetFalconSecretSpec()) {
		log.Info("spec.image not set and Falcon API credentials not configured; using operator-provided image from RELATED_IMAGE_ADMISSION_CONTROLLER",
			"image", os.Getenv("RELATED_IMAGE_ADMISSION_CONTROLLER"))
		if _, err := r.setImageTag(ctx, falconAdmission); err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to set Falcon Admission Image version: %v", err)
		}
	} else {
		switch falconAdmission.Spec.Registry.Type {
		case falconv1alpha1.RegistryTypeECR:
			if _, err := aws.UpsertECRRepo(ctx, "falcon-kac"); err != nil {
				return ctrl.Result{}, fmt.Errorf("failed to reconcile ECR repository: %v", err)
			}
		case falconv1alpha1.RegistryTypeOpenshift:
			stream, err := r.reconcileImageStream(ctx, req, log, falconAdmission)
			if err != nil {
				return ctrl.Result{}, fmt.Errorf("failed to reconcile Image Stream")
			}
			if stream == nil {
				return ctrl.Result{}, nil
			}
		}

		// Create a CA Bundle ConfigMap if CACertificate attribute is set; overridden by the presence of a CACertificateConfigMap value
		if falconAdmission.Spec.Registry.TLS.CACertificateConfigMap == "" && falconAdmission.Spec.Registry.TLS.CACertificate != "" {
			if _, err := r.reconcileRegistryCABundleConfigMap(ctx, req, log, falconAdmission); err != nil {
				return ctrl.Result{}, err
			}
		}

		if r.imageMirroringEnabled(falconAdmission) {
			if err := r.PushImage(ctx, log, falconAdmission); err != nil {
				return ctrl.Result{}, fmt.Errorf("cannot refresh Falcon Admission image: %v", err)
			}
		} else {
			updated, err = r.verifyCrowdStrike(ctx, log, falconAdmission)
			if updated {
				return ctrl.Result{}, nil
			}
			if err != nil {
				log.Error(err, "Failed to verify CrowdStrike Admission Image Registry access")
				time.Sleep(time.Second * 5)
				return ctrl.Result{RequeueAfter: 5 * time.Second}, err
			}

			if err := r.reconcileRegistrySecret(ctx, req, log, falconAdmission); err != nil {
				return ctrl.Result{}, err
			}
		}
	}

	serviceAccountUpdateRequiresRestart, err := r.reconcileServiceAccount(ctx, req, log, falconAdmission)
	if err != nil {
		return ctrl.Result{}, err
	}

	if err := r.reconcileClusterRoleBinding(ctx, req, log, falconAdmission); err != nil {
		return ctrl.Result{}, err
	}

	if err := r.reconcileRole(ctx, req, log, falconAdmission); err != nil {
		return ctrl.Result{}, err
	}

	if err := r.reconcileRoleBinding(ctx, req, log, falconAdmission); err != nil {
		return ctrl.Result{}, err
	}

	if err := r.reconcileResourceQuota(ctx, req, log, falconAdmission); err != nil {
		return ctrl.Result{}, err
	}

	admissionTLSSecret, err := r.reconcileTLSSecret(ctx, req, log, falconAdmission)
	if err != nil {
		return ctrl.Result{}, err
	}

	// With falconSecret the pods read the user's Secret themselves; the operator reads it into memory only for its own
	// Falcon API calls.
	secretVersion, usable, err := r.prepareFalconSecret(ctx, req, falconAdmission)
	if err != nil || !usable {
		return ctrl.Result{}, err
	}
	if falconAdmission.Spec.FalconSecret.Enabled {
		if err = r.injectFalconSecretData(ctx, falconAdmission, log); err != nil {
			return ctrl.Result{}, err
		}
	}

	sensitiveVersion := secretVersion
	if !falconAdmission.Spec.FalconSecret.Enabled {
		// The Secret must exist before the ConfigMap loses the sensitive keys and before the Deployment references it.
		sensitiveVersion, err = r.reconcileSensitiveSecret(ctx, falconAdmission)
		if err != nil {
			return ctrl.Result{}, err
		}
	}

	configUpdated, err := r.reconcileConfigMap(ctx, req, log, falconAdmission)
	if err != nil {
		return ctrl.Result{}, err
	}

	clusterNameConfigUpdated, err := r.reconcileClusterNameConfigMap(ctx, req, log, falconAdmission)
	if err != nil {
		return ctrl.Result{}, err
	}

	serviceUpdated, err := r.reconcileService(ctx, req, log, falconAdmission)
	if err != nil {
		return ctrl.Result{}, err
	}

	webhookUpdated, err := r.reconcileAdmissionValidatingWebHook(ctx, req, log, falconAdmission, admissionTLSSecret.Data["ca.crt"])
	if err != nil {
		return ctrl.Result{}, err
	}

	err = r.reconcileAdmissionDeployment(ctx, req, log, falconAdmission, sensitiveVersion)
	if err != nil {
		return ctrl.Result{}, err
	}

	pod, err := k8sutils.GetReadyPod(r.Reader, ctx, falconAdmission.Spec.InstallNamespace, map[string]string{common.FalconComponentKey: common.FalconAdmissionController})
	if err != nil && err != k8sutils.ErrNoWebhookServicePodReady {
		log.Error(err, "Failed to find Ready admission controller pod")
		return ctrl.Result{}, err
	}
	if pod.Name == "" {
		log.Info("Looking for a Ready admission controller pod", "namespace", falconAdmission.Spec.InstallNamespace)
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}

	if configUpdated || clusterNameConfigUpdated || serviceUpdated || webhookUpdated || serviceAccountUpdateRequiresRestart {
		err = r.admissionDeploymentUpdate(ctx, req, log, falconAdmission)
		if err != nil {
			return ctrl.Result{}, err
		}

		return ctrl.Result{}, nil
	}

	if err := k8sutils.ConditionsUpdate(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, metav1.Condition{
		Status:             metav1.ConditionTrue,
		Reason:             falconv1alpha1.ReasonInstallSucceeded,
		Type:               falconv1alpha1.ConditionSuccess,
		Message:            "FalconAdmission installation completed",
		ObservedGeneration: falconAdmission.GetGeneration(),
	}); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to update FalconAdmission installation completion condition: %v", err)
	}

	return ctrl.Result{}, nil
}

func (r *FalconAdmissionReconciler) reconcileResourceQuota(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) error {
	existingRQ := &corev1.ResourceQuota{}
	defaultPodLimit := "5"

	if falconAdmission.Spec.ResQuota.PodLimit != "" {
		defaultPodLimit = falconAdmission.Spec.ResQuota.PodLimit
	}

	rq := assets.ResourceQuota(falconAdmission.Name, falconAdmission.Spec.InstallNamespace, common.FalconAdmissionController, defaultPodLimit)

	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: falconAdmission.Name, Namespace: falconAdmission.Spec.InstallNamespace}, existingRQ)
	if err != nil && apierrors.IsNotFound(err) {
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, rq)
		if err != nil {
			return err
		}

		return nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission ResourceQuota")
		return err
	}

	podLimit := resource.MustParse(defaultPodLimit)
	if existingRQ.Spec.Hard["pods"] != podLimit {
		rq.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ResourceQuota"))
		err = k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, rq)
		if err != nil {
			return err
		}
	}

	return nil
}

func (r *FalconAdmissionReconciler) reconcileTLSSecret(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (*corev1.Secret, error) {
	existingTLSSecret := &corev1.Secret{}
	name := falconAdmission.Name + "-tls"

	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: name, Namespace: falconAdmission.Spec.InstallNamespace}, existingTLSSecret)

	if err != nil && apierrors.IsNotFound(err) {
		validity := 3650
		if falconAdmission.Spec.AdmissionConfig.TLS.Validity != nil {
			validity = *falconAdmission.Spec.AdmissionConfig.TLS.Validity
		}

		certInfo := tls.CertInfo{
			CommonName: fmt.Sprintf("%s.%s.svc", falconAdmission.Name, falconAdmission.Spec.InstallNamespace),
			DNSNames: []string{fmt.Sprintf("%s.%s.svc", falconAdmission.Name, falconAdmission.Spec.InstallNamespace), fmt.Sprintf("%s.%s.svc.cluster.local", falconAdmission.Name, falconAdmission.Spec.InstallNamespace),
				fmt.Sprintf("%s.%s", falconAdmission.Name, falconAdmission.Spec.InstallNamespace), falconAdmission.Name},
		}

		c, k, b, err := tls.CertSetup(falconAdmission.Spec.InstallNamespace, validity, certInfo)
		if err != nil {
			log.Error(err, "Failed to generate FalconAdmission PKI")
			return &corev1.Secret{}, err
		}

		secretData := map[string][]byte{
			"tls.crt": c,
			"tls.key": k,
			"ca.crt":  b,
		}

		labels := common.CRLabels("secret", name, common.FalconAdmissionController)
		labels[common.AppLabelKey] = common.FalconAdmissionServiceApp
		labels[common.KubernetesComponentKey] = common.FalconAdmissionComponentName
		labels[common.KubernetesNameKey] = falconAdmission.Name
		admissionTLSSecret := assets.SecretWithCustomLabels(name, falconAdmission.Spec.InstallNamespace, secretData, corev1.SecretTypeTLS, labels)
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, admissionTLSSecret)
		if err != nil {
			return &corev1.Secret{}, err
		}
		return admissionTLSSecret, nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission TLS Secret")
		return &corev1.Secret{}, err
	}

	return existingTLSSecret, nil
}

func (r *FalconAdmissionReconciler) reconcileService(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (bool, error) {
	existingService := &corev1.Service{}
	selector := map[string]string{common.FalconComponentKey: common.FalconAdmissionController}
	port := int32(443)

	if falconAdmission.Spec.AdmissionConfig.Port != nil {
		port = *falconAdmission.Spec.AdmissionConfig.Port
	}

	// Add labels required for IAR -> KAC communication
	labels := common.CRLabels("service", falconAdmission.Name, common.FalconAdmissionController)
	labels[common.AppLabelKey] = common.FalconAdmissionServiceApp
	labels[common.KubernetesComponentKey] = common.FalconAdmissionComponentName
	labels[common.KubernetesNameKey] = falconAdmission.Name

	service := assets.ServiceWithCustomLabels(
		falconAdmission.Name,
		falconAdmission.Spec.InstallNamespace,
		selector,
		labels,
		common.FalconAdmissionServiceHTTPSName,
		common.FalconServiceHTTPSName,
		port,
	)

	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: falconAdmission.Name, Namespace: falconAdmission.Spec.InstallNamespace}, existingService)

	switch {
	case err == nil && !falconAdmission.GetAdmissionControlEnabled():
		err = k8sutils.Delete(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, service)
		if err != nil {
			return false, err
		}
		return false, nil
	case apierrors.IsNotFound(err) && falconAdmission.GetAdmissionControlEnabled():
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, service)
		if err != nil {
			return false, err
		}
		return false, nil
	case apierrors.IsNotFound(err) && !falconAdmission.GetAdmissionControlEnabled():
		return false, nil
	case err != nil:
		log.Error(err, "Failed to get FalconAdmission Service")
		return false, err
	}

	if !reflect.DeepEqual(service.Spec.Ports, existingService.Spec.Ports) {
		existingService.Spec.Ports = service.Spec.Ports
		existingService.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Service"))
		if err := k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingService); err != nil {
			return false, err
		}

		return true, nil
	}

	return false, nil
}

func (r *FalconAdmissionReconciler) reconcileAdmissionValidatingWebHook(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission, cabundle []byte) (bool, error) {
	existingWebhook := &arv1.ValidatingWebhookConfiguration{}
	failPolicy := arv1.Ignore
	port := int32(443)
	disabledNamespaces := []string{}

	if r.OpenShift {
		ocpNS, err := k8sutils.GetOpenShiftNamespaceNamesSort(ctx, r.Reader)
		if err != nil {
			return false, err
		}
		disabledNamespaces = append(disabledNamespaces, ocpNS...)
	}

	falconNS, err := k8sutils.GetRunningFalconNS(r.Reader, ctx)
	if err != nil {
		return false, err
	}

	disabledNamespaces = append(disabledNamespaces, falconNS...)
	disabledNamespaces = admissionDisabledNamespaces(falconAdmission, disabledNamespaces...)

	if falconAdmission.Spec.AdmissionConfig.FailurePolicy != "" {
		failPolicy = falconAdmission.Spec.AdmissionConfig.FailurePolicy
	}

	if falconAdmission.Spec.AdmissionConfig.Port != nil {
		port = *falconAdmission.Spec.AdmissionConfig.Port
	}

	webhook := assets.ValidatingWebhook(falconAdmission.Name, falconAdmission.Spec.InstallNamespace, common.FalconAdmissionValidatingWebhookName, cabundle, port, failPolicy, disabledNamespaces)
	updated := false

	err = common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: common.FalconAdmissionValidatingWebhookName}, existingWebhook)
	switch {
	case err == nil && !falconAdmission.GetAdmissionControlEnabled():
		err = k8sutils.Delete(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, webhook)
		if err != nil {
			return false, err
		}
		return false, nil
	case apierrors.IsNotFound(err) && falconAdmission.GetAdmissionControlEnabled():
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, webhook)
		if err != nil {
			return false, err
		}
		return false, nil
	case apierrors.IsNotFound(err) && !falconAdmission.GetAdmissionControlEnabled():
		return false, nil
	case err != nil:
		log.Error(err, "Failed to get FalconAdmission Validating Webhook")
		return false, err
	}

	if !reflect.DeepEqual(webhook.Webhooks[0].FailurePolicy, existingWebhook.Webhooks[0].FailurePolicy) {
		updated = true
	}

	if !reflect.DeepEqual(webhook.Webhooks[0].ClientConfig, existingWebhook.Webhooks[0].ClientConfig) {
		updated = true
	}

	if !reflect.DeepEqual(webhook.Webhooks[0].NamespaceSelector, existingWebhook.Webhooks[0].NamespaceSelector) {
		updated = true
	}

	if updated {
		existingWebhook.Webhooks = webhook.Webhooks
		existingWebhook.SetGroupVersionKind(arv1.SchemeGroupVersion.WithKind("ValidatingWebhookConfiguration"))
		if err := k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingWebhook); err != nil {
			return false, err
		}

		return true, nil
	}

	return false, nil
}

// reconcileAdmissionDeployment creates or updates the Deployment. sensitiveVersion is the resourceVersion of the
// sensitive Secret, recorded on the pod template so that a credential change rolls the pods.
func (r *FalconAdmissionReconciler) reconcileAdmissionDeployment(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission, sensitiveVersion string) error {
	imageUri, err := r.imageUri(ctx, falconAdmission)
	if err != nil {
		return fmt.Errorf("unable to determine falcon container image URI: %v", err)
	}

	if falconAdmission.Spec.AdmissionConfig.ContainerPort == nil {
		port := int32(4443)
		falconAdmission.Spec.AdmissionConfig.ContainerPort = &port
	}

	existingDeployment := &appsv1.Deployment{}
	dep := assets.AdmissionDeployment(falconAdmission.Name, falconAdmission.Spec.InstallNamespace, common.FalconAdmissionController, imageUri, falconAdmission, log)
	k8sutils.SetSensitiveVersion(&dep.Spec.Template, sensitiveVersion)

	if len(proxy.ReadProxyVarsFromEnv()) > 0 {
		for i, container := range dep.Spec.Template.Spec.Containers {
			dep.Spec.Template.Spec.Containers[i].Env = append(container.Env, proxy.ReadProxyVarsFromEnv()...)
		}
	}

	err = common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: falconAdmission.Name, Namespace: falconAdmission.Spec.InstallNamespace}, existingDeployment)
	if err != nil && apierrors.IsNotFound(err) {
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, dep)
		if err != nil {
			return err
		}

		log.Info("Deployment created, allowing Kubernetes to settle before updates")
		return nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission Deployment")
		return err
	}

	// Skip update logic if deployment was just created (within last 5 seconds)
	// This prevents conflicts from rapid reconciliations triggered by creation events
	if time.Since(existingDeployment.CreationTimestamp.Time) < 5*time.Second {
		log.Info("Deployment recently created, skipping update check to avoid conflicts",
			"age", time.Since(existingDeployment.CreationTimestamp.Time).String())
		return nil
	}

	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		// Re-fetch the latest version of the deployment to avoid conflicts
		err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: falconAdmission.Name, Namespace: falconAdmission.Spec.InstallNamespace}, existingDeployment)
		if err != nil {
			return err
		}

		updated := false

		if k8sutils.SetSensitiveVersion(&existingDeployment.Spec.Template, sensitiveVersion) {
			log.V(1).Info("Updating FalconAdmission Deployment: sensitive Secret changed")
			updated = true
		}

		if !reflect.DeepEqual(dep.Spec.Template.Spec.ImagePullSecrets, existingDeployment.Spec.Template.Spec.ImagePullSecrets) {
			log.V(1).Info("Updating FalconAdmission Deployment: ImagePullSecrets changed",
				"old", existingDeployment.Spec.Template.Spec.ImagePullSecrets,
				"new", dep.Spec.Template.Spec.ImagePullSecrets)
			existingDeployment.Spec.Template.Spec.ImagePullSecrets = dep.Spec.Template.Spec.ImagePullSecrets
			updated = true
		}

		if !equality.Semantic.DeepEqual(existingDeployment.Spec.Strategy.RollingUpdate, dep.Spec.Strategy.RollingUpdate) {
			log.V(1).Info("Updating FalconAdmission Deployment: RollingUpdate strategy changed",
				"old", existingDeployment.Spec.Strategy.RollingUpdate,
				"new", dep.Spec.Strategy.RollingUpdate)
			existingDeployment.Spec.Strategy.RollingUpdate = dep.Spec.Strategy.RollingUpdate
			updated = true
		}

		if !reflect.DeepEqual(dep.Spec.Replicas, existingDeployment.Spec.Replicas) {
			log.V(1).Info("Updating FalconAdmission Deployment: Replicas changed", "old", existingDeployment.Spec.Replicas, "new", dep.Spec.Replicas)
			existingDeployment.Spec.Replicas = dep.Spec.Replicas
			updated = true
		}

		if !reflect.DeepEqual(dep.Spec.Template.Spec.TopologySpreadConstraints, existingDeployment.Spec.Template.Spec.TopologySpreadConstraints) {
			log.V(1).Info("Updating FalconAdmission Deployment: TopologySpreadConstraints changed",
				"old", existingDeployment.Spec.Template.Spec.TopologySpreadConstraints,
				"new", dep.Spec.Template.Spec.TopologySpreadConstraints)
			existingDeployment.Spec.Template.Spec.TopologySpreadConstraints = dep.Spec.Template.Spec.TopologySpreadConstraints
			updated = true
		}

		if !reflect.DeepEqual(dep.Spec.Template.Spec.Affinity.NodeAffinity, existingDeployment.Spec.Template.Spec.Affinity.NodeAffinity) {
			log.V(1).Info("Updating FalconAdmission Deployment: NodeAffinity changed",
				"old", existingDeployment.Spec.Template.Spec.Affinity.NodeAffinity,
				"new", dep.Spec.Template.Spec.Affinity.NodeAffinity)
			existingDeployment.Spec.Template.Spec.Affinity.NodeAffinity = dep.Spec.Template.Spec.Affinity.NodeAffinity
			updated = true
		}

		if len(dep.Spec.Template.Spec.Containers) != len(existingDeployment.Spec.Template.Spec.Containers) {
			log.V(1).Info("Updating FalconAdmission Deployment: Container count changed", "old", len(existingDeployment.Spec.Template.Spec.Containers), "new", len(dep.Spec.Template.Spec.Containers))
			existingDeployment.Spec.Template.Spec.Containers = dep.Spec.Template.Spec.Containers
			updated = true
		} else {
			for i, container := range dep.Spec.Template.Spec.Containers {
				existingContainer := &existingDeployment.Spec.Template.Spec.Containers[i]

				if container.Name == "falcon-client" || container.Name == "falcon-watcher" {
					if !reflect.DeepEqual(container.Ports, existingContainer.Ports) {
						log.V(1).Info("Updating FalconAdmission Deployment: Container ports changed",
							"container", container.Name,
							"old", existingContainer.Ports,
							"new", container.Ports)
						existingContainer.Ports = container.Ports
						updated = true
					}
				}

				if !reflect.DeepEqual(container.Image, existingContainer.Image) {
					log.V(1).Info("Updating FalconAdmission Deployment: Container image changed", "container", container.Name, "old", existingContainer.Image, "new", container.Image)
					existingContainer.Image = container.Image
					updated = true
				}

				if !reflect.DeepEqual(container.ImagePullPolicy, existingContainer.ImagePullPolicy) {
					log.V(1).Info("Updating FalconAdmission Deployment: Container ImagePullPolicy changed",
						"container", container.Name,
						"old", existingContainer.ImagePullPolicy,
						"new", container.ImagePullPolicy)
					existingContainer.ImagePullPolicy = container.ImagePullPolicy
					updated = true
				}

				if !reflect.DeepEqual(container.Resources, existingContainer.Resources) {
					log.V(1).Info("Updating FalconAdmission Deployment: Container resources changed",
						"container", container.Name,
						"old", existingContainer.Resources,
						"new", container.Resources)
					existingContainer.Resources = container.Resources
					updated = true
				}

				if !reflect.DeepEqual(container.LivenessProbe.ProbeHandler.HTTPGet.Port, existingContainer.LivenessProbe.ProbeHandler.HTTPGet.Port) {
					log.V(1).Info("Updating FalconAdmission Deployment: Container LivenessProbe port changed",
						"container", container.Name,
						"old", existingContainer.LivenessProbe.ProbeHandler.HTTPGet.Port,
						"new", container.LivenessProbe.ProbeHandler.HTTPGet.Port)
					existingContainer.LivenessProbe.ProbeHandler.HTTPGet.Port = container.LivenessProbe.ProbeHandler.HTTPGet.Port
					updated = true
				}

				if !reflect.DeepEqual(container.StartupProbe.ProbeHandler.HTTPGet.Port, existingContainer.StartupProbe.ProbeHandler.HTTPGet.Port) {
					log.V(1).Info("Updating FalconAdmission Deployment: Container StartupProbe port changed",
						"container", container.Name,
						"old", existingContainer.StartupProbe.ProbeHandler.HTTPGet.Port,
						"new", container.StartupProbe.ProbeHandler.HTTPGet.Port)
					existingContainer.StartupProbe.ProbeHandler.HTTPGet.Port = container.StartupProbe.ProbeHandler.HTTPGet.Port
					updated = true
				}

				// The user's falconSecret credential env follows the spec, so moving to or from it takes effect.
				if env, changed := common.SyncEnvVars(existingContainer.Env, common.FalconSecretEnvOf(container.Env), common.FalconSecretEnvNames); changed {
					log.V(1).Info("Updating FalconAdmission Deployment: falconSecret credential env changed", "container", container.Name)
					existingContainer.Env = env
					updated = true
				}

				// Adds the sensitive Secret to Deployments created by older operator versions
				if !equality.Semantic.DeepEqual(container.EnvFrom, existingContainer.EnvFrom) {
					log.V(1).Info("Updating FalconAdmission Deployment: Container envFrom changed", "container", container.Name)
					existingContainer.EnvFrom = container.EnvFrom
					updated = true
				}

				// Merge existing proxy env vars with spec container env to preserve existing proxy envs
				specContainerEnvWithExistingProxy := common.MergeEnvVars(container.Env, existingContainer.Env, common.ProxyEnvNamesWithLowerCase())
				if !equality.Semantic.DeepEqual(specContainerEnvWithExistingProxy, existingContainer.Env) {
					log.V(1).Info(
						"Updating FalconAdmission Deployment: Environment variables changed",
						"container", container.Name,
						"oldEnv", existingContainer.Env,
						"newEnv", specContainerEnvWithExistingProxy,
					)
					existingContainer.Env = specContainerEnvWithExistingProxy
					updated = true
				}
			}
		}

		if len(proxy.ReadProxyVarsFromEnv()) > 0 {
			for i, container := range existingDeployment.Spec.Template.Spec.Containers {
				oldEnv := container.Env
				envAfterAppend := common.AppendUniqueEnvVars(container.Env, proxy.ReadProxyVarsFromEnv())
				finalEnv := common.UpdateEnvVars(envAfterAppend, proxy.ReadProxyVarsFromEnv())

				if !equality.Semantic.DeepEqual(oldEnv, finalEnv) {
					existingDeployment.Spec.Template.Spec.Containers[i].Env = finalEnv
					log.V(1).Info("Updating FalconAdmission Deployment Proxy Settings",
						"container", existingDeployment.Spec.Template.Spec.Containers[i].Name,
						"old", oldEnv,
						"new", finalEnv)
					updated = true
					log.Info("Updating FalconAdmission Deployment Proxy Settings")
				}
			}
		}

		mergedTolerations := dep.Spec.Template.Spec.Tolerations
		for _, existingTol := range existingDeployment.Spec.Template.Spec.Tolerations {
			found := false
			for _, specTol := range dep.Spec.Template.Spec.Tolerations {
				if existingTol.Key == specTol.Key && existingTol.Effect == specTol.Effect {
					found = true
					break
				}
			}

			if !found {
				mergedTolerations = append(mergedTolerations, existingTol)
			}
		}

		if !equality.Semantic.DeepEqual(existingDeployment.Spec.Template.Spec.Tolerations, mergedTolerations) {
			log.V(1).Info("Updating FalconAdmission Deployment: Tolerations changed",
				"old", existingDeployment.Spec.Template.Spec.Tolerations,
				"new", mergedTolerations)
			existingDeployment.Spec.Template.Spec.Tolerations = mergedTolerations
			updated = true
		}

		if updated {
			existingDeployment.SetGroupVersionKind(appsv1.SchemeGroupVersion.WithKind("Deployment"))
			if err := k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingDeployment); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		log.Error(err, "Failed to update FalconAdmission Deployment after retries")
		return err
	}

	return nil
}

func (r *FalconAdmissionReconciler) reconcileRegistrySecret(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) error {
	apiConfig, err := r.falconApiConfig(ctx, falconAdmission)
	if err != nil {
		return err
	}

	pulltoken, err := pulltoken.CrowdStrike(ctx, apiConfig)
	if err != nil {
		return fmt.Errorf("unable to get registry pull token: %v", err)
	}

	secretData := map[string][]byte{corev1.DockerConfigJsonKey: common.CleanDecodedBase64(pulltoken)}
	secret := assets.Secret(common.FalconPullSecretName, falconAdmission.Spec.InstallNamespace, "falcon-operator", secretData, corev1.SecretTypeDockerConfigJson)
	existingSecret := &corev1.Secret{}

	err = common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: common.FalconPullSecretName, Namespace: falconAdmission.Spec.InstallNamespace}, existingSecret)

	if err != nil && apierrors.IsNotFound(err) {
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, secret)
		if err != nil {
			return err
		}

		return nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission Registry Pull Secret")
		return err
	}

	if !reflect.DeepEqual(secret.Data, existingSecret.Data) {
		existingSecret.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
		err = k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingSecret)
		if err != nil {
			return err
		}
	}

	return nil
}

func (r *FalconAdmissionReconciler) reconcileImageStream(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (*imagev1.ImageStream, error) {
	const imageStreamName = "falcon-admission-controller"
	namespace := r.imageNamespace(falconAdmission)
	imageStream := assets.ImageStream(imageStreamName, namespace, common.FalconAdmissionController)
	existingImageStream := &imagev1.ImageStream{}

	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: imageStreamName, Namespace: namespace}, existingImageStream)
	if err != nil && apierrors.IsNotFound(err) {
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, imageStream)
		if err != nil {
			return imageStream, err
		}

		return imageStream, nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission ImageStream")
		return existingImageStream, err
	}

	if !reflect.DeepEqual(imageStream.Spec, existingImageStream.Spec) {
		existingImageStream.Spec = imageStream.Spec
		existingImageStream.SetGroupVersionKind(imagev1.SchemeGroupVersion.WithKind("ImageStream"))
		err = k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingImageStream)
		if err != nil {
			return existingImageStream, err
		}
	}

	return existingImageStream, nil
}

func (r *FalconAdmissionReconciler) reconcileNamespace(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) error {
	namespace := assets.Namespace(falconAdmission.Spec.InstallNamespace)
	namespace.ObjectMeta.Labels = common.CRLabels("namespace", falconAdmission.Spec.InstallNamespace, common.FalconAdmissionController)
	existingNamespace := &corev1.Namespace{}

	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: falconAdmission.Spec.InstallNamespace}, existingNamespace)
	if err != nil && apierrors.IsNotFound(err) {
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, namespace)
		if err != nil {
			return err
		}

		return nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission Namespace")
		return err
	}

	return nil
}

func (r *FalconAdmissionReconciler) admissionDeploymentUpdate(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) error {
	existingDeployment := &appsv1.Deployment{}
	configVersion := "falcon.config.version"
	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: falconAdmission.Name, Namespace: falconAdmission.Spec.InstallNamespace}, existingDeployment)
	if err != nil && apierrors.IsNotFound(err) {
		return err
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission Deployment")
		return err
	}

	_, ok := existingDeployment.Spec.Template.Annotations[configVersion]
	if ok {
		i, err := strconv.Atoi(existingDeployment.Spec.Template.Annotations[configVersion])
		if err != nil {
			return err
		}

		existingDeployment.Spec.Template.Annotations[configVersion] = strconv.Itoa(i + 1)
	} else {
		existingDeployment.Spec.Template.Annotations[configVersion] = "1"
	}

	log.Info("Rolling FalconAdmission Deployment due to non-deployment configuration change")
	existingDeployment.SetGroupVersionKind(appsv1.SchemeGroupVersion.WithKind("Deployment"))
	if err := k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingDeployment); err != nil {
		return err
	}

	return nil
}

func (r *FalconAdmissionReconciler) injectFalconSecretData(ctx context.Context, falconAdmission *falconv1alpha1.FalconAdmission, logger logr.Logger) error {
	logger.Info("injecting Falcon secret data into Spec.Falcon and Spec.FalconAPI - sensitive manifest values will be overwritten with values in k8s secret")

	return k8sutils.InjectFalconSecretData(ctx, r, falconAdmission)
}

// admissionDisabledNamespaces returns the de-duplicated list of namespaces the
// validating webhook ignores.
func admissionDisabledNamespaces(falconAdmission *falconv1alpha1.FalconAdmission, additional ...string) []string {
	disabledNamespaces := []string{}
	if falconAdmission.Spec.InstallNamespace != "" {
		disabledNamespaces = append(disabledNamespaces, falconAdmission.Spec.InstallNamespace)
	}
	disabledNamespaces = append(disabledNamespaces, common.DefaultDisabledNamespaces...)
	disabledNamespaces = append(disabledNamespaces, falconAdmission.Spec.AdmissionConfig.DisabledNamespaces.Namespaces...)
	disabledNamespaces = append(disabledNamespaces, additional...)

	unique := make([]string, 0, len(disabledNamespaces))
	seen := make(map[string]struct{}, len(disabledNamespaces))
	for _, ns := range disabledNamespaces {
		if _, ok := seen[ns]; ok {
			continue
		}
		seen[ns] = struct{}{}
		unique = append(unique, ns)
	}

	return unique
}

// prepareFalconSecret checks the user's falconSecret before anything is created from it. It returns the Secret's
// resourceVersion, and false when the reconcile must stop because the Secret cannot be used; the reason is then on the
// FalconAdmission as a Failed condition and a Warning event. Without falconSecret it does nothing.
func (r *FalconAdmissionReconciler) prepareFalconSecret(ctx context.Context, req ctrl.Request, falconAdmission *falconv1alpha1.FalconAdmission) (string, bool, error) {
	if !falconAdmission.Spec.FalconSecret.Enabled {
		return "", true, nil
	}
	log := log.FromContext(ctx)
	version, problem, err := k8sutils.CheckFalconSecret(ctx, r.Client, r.Reader, falconAdmission.Spec.FalconSecret, falconAdmission.Spec.InstallNamespace)
	if err != nil {
		return "", false, err
	}
	r.secretProblems.Warn(r.Recorder, falconAdmission, problem)
	if err := k8sutils.SetFalconSecretCondition(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status.Conditions,
		falconAdmission.GetGeneration(), problem); err != nil {
		return "", false, err
	}
	if problem != nil {
		log.Info("Not deploying the admission controller until the falconSecret problem is fixed", "reason", problem.Reason)
		return "", false, nil
	}
	// The user's Secret replaces the operator-owned one an earlier version created.
	if err := k8sutils.DeleteControlledSecret(ctx, r.Client, r.Reader, falconAdmission, falconAdmission.Name+"-config", falconAdmission.Spec.InstallNamespace); err != nil {
		return "", false, err
	}
	return version, true, nil
}
