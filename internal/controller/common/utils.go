package common

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

// Reconciler is the minimal interface required for common controller operations.
type Reconciler interface {
	client.Client
	GetK8sReader() client.Reader
	GetScheme() *runtime.Scheme
	GetLog() logr.Logger
}

var ErrNoWebhookServicePodReady = errors.New("no webhook service pod found in a Ready state")

func Create(r client.Client, sch *runtime.Scheme, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, obj runtime.Object) error {
	switch o := obj.(type) {
	case client.Object:
		name := o.GetName()
		namespace := o.GetNamespace()
		gvk := o.GetObjectKind().GroupVersionKind()
		fgvk := falconObject.GetObjectKind().GroupVersionKind()
		condType := fmt.Sprintf("%sReady", strings.ToUpper(gvk.Kind[:1])+gvk.Kind[1:])

		err := ctrl.SetControllerReference(falconObject, o, sch)
		if err != nil {
			log.Error(err, fmt.Sprintf("unable to set controller reference for %s %s", fgvk.Kind, gvk.Kind))
			return err
		}

		log.Info(logMessage("Creating a new", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)
		err = r.Create(ctx, o)
		if err != nil {
			log.Error(err, logMessage("Failed to create", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)

			if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
				metav1.Condition{
					Status:             metav1.ConditionFalse,
					Reason:             falconv1alpha1.ReasonInstallFailed,
					Type:               condType,
					Message:            fmt.Sprintf("%s %s creation has failed", fgvk.Kind, gvk.Kind),
					ObservedGeneration: falconObject.GetGeneration(),
				}); err != nil {
				return err
			}

			return err
		}

		if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
			metav1.Condition{
				Status:             metav1.ConditionTrue,
				Reason:             falconv1alpha1.ReasonInstallSucceeded,
				Type:               condType,
				Message:            fmt.Sprintf("%s %s has been successfully created", fgvk.Kind, gvk.Kind),
				ObservedGeneration: falconObject.GetGeneration(),
			}); err != nil {
			return err
		}

		return nil
	default:
		return fmt.Errorf("unrecognized kubernetes object type: %T", obj)
	}
}

func Update(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, obj runtime.Object) error {
	switch o := obj.(type) {
	case client.Object:
		name := o.GetName()
		namespace := o.GetNamespace()
		gvk := o.GetObjectKind().GroupVersionKind()
		fgvk := falconObject.GetObjectKind().GroupVersionKind()
		condType := fmt.Sprintf("%sReady", strings.ToUpper(gvk.Kind[:1])+gvk.Kind[1:])

		log.Info(logMessage("Updating", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)
		err := r.Update(ctx, o)
		if err != nil {
			log.Error(err, logMessage("Failed to update", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)

			if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
				metav1.Condition{
					Status:             metav1.ConditionFalse,
					Reason:             falconv1alpha1.ReasonUpdateFailed,
					Type:               condType,
					Message:            fmt.Sprintf("%s %s update has failed", fgvk.Kind, gvk.Kind),
					ObservedGeneration: falconObject.GetGeneration(),
				}); err != nil {
				return err
			}

			return err
		}

		if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
			metav1.Condition{
				Status:             metav1.ConditionTrue,
				Reason:             falconv1alpha1.ReasonUpdateSucceeded,
				Type:               condType,
				Message:            fmt.Sprintf("%s %s has been successfully updated", fgvk.Kind, gvk.Kind),
				ObservedGeneration: falconObject.GetGeneration(),
			}); err != nil {
			return err
		}

		return nil
	default:
		return fmt.Errorf("unrecognized kubernetes object type: %T", obj)
	}
}

