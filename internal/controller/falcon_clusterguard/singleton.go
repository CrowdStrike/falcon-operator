package controllers

import (
	"context"
	"fmt"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// singletonConflict reports another FalconClusterGuard that takes precedence over fcg, or "" when fcg is the active
// one. Every FalconClusterGuard writes the same fixed-name resources, so only one can be reconciled.
//
// One that already holds the finalizer wins, so an installed FalconClusterGuard is never displaced and keeps
// precedence while it is deleted until node cleanup finishes. Otherwise the oldest wins, with ties broken by name.
// A FalconClusterGuard blocked here never gets the finalizer, so deleting it never runs node cleanup.
func (r *FalconClusterGuardReconciler) singletonConflict(ctx context.Context, fcg *falconv1alpha1.FalconClusterGuard) (string, error) {
	var list falconv1alpha1.FalconClusterGuardList
	if err := r.Reader.List(ctx, &list); err != nil {
		return "", fmt.Errorf("unable to list FalconClusterGuards: %w", err)
	}

	for i := range list.Items {
		other := &list.Items[i]
		if other.UID == fcg.UID {
			continue
		}
		if precedes(other, fcg) {
			return fmt.Sprintf("only one FalconClusterGuard can run per cluster and FalconClusterGuard %s already "+
				"does; delete one of them", other.Name), nil
		}
	}
	return "", nil
}

func precedes(a, b *falconv1alpha1.FalconClusterGuard) bool {
	if aInstalled, bInstalled := hasFinalizer(a), hasFinalizer(b); aInstalled != bInstalled {
		return aInstalled
	}
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Name < b.Name
}

func hasFinalizer(fcg *falconv1alpha1.FalconClusterGuard) bool {
	return controllerutil.ContainsFinalizer(fcg, common.FalconFinalizer)
}
