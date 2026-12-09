package controllers

import (
	"context"
	"fmt"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// legacyConflict reports why FalconClusterGuard must not install yet, or "" when it can.
//
// These legacy states are unsafe to install over:
//   - The install namespace is owned by a Falcon resource, such as a FalconNodeSensor or FalconContainer, or by any
//     resource being deleted. Once the owner is gone, the garbage collector deletes the namespace and every
//     FalconClusterGuard workload in it.
//   - A FalconNodeSensor, FalconAdmission, or FalconImageAnalyzer exists; see legacyResource.
//   - An object FalconClusterGuard shares a name with is owned by a legacy resource; see sharedObjects.
func (r *FalconClusterGuardReconciler) legacyConflict(ctx context.Context, fcg *falconv1alpha1.FalconClusterGuard) (string, error) {
	ns := &corev1.Namespace{}
	nsFound := true
	if err := r.Reader.Get(ctx, types.NamespacedName{Name: fcg.Spec.InstallNamespace}, ns); apierrors.IsNotFound(err) {
		nsFound = false
	} else if err != nil {
		return "", fmt.Errorf("unable to get namespace %s: %w", fcg.Spec.InstallNamespace, err)
	} else if reason, err := r.ownerConflict(ctx, fcg, "namespace "+ns.Name, "", ns.OwnerReferences); err != nil || reason != "" {
		return reason, err
	}

	if reason, err := r.legacyResource(ctx); err != nil || reason != "" {
		return reason, err
	}

	for _, obj := range sharedObjects(fcg) {
		if obj.Namespace != "" && !nsFound {
			continue
		}
		if err := r.Reader.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return "", fmt.Errorf("unable to get %s %s: %w", obj.Kind, objectName(obj), err)
		}
		what := obj.Kind + " " + objectName(obj)
		if reason, err := r.ownerConflict(ctx, fcg, what, obj.Namespace, obj.OwnerReferences); err != nil || reason != "" {
			return reason, err
		}
	}
	return "", nil
}

// legacyResource reports a FalconNodeSensor, FalconAdmission, or FalconImageAnalyzer in the cluster, whatever the
// namespace and whichever FalconClusterGuard components are enabled. FalconClusterGuard replaces all three and is not
// compatible with any of them running alongside it. A FalconNodeSensor being deleted also runs node cleanup, which
// removes /opt/CrowdStrike on every node, a directory the FalconClusterGuard node sensor shares.
func (r *FalconClusterGuardReconciler) legacyResource(ctx context.Context) (string, error) {
	legacy := []struct {
		kind    string
		list    client.ObjectList
		waitFor string
	}{
		{"FalconNodeSensor", &falconv1alpha1.FalconNodeSensorList{}, "finish node cleanup"},
		{"FalconAdmission", &falconv1alpha1.FalconAdmissionList{}, "finish deleting"},
		{"FalconImageAnalyzer", &falconv1alpha1.FalconImageAnalyzerList{}, "finish deleting"},
	}
	for _, l := range legacy {
		if err := r.List(ctx, l.list); err != nil {
			return "", fmt.Errorf("unable to list %ss: %w", l.kind, err)
		}
		items, err := meta.ExtractList(l.list)
		if err != nil {
			return "", err
		}
		for _, item := range items {
			if obj := item.(client.Object); obj.GetDeletionTimestamp() != nil {
				return fmt.Sprintf("waiting for %s %s to %s", l.kind, obj.GetName(), l.waitFor), nil
			}
		}
		if len(items) > 0 {
			return fmt.Sprintf("FalconClusterGuard cannot run alongside %s %s; delete it", l.kind, items[0].(client.Object).GetName()), nil
		}
	}
	return "", nil
}