// Patch applies a patch to obj using the provided patch strategy, logging and updating status conditions.
func Patch(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, obj client.Object, patch client.Patch) error {
	name := obj.GetName()
	namespace := obj.GetNamespace()
	gvk := obj.GetObjectKind().GroupVersionKind()
	fgvk := falconObject.GetObjectKind().GroupVersionKind()
	condType := fmt.Sprintf("%sReady", strings.ToUpper(gvk.Kind[:1])+gvk.Kind[1:])

	log.Info(logMessage("Patching", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)
	err := r.Patch(ctx, obj, patch)
	if err != nil {
		log.Error(err, logMessage("Failed to patch", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)

		if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
			metav1.Condition{
				Status:             metav1.ConditionFalse,
				Reason:             falconv1alpha1.ReasonUpdateFailed,
				Type:               condType,
				Message:            fmt.Sprintf("%s %s patch has failed", fgvk.Kind, gvk.Kind),
				ObservedGeneration: falconObject.GetGeneration(),
			}); err != nil {
			return err
		}

		return err
	}

	if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
		metav1.Condition{
			Status:             metav1.ConditionTrue,
			Reason:             falconv1alpha1.ReasonUpdateSucceeded,
			Type:               condType,
			Message:            fmt.Sprintf("%s %s has been successfully patched", fgvk.Kind, gvk.Kind),
			ObservedGeneration: falconObject.GetGeneration(),
		}); err != nil {
		return err
	}

	return nil
}

func Delete(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, obj runtime.Object) error {
	switch o := obj.(type) {
	case client.Object:
		name := o.GetName()
		namespace := o.GetNamespace()
		gvk := o.GetObjectKind().GroupVersionKind()
		fgvk := falconObject.GetObjectKind().GroupVersionKind()
		condType := fmt.Sprintf("%sReady", strings.ToUpper(gvk.Kind[:1])+gvk.Kind[1:])

		log.Info(logMessage("Deleting", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)
		err := r.Delete(ctx, o)
		if err != nil {
			log.Error(err, logMessage("Failed to delete", fgvk.Kind, gvk.Kind), oLogMessage(gvk.Kind, "Name"), name, oLogMessage(gvk.Kind, "Namespace"), namespace)

			if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
				metav1.Condition{
					Status:             metav1.ConditionFalse,
					Reason:             falconv1alpha1.ReasonDeleteFailed,
					Type:               condType,
					Message:            fmt.Sprintf("%s %s deletion has failed", fgvk.Kind, gvk.Kind),
					ObservedGeneration: falconObject.GetGeneration(),
				}); err != nil {
				return err
			}

			return err
		}

		if err := ConditionsUpdate(r, ctx, req, log, falconObject, falconStatus,
			metav1.Condition{
				Status:             metav1.ConditionTrue,
				Reason:             falconv1alpha1.ReasonDeleteSucceeded,
				Type:               condType,
				Message:            fmt.Sprintf("%s %s has been successfully deleted", fgvk.Kind, gvk.Kind),
				ObservedGeneration: falconObject.GetGeneration(),
			}); err != nil {
			return err
		}

		return nil
	default:
		return fmt.Errorf("unrecognized kubernetes object type: %T", obj)
	}
}

// ConditionsUpdate updates the Falcon Object CR conditions when the condition status changes
func ConditionsUpdate(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, falconCondition metav1.Condition) error {
	if meta.IsStatusConditionPresentAndEqual(falconStatus.Conditions, falconCondition.Type, falconCondition.Status) {
		return nil
	}
	return conditionWrite(r, ctx, req, log, falconObject, falconStatus, falconCondition)
}

// ConditionsSet is like ConditionsUpdate, but also rewrites a condition whose status is unchanged, so a condition that
// stays False keeps reporting the current cause. Like ConditionsUpdate, it re-fetches falconObject before writing,
// which discards unsaved changes to it and can bring in a newer generation.
func ConditionsSet(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, falconCondition metav1.Condition) error {
	if c := meta.FindStatusCondition(falconStatus.Conditions, falconCondition.Type); c != nil &&
		c.Status == falconCondition.Status && c.Reason == falconCondition.Reason &&
		c.Message == falconCondition.Message && c.ObservedGeneration == falconCondition.ObservedGeneration {
		return nil
	}
	return conditionWrite(r, ctx, req, log, falconObject, falconStatus, falconCondition)
}

func conditionWrite(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, falconCondition metav1.Condition) error {
	fgvk := falconObject.GetObjectKind().GroupVersionKind()

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		// Re-fetch the Custom Resource before update the status
		// so that we have the latest state of the resource on the cluster and we will avoid
		// raise the issue "the object has been modified, please apply
		// your changes to the latest version and try again" which would re-trigger the reconciliation
		err := r.Get(ctx, req.NamespacedName, falconObject)
		if err != nil {
			log.Error(err, fmt.Sprintf("Failed to re-fetch %s for status update", fgvk.Kind))
			return err
		}

		// The following implementation will update the status
		meta.SetStatusCondition(&falconStatus.Conditions, falconCondition)
		return r.Status().Update(ctx, falconObject)
	})
	if err != nil {
		log.Error(err, fmt.Sprintf("Failed to update %s status", fgvk.Kind))
		return err
	}

	return nil
}

