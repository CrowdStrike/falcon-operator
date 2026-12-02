package clusterguard_controller

import (
	"context"
	"testing"

	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
)

// Every object the clusterguard controller creates is in the manager cache, so the FalconClusterGuard controller's
// Owns watches see it change or get deleted.
func TestCreatedObjectsAreCached(t *testing.T) {
	r, owner, a := newCleanupTestController(t)
	if _, err := a.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	objs := controlledObjects(t, r, owner)
	if len(objs) == 0 {
		t.Fatal("expected Reconcile to create resources controlled by the FalconClusterGuard")
	}
	for _, obj := range objs {
		if !k8sutils.IsCached(obj) {
			t.Errorf("%T %s is outside the manager cache selectors, labels %v", obj, obj.GetName(), obj.GetLabels())
		}
	}
}
