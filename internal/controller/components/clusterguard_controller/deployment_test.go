package clusterguard_controller

import (
	"context"
	"slices"
	"testing"

	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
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