// ConditionsRemove removes the condition of the given type from the CR status if it is present.
func ConditionsRemove(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object, falconStatus *falconv1alpha1.FalconCRStatus, condType string) error {
	if meta.FindStatusCondition(falconStatus.Conditions, condType) == nil {
		return nil
	}
	fgvk := falconObject.GetObjectKind().GroupVersionKind()

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := r.Get(ctx, req.NamespacedName, falconObject); err != nil {
			log.Error(err, fmt.Sprintf("Failed to re-fetch %s for status update", fgvk.Kind))
			return err
		}
		if !meta.RemoveStatusCondition(&falconStatus.Conditions, condType) {
			return nil
		}
		return r.Status().Update(ctx, falconObject)
	})
	if err != nil {
		log.Error(err, fmt.Sprintf("Failed to update %s status", fgvk.Kind))
		return err
	}
	return nil
}

func CheckRunningPodLabels(r client.Reader, ctx context.Context, namespace string, matchingLabels client.MatchingLabels) (bool, error) {
	podList := &corev1.PodList{}

	listOpts := []client.ListOption{
		client.InNamespace(namespace),
	}

	if err := r.List(ctx, podList, listOpts...); err != nil {
		return false, fmt.Errorf("unable to list pods: %v", err)
	}

	for _, pod := range podList.Items {
		if pod.ObjectMeta.Labels != nil {
			for k, v := range matchingLabels {
				if pod.ObjectMeta.Labels[k] != v {
					return false, nil
				}
			}
		}
	}

	return true, nil
}

func GetReadyPod(r client.Reader, ctx context.Context, namespace string, matchingLabels client.MatchingLabels) (*corev1.Pod, error) {
	podList := &corev1.PodList{}
	listOpts := []client.ListOption{
		client.InNamespace(namespace),
		matchingLabels,
	}

	if err := r.List(ctx, podList, listOpts...); err != nil {
		return nil, fmt.Errorf("unable to list pods: %v", err)
	}

	for _, pod := range podList.Items {
		for _, cond := range pod.Status.Conditions {
			if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
				return &pod, nil
			}
		}
	}

	return &corev1.Pod{}, ErrNoWebhookServicePodReady
}

func GetDeployment(r client.Client, ctx context.Context, namespace string, matchingLabels client.MatchingLabels) (*appsv1.Deployment, error) {
	depList := &appsv1.DeploymentList{}
	listOpts := []client.ListOption{
		client.InNamespace(namespace),
		matchingLabels,
	}

	if err := r.List(ctx, depList, listOpts...); err != nil {
		return nil, fmt.Errorf("unable to list deployments: %v", err)
	}

	return &depList.Items[0], nil
}

func GetRunningFalconNS(r client.Reader, ctx context.Context) ([]string, error) {
	podList := &corev1.PodList{}
	falconNamespaces := []string{}
	listOpts := []client.ListOption{
		client.MatchingLabels{"crowdstrike.com/provider": "crowdstrike"},
	}

	if err := r.List(ctx, podList, listOpts...); err != nil {
		return []string{}, fmt.Errorf("unable to list pods: %v", err)
	}

	for _, pod := range podList.Items {
		if !slices.Contains(falconNamespaces, pod.GetNamespace()) {
			falconNamespaces = append(falconNamespaces, pod.GetNamespace())
		}
	}

	slices.Sort(falconNamespaces)

	return falconNamespaces, nil
}

func GetOpenShiftNamespaceNamesSort(ctx context.Context, cli client.Reader) ([]string, error) {
	nsList := []string{}
	ns := &corev1.NamespaceList{}
	err := cli.List(ctx, ns)
	if err != nil {
		return []string{}, err
	}

	for _, i := range ns.Items {
		if strings.Contains(i.Name, "openshift") && !slices.Contains(nsList, i.Name) {
			nsList = append(nsList, i.Name)
		}
	}

	sort.Slice(nsList, func(i, j int) bool { return nsList[i] < nsList[j] })
	return nsList, nil
}

