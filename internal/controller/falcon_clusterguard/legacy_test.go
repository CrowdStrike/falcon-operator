package controllers

import (
	"context"
	"reflect"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestLegacyConflict(t *testing.T) {
	const namespace = "falcon-system"
	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-clusterguard", UID: "uid-fcg"},
		Spec:       falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: namespace},
	}
	fnsRef := func(uid types.UID) metav1.OwnerReference {
		return metav1.OwnerReference{APIVersion: falconv1alpha1.GroupVersion.String(), Kind: "FalconNodeSensor",
			Name: "falcon-node-sensor", UID: uid, Controller: ptr.To(true)}
	}
	ownedNamespace := func(refs ...metav1.OwnerReference) *corev1.Namespace {
		return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, OwnerReferences: refs}}
	}
	nodeSensor := func(deleting bool) *falconv1alpha1.FalconNodeSensor {
		fns := &falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "falcon-node-sensor", UID: "uid-fns"}}
		if deleting {
			fns.DeletionTimestamp = ptr.To(metav1.Now())
			fns.Finalizers = []string{common.FalconFinalizer}
		}
		return fns
	}
	container := &falconv1alpha1.FalconContainer{ObjectMeta: metav1.ObjectMeta{Name: "falcon-container-sensor", UID: "uid-fc"}}
	// A ClusterRole stands in for a cluster-scoped resource from another controller, such as a multi-tenancy tenant.
	tenantRef := metav1.OwnerReference{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "ClusterRole",
		Name: "tenant", UID: "uid-tenant", Controller: ptr.To(true)}
	tenant := func(deleting bool) *rbacv1.ClusterRole {
		cr := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "tenant", UID: "uid-tenant"}}
		if deleting {
			cr.DeletionTimestamp = ptr.To(metav1.Now())
			cr.Finalizers = []string{"example.com/tenant"}
		}
		return cr
	}
	containerRef := metav1.OwnerReference{APIVersion: falconv1alpha1.GroupVersion.String(), Kind: "FalconContainer",
		Name: container.Name, UID: container.UID, Controller: ptr.To(true)}
	forbidden := func(kind string) error {
		return apierrors.NewForbidden(schema.GroupResource{Resource: strings.ToLower(kind) + "s"}, "", nil)
	}
	falconRef := func(kind, name string, uid types.UID) metav1.OwnerReference {
		return metav1.OwnerReference{APIVersion: falconv1alpha1.GroupVersion.String(), Kind: kind, Name: name, UID: uid,
			Controller: ptr.To(true)}
	}
	imageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{ObjectMeta: metav1.ObjectMeta{Name: "falcon-image-analyzer", UID: "uid-fia"}}
	iarRef := falconRef("FalconImageAnalyzer", imageAnalyzer.Name, imageAnalyzer.UID)
	admission := &falconv1alpha1.FalconAdmission{ObjectMeta: metav1.ObjectMeta{Name: "falcon-kac", UID: "uid-fa",
		DeletionTimestamp: ptr.To(metav1.Now()), Finalizers: []string{"example.com/hold"}}}
	pullSecret := func(refs ...metav1.OwnerReference) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: common.FalconPullSecretName, Namespace: namespace, OwnerReferences: refs}}
	}
	crowdstrikeRegistry := func(spec *falconv1alpha1.FalconClusterGuardSpec) {
		spec.Registry.Type = falconv1alpha1.RegistryTypeFalconClusterGuardCrowdStrike
	}
	imageAnalyzerOn := func(spec *falconv1alpha1.FalconClusterGuardSpec) { spec.ImageAnalyzer.Enabled = ptr.To(true) }
	deployPriorityClass := func(name string) func(*falconv1alpha1.FalconClusterGuardSpec) {
		return func(spec *falconv1alpha1.FalconClusterGuardSpec) {
			spec.NodeSensor.PriorityClass = falconv1alpha1.FalconClusterGuardPriorityClassConfig{Deploy: ptr.To(true), Name: name}
		}
	}

	tests := []struct {
		name             string
		objs             []client.Object
		getErr           map[string]error // keyed by kind
		listErr          map[string]error // keyed by list type
		nodeSensorOff    bool
		spec             func(*falconv1alpha1.FalconClusterGuardSpec)
		wantReasonSubstr string
		wantErr          bool
	}{
		{name: "no namespace and no legacy resources"},
		{name: "namespace without owners", objs: []client.Object{ownedNamespace()}},
		{
			name: "namespace owned by this FalconClusterGuard",
			objs: []client.Object{ownedNamespace(metav1.OwnerReference{APIVersion: falconv1alpha1.GroupVersion.String(),
				Kind: "FalconClusterGuard", Name: fcg.Name, UID: fcg.UID, Controller: ptr.To(true)})},
		},
		{
			name:             "namespace owned by a FalconNodeSensor being deleted",
			objs:             []client.Object{ownedNamespace(fnsRef("uid-fns")), nodeSensor(true)},
			wantReasonSubstr: "waiting for FalconNodeSensor falcon-node-sensor, the owner of namespace falcon-system, to finish deleting",
		},
		{
			name:             "namespace owned by a deleted FalconNodeSensor",
			objs:             []client.Object{ownedNamespace(fnsRef("uid-fns"))},
			wantReasonSubstr: "waiting for namespace falcon-system to be garbage collected",
		},
		{
			name:             "namespace owned by a deleted FalconNodeSensor that was recreated",
			objs:             []client.Object{ownedNamespace(fnsRef("uid-old-fns")), nodeSensor(false)},
			wantReasonSubstr: "waiting for namespace falcon-system to be garbage collected",
		},
		{
			name:             "namespace owned by a live FalconContainer",
			objs:             []client.Object{ownedNamespace(containerRef), container},
			wantReasonSubstr: "namespace falcon-system is owned by FalconContainer falcon-container-sensor; set installNamespace",
		},
		{
			name:             "namespace owned by a FalconContainer that cannot be read",
			objs:             []client.Object{ownedNamespace(containerRef), container},
			getErr:           map[string]error{"FalconContainer": forbidden("FalconContainer")},
			wantReasonSubstr: "namespace falcon-system is owned by FalconContainer falcon-container-sensor; set installNamespace",
		},
		{
			name: "namespace owned by a live non-Falcon resource",
			objs: []client.Object{ownedNamespace(tenantRef), tenant(false)},
		},
		{
			name:             "namespace owned by a non-Falcon resource being deleted",
			objs:             []client.Object{ownedNamespace(tenantRef), tenant(true)},
			wantReasonSubstr: "waiting for ClusterRole tenant, the owner of namespace falcon-system, to finish deleting",
		},
		{
			name:             "namespace owned by a deleted non-Falcon resource",
			objs:             []client.Object{ownedNamespace(tenantRef)},
			wantReasonSubstr: "waiting for namespace falcon-system to be garbage collected",
		},
		{
			name:   "namespace owned by a non-Falcon resource that cannot be read",
			objs:   []client.Object{ownedNamespace(tenantRef), tenant(false)},
			getErr: map[string]error{"ClusterRole": forbidden("ClusterRole")},
		},
		{
			name: "namespace owned by an unknown kind",
			objs: []client.Object{ownedNamespace(metav1.OwnerReference{APIVersion: "example.com/v1", Kind: "Thing",
				Name: "thing", UID: "uid-thing"})},
			getErr: map[string]error{"Thing": &meta.NoKindMatchError{GroupKind: schema.GroupKind{Group: "example.com", Kind: "Thing"},
				SearchedVersions: []string{"v1"}}},
		},
		{
			name:    "namespace owner lookup fails",
			objs:    []client.Object{ownedNamespace(containerRef), container},
			getErr:  map[string]error{"FalconContainer": apierrors.NewServiceUnavailable("etcd unavailable")},
			wantErr: true,
		},
		{
			name:             "FalconNodeSensor in another namespace being deleted",
			objs:             []client.Object{nodeSensor(true)},
			wantReasonSubstr: "waiting for FalconNodeSensor falcon-node-sensor to finish node cleanup",
		},
		{
			name:             "live FalconNodeSensor",
			objs:             []client.Object{nodeSensor(false)},
			wantReasonSubstr: "FalconClusterGuard cannot run alongside FalconNodeSensor falcon-node-sensor; delete it",
		},
		{
			name:             "live FalconNodeSensor with the node sensor disabled",
			objs:             []client.Object{nodeSensor(false)},
			nodeSensorOff:    true,
			wantReasonSubstr: "FalconClusterGuard cannot run alongside FalconNodeSensor falcon-node-sensor; delete it",
		},
		{
			name:    "listing legacy resources fails",
			listErr: map[string]error{"FalconAdmissionList": apierrors.NewServiceUnavailable("etcd unavailable")},
			wantErr: true,
		},
		{
			name:             "pull secret owned by a deleted FalconImageAnalyzer",
			objs:             []client.Object{ownedNamespace(), pullSecret(iarRef)},
			spec:             crowdstrikeRegistry,
			wantReasonSubstr: "waiting for Secret falcon-system/crowdstrike-falcon-pull-secret to be garbage collected",
		},
		{
			name: "pull secret owned by a live FalconContainer",
			objs: []client.Object{ownedNamespace(), pullSecret(containerRef), container},
			spec: crowdstrikeRegistry,
			wantReasonSubstr: "Secret falcon-system/crowdstrike-falcon-pull-secret is owned by FalconContainer falcon-container-sensor; " +
				"set installNamespace",
		},
		{
			name: "pull secret owned by a deleted FalconImageAnalyzer with a private registry",
			objs: []client.Object{ownedNamespace(), pullSecret(iarRef)},
		},
		{
			name: "pull secret without an owner",
			objs: []client.Object{ownedNamespace(), pullSecret()},
			spec: crowdstrikeRegistry,
		},
		{
			name: "pull secret owned by this FalconClusterGuard",
			objs: []client.Object{ownedNamespace(), pullSecret(falconRef("FalconClusterGuard", fcg.Name, fcg.UID))},
			spec: crowdstrikeRegistry,
		},
		{
			// An owner can be in the same namespace as its dependent, such as a controller that syncs the secret.
			name: "pull secret owned by a live namespaced resource",
			objs: []client.Object{ownedNamespace(), pullSecret(metav1.OwnerReference{APIVersion: "v1", Kind: "ConfigMap",
				Name: "secret-sync", UID: "uid-sync"}),
				&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "secret-sync", Namespace: namespace, UID: "uid-sync"}}},
			spec: crowdstrikeRegistry,
		},
		{
			name:    "shared object lookup fails",
			objs:    []client.Object{ownedNamespace(), pullSecret()},
			spec:    crowdstrikeRegistry,
			getErr:  map[string]error{"Secret": apierrors.NewServiceUnavailable("etcd unavailable")},
			wantErr: true,
		},
		{
			name: "image analyzer Deployment owned by a deleted FalconImageAnalyzer",
			objs: []client.Object{ownedNamespace(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
				Name: common.FCGImageAnalyzerDeploymentName, Namespace: namespace, OwnerReferences: []metav1.OwnerReference{iarRef}}}},
			spec:             imageAnalyzerOn,
			wantReasonSubstr: "waiting for Deployment falcon-system/falcon-image-analyzer to be garbage collected",
		},
		{
			name: "image analyzer Deployment owned by a deleted FalconImageAnalyzer with the image analyzer disabled",
			objs: []client.Object{ownedNamespace(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
				Name: common.FCGImageAnalyzerDeploymentName, Namespace: namespace, OwnerReferences: []metav1.OwnerReference{iarRef}}}},
		},
		{
			name:             "live FalconImageAnalyzer with the image analyzer enabled",
			objs:             []client.Object{imageAnalyzer},
			spec:             imageAnalyzerOn,
			wantReasonSubstr: "FalconClusterGuard cannot run alongside FalconImageAnalyzer falcon-image-analyzer; delete it",
		},
		{
			name:             "live FalconImageAnalyzer with the image analyzer disabled",
			objs:             []client.Object{imageAnalyzer},
			wantReasonSubstr: "FalconClusterGuard cannot run alongside FalconImageAnalyzer falcon-image-analyzer; delete it",
		},
		{
			name: "FalconImageAnalyzer being deleted",
			objs: []client.Object{&falconv1alpha1.FalconImageAnalyzer{ObjectMeta: metav1.ObjectMeta{Name: imageAnalyzer.Name,
				UID: imageAnalyzer.UID, DeletionTimestamp: ptr.To(metav1.Now()), Finalizers: []string{"example.com/hold"}}}},
			wantReasonSubstr: "waiting for FalconImageAnalyzer falcon-image-analyzer to finish deleting",
		},
		{
			name:             "live FalconAdmission",
			objs:             []client.Object{&falconv1alpha1.FalconAdmission{ObjectMeta: metav1.ObjectMeta{Name: "falcon-kac", UID: "uid-fa"}}},
			wantReasonSubstr: "FalconClusterGuard cannot run alongside FalconAdmission falcon-kac; delete it",
		},
		{
			name: "live FalconAdmission with the controller disabled",
			objs: []client.Object{&falconv1alpha1.FalconAdmission{ObjectMeta: metav1.ObjectMeta{Name: "falcon-kac", UID: "uid-fa"}}},
			spec: func(spec *falconv1alpha1.FalconClusterGuardSpec) {
				spec.ClusterGuardControllerConfig.DisableClusterGuardController = falconv1alpha1.DisableClusterGuardControllerAck
			},
			wantReasonSubstr: "FalconClusterGuard cannot run alongside FalconAdmission falcon-kac; delete it",
		},
		{
			name:             "FalconAdmission being deleted",
			objs:             []client.Object{admission},
			wantReasonSubstr: "waiting for FalconAdmission falcon-kac to finish deleting",
		},
		{
			// The PriorityClass is cluster-scoped, so it is checked even when the install namespace does not exist.
			name: "PriorityClass owned by a deleted FalconNodeSensor",
			objs: []client.Object{&schedulingv1.PriorityClass{ObjectMeta: metav1.ObjectMeta{Name: "custom-pc",
				OwnerReferences: []metav1.OwnerReference{fnsRef("uid-fns")}}}},
			spec:             deployPriorityClass("custom-pc"),
			wantReasonSubstr: "waiting for PriorityClass custom-pc to be garbage collected: its owner FalconNodeSensor falcon-node-sensor is deleted",
		},
		{
			name: "PriorityClass owned by a deleted FalconNodeSensor without deploy",
			objs: []client.Object{&schedulingv1.PriorityClass{ObjectMeta: metav1.ObjectMeta{Name: "custom-pc",
				OwnerReferences: []metav1.OwnerReference{fnsRef("uid-fns")}}}},
			spec: func(spec *falconv1alpha1.FalconClusterGuardSpec) { spec.NodeSensor.PriorityClass.Name = "custom-pc" },
		},
		{
			name: "PriorityClass owned by a deleted FalconNodeSensor with the node sensor disabled",
			objs: []client.Object{&schedulingv1.PriorityClass{ObjectMeta: metav1.ObjectMeta{Name: "custom-pc",
				OwnerReferences: []metav1.OwnerReference{fnsRef("uid-fns")}}}},
			nodeSensorOff: true,
			spec:          deployPriorityClass("custom-pc"),
		},
		{
			name: "default PriorityClass owned by a deleted resource",
			objs: []client.Object{&schedulingv1.PriorityClass{ObjectMeta: metav1.ObjectMeta{
				Name: common.ClusterGuardNodeSensorPriorityClassName, OwnerReferences: []metav1.OwnerReference{fnsRef("uid-fns")}}}},
			spec: deployPriorityClass(""),
			wantReasonSubstr: "waiting for PriorityClass " + common.ClusterGuardNodeSensorPriorityClassName +
				" to be garbage collected",
		},
		{
			name: "cluster name ConfigMap owned by a deleted FalconAdmission",
			objs: []client.Object{ownedNamespace(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name: common.FalconAdmissionClusterNameConfigMapName, Namespace: namespace,
				OwnerReferences: []metav1.OwnerReference{falconRef("FalconAdmission", admission.Name, admission.UID)}}}},
			wantReasonSubstr: "waiting for ConfigMap falcon-system/falcon-kac-meta to be garbage collected",
		},
		{
			name: "cluster name ConfigMap owned by a deleted FalconAdmission with the controller disabled",
			objs: []client.Object{ownedNamespace(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name: common.FalconAdmissionClusterNameConfigMapName, Namespace: namespace,
				OwnerReferences: []metav1.OwnerReference{falconRef("FalconAdmission", admission.Name, admission.UID)}}}},
			spec: func(spec *falconv1alpha1.FalconClusterGuardSpec) {
				spec.ClusterGuardControllerConfig.DisableClusterGuardController = falconv1alpha1.DisableClusterGuardControllerAck
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			_ = clientgoscheme.AddToScheme(scheme)
			_ = falconv1alpha1.AddToScheme(scheme)
			// The fake client reports an unregistered kind as not found, where the API server reports no match, and it
			// has no RBAC, so both come from getErr. It also keeps the namespace of a cluster-scoped Get, which the API
			// server ignores.
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tt.objs...).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					gvk := obj.GetObjectKind().GroupVersionKind()
					if err := tt.getErr[gvk.Kind]; err != nil {
						return err
					}
					if gvk.Group == falconv1alpha1.GroupVersion.Group || gvk.Kind == "ClusterRole" {
						key.Namespace = ""
					}
					return c.Get(ctx, key, obj, opts...)
				},
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if err := tt.listErr[reflect.TypeOf(list).Elem().Name()]; err != nil {
						return err
					}
					return c.List(ctx, list, opts...)
				},
			}).Build()
			r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme, log: logr.Discard()}

			fcg := fcg.DeepCopy()
			if tt.nodeSensorOff {
				fcg.Spec.NodeSensor.Enabled = ptr.To(false)
			}
			if tt.spec != nil {
				tt.spec(&fcg.Spec)
			}
			reason, err := r.legacyConflict(context.Background(), fcg)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("legacyConflict() = %q, want an error", reason)
				}
				return
			}
			if err != nil {
				t.Fatalf("legacyConflict() error: %v", err)
			}
			if tt.wantReasonSubstr == "" && reason != "" {
				t.Errorf("legacyConflict() = %q, want no conflict", reason)
			}
			if !strings.Contains(reason, tt.wantReasonSubstr) {
				t.Errorf("legacyConflict() = %q, want it to contain %q", reason, tt.wantReasonSubstr)
			}
		})
	}
}

