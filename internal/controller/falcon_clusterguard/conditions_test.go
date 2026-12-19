package controllers

import (
	"context"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
)

// TestSetConditionKeepsReconciledGeneration checks that a spec change made during a reconcile is not reported as
// reconciled, although the status write re-fetches the FalconClusterGuard with the newer generation.
func TestSetConditionKeepsReconciledGeneration(t *testing.T) {
	ctx := context.Background()
	r, c := newNodeSensorOnlyReconciler(t, func(*falconv1alpha1.FalconClusterGuardSpec) {})
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-fcg"}}

	fcg := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(ctx, req.NamespacedName, fcg); err != nil {
		t.Fatal(err)
	}
	reconciled := fcg.GetGeneration()

	// The fake client does not bump the generation on a spec change, so the change sets it.
	changed := fcg.DeepCopy()
	changed.Generation = reconciled + 1
	if err := c.Update(ctx, changed); err != nil {
		t.Fatal(err)
	}

	if err := r.setCondition(ctx, req, fcg, reconciled, falconv1alpha1.ConditionSuccess, metav1.ConditionTrue,
		falconv1alpha1.ReasonInstallSucceeded, "FalconClusterGuard installation completed"); err != nil {
		t.Fatal(err)
	}

	persisted := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(ctx, req.NamespacedName, persisted); err != nil {
		t.Fatal(err)
	}
	if got := meta.FindStatusCondition(persisted.Status.Conditions, falconv1alpha1.ConditionSuccess).ObservedGeneration; got != reconciled {
		t.Errorf("Success observedGeneration = %d, want the reconciled generation %d", got, reconciled)
	}
}
