package node_sensor

import (
	"context"
	"reflect"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Every object the node sensor creates, including the cleanup DaemonSet, is in the manager cache, so the
// FalconClusterGuard controller's Owns watches see it change or get deleted.
func TestCreatedObjectsAreCached(t *testing.T) {
	proxyPort := int32(48080)
	r, owner, n := newCleanupTestSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{
		PriorityClass: falconv1alpha1.FalconClusterGuardPriorityClassConfig{Deploy: boolPtr(true)},
		Guardian: falconv1alpha1.FalconClusterGuardGuardian{
			Proxy: falconv1alpha1.FalconClusterGuardGuardianProxy{Enabled: boolPtr(true), Port: &proxyPort},
		},
	})
	if _, err := n.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	created := controlledObjects(t, r, owner)
	startNodeCleanup(t, r, n, 1)

	objs := append(created, controlledObjects(t, r, owner)...)
	for _, want := range []client.Object{n.sensorDaemonSetRef(), n.cleanupDaemonSetRef(), n.proxyServiceRef()} {
		if !containsObject(objs, want) {
			t.Fatalf("expected %T %s to be created", want, want.GetName())
		}
	}
	for _, obj := range objs {
		if !k8sutils.IsCached(obj) {
			t.Errorf("%T %s is outside the manager cache selectors, labels %v", obj, obj.GetName(), obj.GetLabels())
		}
	}
}

func containsObject(objs []client.Object, want client.Object) bool {
	for _, obj := range objs {
		if reflect.TypeOf(obj) == reflect.TypeOf(want) && obj.GetName() == want.GetName() && obj.GetNamespace() == want.GetNamespace() {
			return true
		}
	}
	return false
}
