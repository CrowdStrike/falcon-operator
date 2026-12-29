package falcon

import (
	"context"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

var _ = Describe("FalconDeployment FalconNodeSensor deletion", func() {
	ctx := context.Background()
	nodeSensorKey := types.NamespacedName{Name: "falcon-node-sensor"}

	var reconciler *FalconDeploymentReconciler

	// newNodeSensor creates a FalconNodeSensor with a finalizer, standing in for the FalconNodeSensor controller, so it
	// stays readable after the FalconDeployment deletes it.
	newNodeSensor := func(disableCleanup bool) {
		fns := &falconv1alpha1.FalconNodeSensor{
			ObjectMeta: metav1.ObjectMeta{Name: nodeSensorKey.Name, Finalizers: []string{common.FalconFinalizer}},
		}
		fns.Spec.Node.NodeCleanup = ptr.To(disableCleanup)
		Expect(k8sClient.Create(ctx, fns)).To(Succeed())
		DeferCleanup(func() {
			current := &falconv1alpha1.FalconNodeSensor{}
			if err := k8sClient.Get(ctx, nodeSensorKey, current); errors.IsNotFound(err) {
				return
			}
			current.Finalizers = nil
			Expect(k8sClient.Update(ctx, current)).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, current))).To(Succeed())
		})
	}

	// reconcileWithoutNodeSensor reconciles a FalconDeployment that turns the node sensor off, with disableCleanup
	// left to the CRD default when it is nil.
	reconcileWithoutNodeSensor := func(name string, deployClusterGuard bool, disableCleanup *bool) {
		registry := falconv1alpha1.RegistrySpec{Type: falconv1alpha1.RegistryTypeCrowdStrike}
		fd := &falconv1alpha1.FalconDeployment{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: falconv1alpha1.FalconDeploymentSpec{
				Registry:                  registry,
				DeployAdmissionController: ptr.To(false),
				DeployNodeSensor:          ptr.To(false),
				DeployImageAnalyzer:       ptr.To(false),
				DeployContainerSensor:     ptr.To(false),
				DeployClusterGuard:        ptr.To(deployClusterGuard),
				FalconAdmission:           falconv1alpha1.FalconAdmissionSpec{Registry: registry},
				FalconImageAnalyzer:       falconv1alpha1.FalconImageAnalyzerSpec{Registry: registry},
				FalconContainerSensor:     falconv1alpha1.FalconContainerSpec{Registry: registry},
			},
		}
		fd.Spec.FalconClusterGuard.InstallNamespace = "falcon-clusterguard"
		if deployClusterGuard {
			fd.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "falcon-secret"}
		}
		fd.Spec.FalconNodeSensor.Node.NodeCleanup = disableCleanup
		Expect(k8sClient.Create(ctx, fd)).To(Succeed())
		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(fd)})
		Expect(err).NotTo(HaveOccurred())
	}

	expectDeletedWithDisableCleanup := func(want bool) {
		fns := &falconv1alpha1.FalconNodeSensor{}
		Expect(k8sClient.Get(ctx, nodeSensorKey, fns)).To(Succeed())
		Expect(fns.DeletionTimestamp).NotTo(BeNil())
		Expect(fns.Spec.Node.NodeCleanup).To(HaveValue(Equal(want)))
	}

	BeforeEach(func() {
		// The manager's cache reader sets the kind on objects it returns, which delete needs; the direct client does not.
		watchClient, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		c := interceptor.NewClient(watchClient, interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if err := c.Get(ctx, key, obj, opts...); err != nil {
					return err
				}
				gvk, err := apiutil.GVKForObject(obj, c.Scheme())
				if err != nil {
					return err
				}
				obj.GetObjectKind().SetGroupVersionKind(gvk)
				return nil
			},
		})
		reconciler = &FalconDeploymentReconciler{Client: c, Reader: c, Scheme: k8sClient.Scheme()}

		// Other specs leave a FalconNodeSensor with the same cluster-scoped name behind.
		for _, obj := range []client.Object{
			&falconv1alpha1.FalconAdmission{},
			&falconv1alpha1.FalconNodeSensor{},
			&falconv1alpha1.FalconImageAnalyzer{},
			&falconv1alpha1.FalconContainer{},
		} {
			Expect(k8sClient.DeleteAllOf(ctx, obj)).To(Succeed())
		}
	})

	AfterEach(func() {
		Expect(k8sClient.DeleteAllOf(ctx, &falconv1alpha1.FalconClusterGuard{})).To(Succeed())
		Expect(k8sClient.DeleteAllOf(ctx, &falconv1alpha1.FalconDeployment{})).To(Succeed())
	})

	It("disables node cleanup before deleting the FalconNodeSensor when the same apply sets disableCleanup", func() {
		newNodeSensor(false)
		reconcileWithoutNodeSensor("fd-fns-disable-cleanup", true, ptr.To(true))
		expectDeletedWithDisableCleanup(true)
	})

	It("leaves node cleanup enabled when the FalconDeployment does not disable it", func() {
		newNodeSensor(false)
		reconcileWithoutNodeSensor("fd-fns-default-cleanup", true, nil)
		expectDeletedWithDisableCleanup(false)
	})

	It("leaves node cleanup enabled when FalconClusterGuard is not deployed", func() {
		newNodeSensor(false)
		reconcileWithoutNodeSensor("fd-fns-no-clusterguard", false, ptr.To(true))
		expectDeletedWithDisableCleanup(false)
	})

	It("does not re-enable node cleanup on a FalconNodeSensor that already disables it", func() {
		newNodeSensor(true)
		reconcileWithoutNodeSensor("fd-fns-keep-disabled", true, ptr.To(false))
		expectDeletedWithDisableCleanup(true)
	})

	It("disables node cleanup on a FalconNodeSensor that is already being deleted", func() {
		newNodeSensor(false)
		Expect(k8sClient.Delete(ctx, &falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: nodeSensorKey.Name}})).To(Succeed())
		reconcileWithoutNodeSensor("fd-fns-deleting", true, ptr.To(true))
		expectDeletedWithDisableCleanup(true)
	})
})