// TestReconcile_WaitsForLegacyNodeSensor checks that FalconClusterGuard creates nothing while a FalconNodeSensor is
// still running node cleanup: that cleanup removes /opt/CrowdStrike, and the FalconNodeSensor owns the namespace.
func TestReconcile_WaitsForLegacyNodeSensor(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	const namespace = "falcon-system"

	fns := &falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "falcon-node-sensor", UID: "uid-fns",
		Finalizers: []string{common.FalconFinalizer}, DeletionTimestamp: ptr.To(metav1.Now())}}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, OwnerReferences: []metav1.OwnerReference{{
		APIVersion: falconv1alpha1.GroupVersion.String(), Kind: "FalconNodeSensor", Name: fns.Name, UID: fns.UID, Controller: ptr.To(true),
	}}}}
	// No CID or Falcon API credentials: a reconcile that got past the gate would fail resolving the CID.
	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-clusterguard", UID: "uid-fcg"},
		Spec:       falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: namespace},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fcg, fns, ns).WithStatusSubresource(fcg).Build()
	r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: fcg.Name}}

	result, err := r.Reconcile(ctx, req)
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	if result.RequeueAfter != legacyConflictRequeue {
		t.Errorf("Reconcile() RequeueAfter = %v, want %v", result.RequeueAfter, legacyConflictRequeue)
	}

	got := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(ctx, req.NamespacedName, got); err != nil {
		t.Fatal(err)
	}
	success := meta.FindStatusCondition(got.Status.Conditions, falconv1alpha1.ConditionSuccess)
	if success == nil || success.Status != metav1.ConditionFalse || !strings.Contains(success.Message, "FalconNodeSensor falcon-node-sensor") {
		t.Errorf("Success condition = %+v, want False naming the FalconNodeSensor", success)
	}
	if len(got.Finalizers) != 0 {
		t.Errorf("expected no finalizer while waiting, got %v", got.Finalizers)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: namespace}, ns); err != nil {
		t.Fatal(err)
	}
	if len(ns.OwnerReferences) != 1 || ns.OwnerReferences[0].UID != fns.UID {
		t.Errorf("namespace owner references changed: %+v", ns.OwnerReferences)
	}
}
