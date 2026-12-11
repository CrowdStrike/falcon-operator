package controllers

import (
	"strings"
	"testing"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSingletonConflict(t *testing.T) {
	older := metav1.NewTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	newer := metav1.NewTime(older.Add(time.Hour))
	clusterGuard := func(name string, created metav1.Time, installed bool) *falconv1alpha1.FalconClusterGuard {
		fcg := &falconv1alpha1.FalconClusterGuard{ObjectMeta: metav1.ObjectMeta{
			Name: name, UID: types.UID("uid-" + name), CreationTimestamp: created,
		}}
		if installed {
			fcg.Finalizers = []string{common.FalconFinalizer}
		}
		return fcg
	}

	tests := []struct {
		name       string
		fcg        *falconv1alpha1.FalconClusterGuard
		others     []*falconv1alpha1.FalconClusterGuard
		wantWinner string
	}{
		{
			name: "only one",
			fcg:  clusterGuard("a", older, false),
		},
		{
			name:   "older one wins",
			fcg:    clusterGuard("a", older, false),
			others: []*falconv1alpha1.FalconClusterGuard{clusterGuard("b", newer, false)},
		},
		{
			name:       "newer one is blocked",
			fcg:        clusterGuard("b", newer, false),
			others:     []*falconv1alpha1.FalconClusterGuard{clusterGuard("a", older, false)},
			wantWinner: "a",
		},
		{
			name:       "same creation time is broken by name",
			fcg:        clusterGuard("b", older, false),
			others:     []*falconv1alpha1.FalconClusterGuard{clusterGuard("a", older, false)},
			wantWinner: "a",
		},
		{
			name:   "installed one wins over an older one",
			fcg:    clusterGuard("b", newer, true),
			others: []*falconv1alpha1.FalconClusterGuard{clusterGuard("a", older, false)},
		},
		{
			name:       "older one is blocked by an installed one",
			fcg:        clusterGuard("a", older, false),
			others:     []*falconv1alpha1.FalconClusterGuard{clusterGuard("b", newer, true)},
			wantWinner: "b",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			_ = falconv1alpha1.AddToScheme(scheme)
			objs := []client.Object{tt.fcg}
			for _, o := range tt.others {
				objs = append(objs, o)
			}
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
			r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme}

			reason, err := r.singletonConflict(ctx, tt.fcg)
			if err != nil {
				t.Fatalf("singletonConflict() error: %v", err)
			}
			if tt.wantWinner == "" {
				if reason != "" {
					t.Errorf("singletonConflict() = %q, want no conflict", reason)
				}
				return
			}
			if !strings.Contains(reason, "FalconClusterGuard "+tt.wantWinner+" ") {
				t.Errorf("singletonConflict() = %q, want a conflict naming %s", reason, tt.wantWinner)
			}
		})
	}
}

func TestReconcile_BlocksSecondClusterGuard(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)

	installed := &falconv1alpha1.FalconClusterGuard{ObjectMeta: metav1.ObjectMeta{
		Name: "falcon-clusterguard", UID: "uid-installed", Finalizers: []string{common.FalconFinalizer},
	}}
	// No CID or Falcon API credentials: a reconcile that got past the check would fail resolving the CID.
	second := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "second", UID: "uid-second"},
		Spec:       falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: "falcon-system"},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(installed, second).WithStatusSubresource(second).Build()
	r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: second.Name}}

	result, err := r.Reconcile(ctx, req)
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	if result.RequeueAfter != singletonConflictRequeue {
		t.Errorf("Reconcile() RequeueAfter = %v, want %v", result.RequeueAfter, singletonConflictRequeue)
	}

	got := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(ctx, req.NamespacedName, got); err != nil {
		t.Fatal(err)
	}
	success := meta.FindStatusCondition(got.Status.Conditions, falconv1alpha1.ConditionSuccess)
	if success == nil || success.Status != metav1.ConditionFalse || success.Reason != falconv1alpha1.ReasonConflict ||
		!strings.Contains(success.Message, "FalconClusterGuard falcon-clusterguard") {
		t.Errorf("Success condition = %+v, want False/Conflict naming falcon-clusterguard", success)
	}
	if len(got.Finalizers) != 0 {
		t.Errorf("expected no finalizer on the blocked FalconClusterGuard, got %v", got.Finalizers)
	}
}