func NewReconcileTrigger(c controller.Controller) (func(client.Object), error) {
	channel := make(chan event.GenericEvent)

	eventHandler := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return []reconcile.Request{
			{NamespacedName: types.NamespacedName{
				Name:      obj.GetName(),
				Namespace: obj.GetNamespace(),
			}},
		}
	})

	channelSource := source.Channel(channel, eventHandler)

	// Watch using the channel source
	err := c.Watch(channelSource)

	if err != nil {
		return nil, err
	}

	return func(obj client.Object) {
		channel <- event.GenericEvent{Object: obj}
	}, nil
}

func oLogMessage(kind, obj string) string {
	return fmt.Sprintf("%s.%s", kind, obj)
}

func logMessage(msg, falconKind, kind string) string {
	return fmt.Sprintf("%s %s %s", msg, falconKind, kind)
}

func IsInitPodCrashLooping(pod *corev1.Pod) bool {
	for _, containerStatus := range pod.Status.InitContainerStatuses {
		if containerStatus.State.Waiting != nil &&
			containerStatus.State.Waiting.Reason == "CrashLoopBackOff" {
			return true
		}
	}
	return false
}

// GetOrCreate fetches an existing resource into existing. If not found, creates desired and returns (false, nil).
// Returns (true, nil) when the resource already exists. On other errors returns (false, err).
func GetOrCreate(ctx context.Context, r Reconciler, req ctrl.Request, owner client.Object, status *falconv1alpha1.FalconCRStatus, desired, existing client.Object, key types.NamespacedName, errMsg string) (bool, error) {
	if err := pkgcommon.GetNamespacedObject(ctx, r, r.GetK8sReader(), key, existing); err != nil {
		if apierrors.IsNotFound(err) {
			return false, Create(r, r.GetScheme(), ctx, req, r.GetLog(), owner, status, desired)
		}
		r.GetLog().Error(err, errMsg)
		return false, err
	}
	return true, nil
}

// PreserveOpenShiftPullSecrets appends OpenShift-managed image pull secrets found on the existing
// ServiceAccount to the desired list. OpenShift automatically adds secrets with the patterns
// <serviceaccount-name>-dockercfg-<random> (legacy) and <serviceaccount-name>-dockerconfigjson-<random>;
// removing them causes OpenShift to re-add them, resulting in an endless update loop.
func PreserveOpenShiftPullSecrets(desired, existing []corev1.LocalObjectReference) []corev1.LocalObjectReference {
	merged := slices.Clone(desired)
	for _, s := range existing {
		if !strings.Contains(s.Name, "-dockercfg-") && !strings.Contains(s.Name, "-dockerconfigjson-") {
			continue
		}
		if !slices.Contains(merged, s) {
			merged = append(merged, s)
		}
	}
	return merged
}

// ReconcileNamespace ensures the given namespace exists, creating it if necessary. A created namespace carries the
// crowdstrike.com labels for component, which put it in the manager cache.
func ReconcileNamespace(ctx context.Context, r Reconciler, req ctrl.Request, owner client.Object, status *falconv1alpha1.FalconCRStatus, namespace, component string) error {
	ns := assets.Namespace(namespace)
	ns.Labels = pkgcommon.CRLabels("namespace", namespace, component)
	existing := &corev1.Namespace{}
	if err := pkgcommon.GetNamespacedObject(ctx, r, r.GetK8sReader(), types.NamespacedName{Name: namespace}, existing); err != nil {
		if apierrors.IsNotFound(err) {
			return Create(r, r.GetScheme(), ctx, req, r.GetLog(), owner, status, ns)
		}
		ownerKind := owner.GetObjectKind().GroupVersionKind().Kind
		r.GetLog().Error(err, "Failed to get Namespace", "owner", owner.GetName(), "ownerKind", ownerKind, "namespace", namespace)
		return err
	}
	if existing.DeletionTimestamp != nil {
		return fmt.Errorf("namespace %s is terminating, waiting for deletion to complete", namespace)
	}
	return nil
}
