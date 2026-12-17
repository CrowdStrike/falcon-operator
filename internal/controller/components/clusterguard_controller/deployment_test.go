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
