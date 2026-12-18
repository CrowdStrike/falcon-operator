package clusterguard_controller

import (
	"context"
	"errors"
	"slices"
	"testing"

	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestReconcileDeploymentUpdatesPortArgs(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}

	a.cfg.ClusterGuardControllerConfig.ContainerPort = ptr.To(int32(5443))
	a.cfg.ClusterGuardControllerConfig.WatcherPort = ptr.To(int32(5080))
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}

	dep := &appsv1.Deployment{}
	key := types.NamespacedName{Name: pkgcommon.ClusterGuardControllerDeploymentName, Namespace: testNamespace}
	if err := r.Get(ctx, key, dep); err != nil {
		t.Fatal(err)
	}
	for container, arg := range map[string]string{"falcon-client": "-port=5443", "falcon-watcher": "-http-port=5080"} {
		i := slices.IndexFunc(dep.Spec.Template.Spec.Containers, func(c corev1.Container) bool { return c.Name == container })
		if i < 0 {
			t.Fatalf("no %s container", container)
		}
		if args := dep.Spec.Template.Spec.Containers[i].Args; !slices.Contains(args, arg) {
			t.Errorf("%s args = %v, want %q", container, args, arg)
		}
	}
}

func TestTriggerRollingDeploymentRetriesOnConflict(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}

	// The cached Deployment is often stale right after reconcileDeployment updates it.
	conflicts := 0
	r.Client = interceptor.NewClient(r.Client.(client.WithWatch), interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*appsv1.Deployment); ok && conflicts == 0 {
				conflicts++
				return apierrors.NewConflict(appsv1.Resource("deployments"), obj.GetName(), errors.New("the object has been modified"))
			}
			return c.Update(ctx, obj, opts...)
		},
	})

	if err := a.triggerRollingDeployment(ctx); err != nil {
		t.Fatal(err)
	}

	dep := &appsv1.Deployment{}
	key := types.NamespacedName{Name: pkgcommon.ClusterGuardControllerDeploymentName, Namespace: testNamespace}
	if err := r.Get(ctx, key, dep); err != nil {
		t.Fatal(err)
	}
	if v := dep.Spec.Template.Annotations["falcon.config.version"]; v != "1" {
		t.Errorf("falcon.config.version = %q, want %q", v, "1")
	}
}

func getTestDeployment(t *testing.T, r *fakeReconciler) *appsv1.Deployment {
	t.Helper()
	dep := &appsv1.Deployment{}
	key := types.NamespacedName{Name: pkgcommon.ClusterGuardControllerDeploymentName, Namespace: testNamespace}
	if err := r.Get(context.Background(), key, dep); err != nil {
		t.Fatal(err)
	}
	return dep
}

// The rollout keeps annotations set outside the operator, such as by kubectl rollout restart.
func TestReconcileDeploymentRollsOnClusterNameChange(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}
	dep := getTestDeployment(t, r)
	before := dep.Spec.Template.Annotations[configChecksumAnnotation]
	const restartedAt = "kubectl.kubernetes.io/restartedAt"
	dep.Spec.Template.Annotations[restartedAt] = "2026-12-18T00:00:00Z"
	if err := r.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}

	a.cfg.ClusterName = ptr.To("other-cluster")
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}
	dep = getTestDeployment(t, r)
	if got := dep.Spec.Template.Annotations[configChecksumAnnotation]; got == before {
		t.Errorf("%s = %q, want it changed", configChecksumAnnotation, got)
	}
	if dep.Spec.Template.Annotations[restartedAt] == "" {
		t.Errorf("%s annotation was removed", restartedAt)
	}
}

func TestReconcileDeploymentDoesNotRollWhenConfigUnchanged(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}

	updates := 0
	r.Client = interceptor.NewClient(r.Client.(client.WithWatch), interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*appsv1.Deployment); ok {
				updates++
			}
			return c.Update(ctx, obj, opts...)
		},
	})
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}
	if updates != 0 {
		t.Errorf("Deployment updated %d times with unchanged config, want 0", updates)
	}
}

// The ConfigMap write succeeds while install guard denies the Deployment update, so the next reconcile sees no
// ConfigMap drift and has to find the pending rollout from the Deployment itself.
func TestReconcileRetriesDeniedConfigRollout(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := getTestDeployment(t, r).Spec.Template.Annotations[configChecksumAnnotation]

	base := r.Client
	r.Client = interceptor.NewClient(base.(client.WithWatch), interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*appsv1.Deployment); ok {
				return apierrors.NewForbidden(appsv1.Resource("deployments"), obj.GetName(), errors.New("denied by install guard"))
			}
			return c.Update(ctx, obj, opts...)
		},
	})
	a.cfg.ClusterGuardControllerConfig.TLSVersionMinimum = ptr.To("1.3")
	if _, err := a.Reconcile(ctx); !apierrors.IsForbidden(err) {
		t.Fatalf("Reconcile error = %v, want Forbidden", err)
	}

	cm := &corev1.ConfigMap{}
	if err := base.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardControllerConfigMapName, Namespace: testNamespace}, cm); err != nil {
		t.Fatal(err)
	}
	if cm.Data["__CS_TLS_PROTOCOL_MIN"] != "1.3" {
		t.Fatalf("ConfigMap __CS_TLS_PROTOCOL_MIN = %q, want %q", cm.Data["__CS_TLS_PROTOCOL_MIN"], "1.3")
	}
	if got := getTestDeployment(t, r).Spec.Template.Annotations[configChecksumAnnotation]; got != before {
		t.Fatalf("%s = %q after a denied update, want unchanged %q", configChecksumAnnotation, got, before)
	}

	r.Client = base
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getTestDeployment(t, r).Spec.Template.Annotations[configChecksumAnnotation]; got == before {
		t.Errorf("%s = %q, want the denied rollout retried", configChecksumAnnotation, got)
	}
}
