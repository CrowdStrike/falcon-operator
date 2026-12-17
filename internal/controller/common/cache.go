package common

import (
	"reflect"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	arv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// CacheObjects returns the label selectors that limit what the manager caches. An object that does not match the
// selector for its kind is never cached: Owns watches on that kind never see it, and Gets fall back to the API reader.
func CacheObjects() map[client.Object]cache.ByObject {
	provider := labels.SelectorFromSet(labels.Set{pkgcommon.FalconProviderKey: pkgcommon.FalconProviderValue})
	return map[client.Object]cache.ByObject{
		&falconv1alpha1.FalconAdmission{}:    {},
		&falconv1alpha1.FalconNodeSensor{}:   {},
		&falconv1alpha1.FalconContainer{}:    {},
		&falconv1alpha1.FalconDeployment{}:   {},
		&falconv1alpha1.FalconClusterGuard{}: {},
		&schedulingv1.PriorityClass{}: {
			Label: labels.SelectorFromSet(labels.Set{pkgcommon.FalconComponentKey: pkgcommon.FalconKernelSensor}),
		},
		&corev1.Service{}:       {Label: provider},
		&corev1.ResourceQuota{}: {Label: provider},
		&appsv1.Deployment{}:    {Label: provider},
		&corev1.ConfigMap{}:     {Label: provider},
		&appsv1.DaemonSet{}:     {Label: provider},
		&arv1.MutatingWebhookConfiguration{}: {
			Label: labels.SelectorFromSet(labels.Set{pkgcommon.FalconComponentKey: pkgcommon.FalconSidecarSensor}),
		},
		&arv1.ValidatingWebhookConfiguration{}: {Label: provider},
		&corev1.Namespace{}: {
			Label: labels.SelectorFromSet(labels.Set{pkgcommon.FalconInstanceNameKey: "namespace"}),
		},
		&corev1.Secret{}: {
			Label: labels.SelectorFromSet(labels.Set{pkgcommon.FalconInstanceNameKey: "secret"}),
		},
		&rbacv1.ClusterRoleBinding{}: {
			Label: labels.SelectorFromSet(labels.Set{pkgcommon.FalconInstanceNameKey: "clusterrolebinding"}),
		},
		&rbacv1.RoleBinding{}: {
			Label: labels.SelectorFromSet(labels.Set{pkgcommon.FalconInstanceNameKey: "rolebinding"}),
		},
		&corev1.ServiceAccount{}: {
			Label: labels.SelectorFromSet(labels.Set{pkgcommon.FalconInstanceNameKey: "serviceaccount"}),
		},
	}
}

// CertManagerCacheObjects returns the cache selectors for the cert-manager kinds the FalconClusterGuard reconciler
// owns. Add them to the manager cache only when cert-manager is installed: a ByObject entry whose CRD is missing
// fails manager start, which would stop every controller.
func CertManagerCacheObjects() map[client.Object]cache.ByObject {
	provider := labels.SelectorFromSet(labels.Set{pkgcommon.FalconProviderKey: pkgcommon.FalconProviderValue})
	return map[client.Object]cache.ByObject{
		&certv1.Certificate{}: {Label: provider},
		&certv1.Issuer{}:      {Label: provider},
	}
}

// IsCached reports whether the manager cache holds obj. Kinds without an entry in CacheObjects or
// CertManagerCacheObjects are cached in full.
func IsCached(obj client.Object) bool {
	for _, objs := range []map[client.Object]cache.ByObject{CacheObjects(), CertManagerCacheObjects()} {
		for kind, by := range objs {
			if reflect.TypeOf(kind) == reflect.TypeOf(obj) {
				return by.Label == nil || by.Label.Matches(labels.Set(obj.GetLabels()))
			}
		}
	}
	return true
}