// sharedObjects returns the objects, in the install namespace or cluster-scoped, that FalconClusterGuard creates under
// the same name as a legacy resource, for the components that are enabled. FalconClusterGuard updates such an object
// in place without becoming its owner, so the garbage collector deletes it once the legacy owner is deleted, and
// FalconClusterGuard is not told.
func sharedObjects(fcg *falconv1alpha1.FalconClusterGuard) []*metav1.PartialObjectMetadata {
	ns := fcg.Spec.InstallNamespace
	object := func(gvk schema.GroupVersionKind, name string) *metav1.PartialObjectMetadata {
		obj := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
		obj.SetGroupVersionKind(gvk)
		return obj
	}

	var objs []*metav1.PartialObjectMetadata
	// Created by FalconNodeSensor under the name in its spec, which the migration copies.
	if pc := fcg.Spec.NodeSensor.PriorityClass; fcg.Spec.NodeSensor.IsEnabled() && fcg.Spec.NodeSensor.DeploysPriorityClass() {
		name := pc.Name
		if name == "" {
			name = common.ClusterGuardNodeSensorPriorityClassName
		}
		obj := object(schedulingv1.SchemeGroupVersion.WithKind("PriorityClass"), name)
		obj.Namespace = ""
		objs = append(objs, obj)
	}
	// Created by FalconNodeSensor, FalconAdmission, FalconImageAnalyzer and FalconContainer.
	if fcg.Spec.Registry.Type == falconv1alpha1.RegistryTypeFalconClusterGuardCrowdStrike {
		objs = append(objs, object(corev1.SchemeGroupVersion.WithKind("Secret"), common.FalconPullSecretName))
	}
	// Created by FalconAdmission.
	if fcg.Spec.ClusterGuardControllerConfig.IsEnabled() {
		objs = append(objs, object(corev1.SchemeGroupVersion.WithKind("ConfigMap"), common.FalconAdmissionClusterNameConfigMapName))
	}
	// Created by FalconImageAnalyzer.
	if fcg.Spec.ImageAnalyzer.IsEnabled() {
		objs = append(objs,
			object(appsv1.SchemeGroupVersion.WithKind("Deployment"), common.FCGImageAnalyzerDeploymentName),
			object(corev1.SchemeGroupVersion.WithKind("Service"), common.FalconImageAnalyzerAgentService))
	}
	return objs
}

// objectName returns namespace/name for a namespaced object and name for a cluster-scoped one.
func objectName(obj client.Object) string {
	if obj.GetNamespace() == "" {
		return obj.GetName()
	}
	return obj.GetNamespace() + "/" + obj.GetName()
}

// ownerConflict checks the owner references of what, the install namespace or an object in it. An owner is either
// cluster-scoped or in the same namespace as its dependent, so owners are looked up in namespace, which the API server
// ignores for a cluster-scoped kind; every Falcon resource is cluster-scoped.
//
// An owner that is deleted or being deleted always blocks, since the garbage collector is about to delete what. A live
// owner blocks only when it is a Falcon resource, which the migration to FalconClusterGuard deletes. Other live
// owners, such as a multi-tenancy controller that owns namespaces the user creates, are left alone, as are owners that
// cannot be read.
func (r *FalconClusterGuardReconciler) ownerConflict(ctx context.Context, fcg *falconv1alpha1.FalconClusterGuard, what, namespace string,
	refs []metav1.OwnerReference) (string, error) {
	for _, ref := range refs {
		if ref.UID == fcg.UID {
			continue
		}
		gvk := schema.FromAPIVersionAndKind(ref.APIVersion, ref.Kind)
		falconOwner := gvk.Group == falconv1alpha1.GroupVersion.Group
		owner := &metav1.PartialObjectMetadata{}
		owner.SetGroupVersionKind(gvk)
		err := r.Reader.Get(ctx, types.NamespacedName{Name: ref.Name, Namespace: namespace}, owner)
		switch {
		case apierrors.IsNotFound(err) || (err == nil && owner.UID != ref.UID):
			return fmt.Sprintf("waiting for %s to be garbage collected: its owner %s %s is deleted", what, ref.Kind, ref.Name), nil
		case meta.IsNoMatchError(err) || apierrors.IsForbidden(err):
			if falconOwner {
				return fmt.Sprintf("%s is owned by %s %s; set installNamespace to a different namespace", what, ref.Kind, ref.Name), nil
			}
		case err != nil:
			return "", fmt.Errorf("unable to get %s %s, the owner of %s: %w", ref.Kind, ref.Name, what, err)
		case owner.GetDeletionTimestamp() != nil:
			return fmt.Sprintf("waiting for %s %s, the owner of %s, to finish deleting", ref.Kind, ref.Name, what), nil
		case falconOwner:
			return fmt.Sprintf("%s is owned by %s %s; set installNamespace to a different namespace", what, ref.Kind, ref.Name), nil
		}
	}
	return "", nil
}
