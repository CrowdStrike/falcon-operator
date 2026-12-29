package falcon

import (
	"context"
	"encoding/json"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

var _ = Describe("FalconDeployment FalconClusterGuard ownership", func() {
	ctx := context.Background()
	clusterGuardKey := types.NamespacedName{Name: common.FalconClusterGuard}

	var reconciler *FalconDeploymentReconciler

	newFalconDeployment := func(name string, deployClusterGuard bool) *falconv1alpha1.FalconDeployment {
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
				FalconSecret:              falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "falcon-secret"},
				FalconAdmission:           falconv1alpha1.FalconAdmissionSpec{Registry: registry},
				FalconImageAnalyzer:       falconv1alpha1.FalconImageAnalyzerSpec{Registry: registry},
				FalconContainerSensor:     falconv1alpha1.FalconContainerSpec{Registry: registry},
			},
		}
		fd.Spec.FalconClusterGuard.InstallNamespace = "falcon-clusterguard"
		Expect(k8sClient.Create(ctx, fd)).To(Succeed())
		return fd
	}

	newClusterGuard := func(name string, owner *falconv1alpha1.FalconDeployment) *falconv1alpha1.FalconClusterGuard {
		fcg := &falconv1alpha1.FalconClusterGuard{
			ObjectMeta: metav1.ObjectMeta{Name: name},
		}
		fcg.Spec.InstallNamespace = "standalone"
		fcg.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "falcon-secret"}
		if owner != nil {
			Expect(ctrl.SetControllerReference(owner, fcg, k8sClient.Scheme())).To(Succeed())
		}
		Expect(k8sClient.Create(ctx, fcg)).To(Succeed())
		return fcg
	}

	reconcileFD := func(fd *falconv1alpha1.FalconDeployment) *falconv1alpha1.FalconDeployment {
		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(fd)})
		Expect(err).NotTo(HaveOccurred())
		latest := &falconv1alpha1.FalconDeployment{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fd), latest)).To(Succeed())
		return latest
	}

	expectConflict := func(fd *falconv1alpha1.FalconDeployment) {
		ready := meta.FindStatusCondition(fd.Status.Conditions, clusterGuardReadyCondition)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(falconv1alpha1.ReasonConflict))

		success := meta.FindStatusCondition(fd.Status.Conditions, falconv1alpha1.ConditionSuccess)
		Expect(success).NotTo(BeNil())
		Expect(success.Status).To(Equal(metav1.ConditionFalse))
		Expect(success.Reason).To(Equal(falconv1alpha1.ReasonConflict))
	}

	expectSuccess := func(fd *falconv1alpha1.FalconDeployment) {
		Expect(meta.IsStatusConditionTrue(fd.Status.Conditions, falconv1alpha1.ConditionSuccess)).To(BeTrue())
	}

	expectUntouched := func(original *falconv1alpha1.FalconClusterGuard) {
		current := &falconv1alpha1.FalconClusterGuard{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(original), current)).To(Succeed())
		Expect(current.UID).To(Equal(original.UID))
		Expect(current.Generation).To(Equal(original.Generation))
		Expect(current.Spec.InstallNamespace).To(Equal("standalone"))
	}

	// interceptClusterGuardUpdates returns a client that calls before ahead of every FalconClusterGuard Update.
	interceptClusterGuardUpdates := func(before func(ctx context.Context, c client.WithWatch, obj client.Object)) client.Client {
		watchClient, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		return interceptor.NewClient(watchClient, interceptor.Funcs{
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if _, ok := obj.(*falconv1alpha1.FalconClusterGuard); ok {
					before(ctx, c, obj)
				}
				return c.Update(ctx, obj, opts...)
			},
		})
	}

	BeforeEach(func() {
		reconciler = &FalconDeploymentReconciler{Client: k8sClient, Reader: k8sClient, Scheme: k8sClient.Scheme()}

		// Legacy CRs left by other specs would send these deploy-false FalconDeployments down the legacy delete paths.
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

	It("creates a FalconClusterGuard it controls when none exists", func() {
		fd := reconcileFD(newFalconDeployment("fd-create", true))

		fcg := &falconv1alpha1.FalconClusterGuard{}
		Expect(k8sClient.Get(ctx, clusterGuardKey, fcg)).To(Succeed())
		Expect(metav1.IsControlledBy(fcg, fd)).To(BeTrue())
		Expect(fcg.Spec.InstallNamespace).To(Equal("falcon-clusterguard"))
		Expect(meta.IsStatusConditionTrue(fd.Status.Conditions, clusterGuardReadyCondition)).To(BeTrue())
		expectSuccess(fd)
	})

	It("passes the FalconClusterGuard only the non-secret API settings and the falconSecret", func() {
		const inlineSecret = "inline-client-secret-value"
		fd := newFalconDeployment("fd-no-secrets", true)
		fd.Spec.FalconAPI = &falconv1alpha1.FalconAPI{
			CloudRegion: "us-2", ClientId: "inline-client-id-value", ClientSecret: inlineSecret,
			CID: ptr.To("11111111111111111111111111111111-11"),
		}
		fd.Spec.FalconClusterGuard.Falcon.Trace = "debug"
		Expect(k8sClient.Update(ctx, fd)).To(Succeed())

		// The FalconDeployment reads the falconSecret to resolve the cloud region. A set region needs no API call.
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "falcon-secrets"}}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, ns))).To(Succeed())
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "falcon-secret", Namespace: "falcon-secrets"},
			StringData: map[string]string{"falcon-client-id": "secret-client-id", "falcon-client-secret": "secret-client-secret"},
		}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, secret))).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, secret))).To(Succeed()) })

		fd = reconcileFD(fd)
		expectSuccess(fd)

		fcg := &falconv1alpha1.FalconClusterGuard{}
		Expect(k8sClient.Get(ctx, clusterGuardKey, fcg)).To(Succeed())
		Expect(fcg.Spec.FalconAPI).NotTo(BeNil())
		Expect(fcg.Spec.FalconAPI.CloudRegion).To(Equal("us-2"))
		Expect(fcg.Spec.FalconAPI.CID).To(HaveValue(Equal("11111111111111111111111111111111-11")))
		Expect(fcg.Spec.FalconSecret).To(Equal(fd.Spec.FalconSecret))
		Expect(fcg.Spec.Falcon.Trace).To(Equal("debug"))

		stored, err := json.Marshal(fcg.Spec)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(stored)).NotTo(ContainSubstring("inline-client-id-value"))
		Expect(string(stored)).NotTo(ContainSubstring(inlineSecret))
	})

	It("updates the FalconClusterGuard it controls", func() {
		fd := reconcileFD(newFalconDeployment("fd-update", true))

		fd.Spec.FalconClusterGuard.InstallNamespace = "falcon-clusterguard-updated"
		Expect(k8sClient.Update(ctx, fd)).To(Succeed())
		fd = reconcileFD(fd)

		fcg := &falconv1alpha1.FalconClusterGuard{}
		Expect(k8sClient.Get(ctx, clusterGuardKey, fcg)).To(Succeed())
		Expect(fcg.Spec.InstallNamespace).To(Equal("falcon-clusterguard-updated"))
		expectSuccess(fd)
	})

	It("does not update the FalconClusterGuard it controls when nothing changed", func() {
		fd := reconcileFD(newFalconDeployment("fd-noop", true))

		// The API server skips no-op writes, so count the Update calls instead of comparing resourceVersions.
		updates := 0
		reconciler.Client = interceptClusterGuardUpdates(func(ctx context.Context, c client.WithWatch, obj client.Object) {
			updates++
		})
		reconcileFD(fd)
		Expect(updates).To(BeZero())
	})

	It("keeps metadata written by the FalconClusterGuard controller when an update conflicts", func() {
		fd := reconcileFD(newFalconDeployment("fd-conflict", true))
		fd.Spec.FalconClusterGuard.InstallNamespace = "falcon-clusterguard-updated"
		Expect(k8sClient.Update(ctx, fd)).To(Succeed())

		// Add the finalizer right before the first update, as the FalconClusterGuard controller would, so it conflicts.
		conflicted := false
		reconciler.Client = interceptClusterGuardUpdates(func(ctx context.Context, c client.WithWatch, obj client.Object) {
			if conflicted {
				return
			}
			conflicted = true
			current := &falconv1alpha1.FalconClusterGuard{}
			Expect(c.Get(ctx, client.ObjectKeyFromObject(obj), current)).To(Succeed())
			current.Finalizers = append(current.Finalizers, common.FalconFinalizer)
			Expect(c.Update(ctx, current)).To(Succeed())
		})
		// Nothing runs the finalizer here, so remove it even if the test fails, or AfterEach can't delete the FCG.
		DeferCleanup(func() {
			fcg := &falconv1alpha1.FalconClusterGuard{}
			Expect(k8sClient.Get(ctx, clusterGuardKey, fcg)).To(Succeed())
			fcg.Finalizers = nil
			Expect(k8sClient.Update(ctx, fcg)).To(Succeed())
		})
		fd = reconcileFD(fd)
		Expect(conflicted).To(BeTrue())

		fcg := &falconv1alpha1.FalconClusterGuard{}
		Expect(k8sClient.Get(ctx, clusterGuardKey, fcg)).To(Succeed())
		Expect(fcg.Spec.InstallNamespace).To(Equal("falcon-clusterguard-updated"))
		Expect(fcg.Finalizers).To(ContainElement(common.FalconFinalizer))
		expectSuccess(fd)
	})

	It("deletes the FalconClusterGuard it controls when deployClusterGuard is false", func() {
		fd := reconcileFD(newFalconDeployment("fd-delete", true))

		fd.Spec.DeployClusterGuard = ptr.To(false)
		Expect(k8sClient.Update(ctx, fd)).To(Succeed())
		fd = reconcileFD(fd)

		err := k8sClient.Get(ctx, clusterGuardKey, &falconv1alpha1.FalconClusterGuard{})
		Expect(errors.IsNotFound(err)).To(BeTrue())
		expectSuccess(fd)
	})

	It("leaves an unowned FalconClusterGuard alone when deployClusterGuard is false", func() {
		fcg := newClusterGuard(common.FalconClusterGuard, nil)
		fd := reconcileFD(newFalconDeployment("fd-unowned-off", false))

		expectUntouched(fcg)
		Expect(meta.FindStatusCondition(fd.Status.Conditions, clusterGuardReadyCondition)).To(BeNil())
		expectSuccess(fd)
	})

	It("reports a conflict and leaves an unowned FalconClusterGuard alone when deployClusterGuard is true", func() {
		fcg := newClusterGuard(common.FalconClusterGuard, nil)
		fd := reconcileFD(newFalconDeployment("fd-unowned-on", true))

		expectUntouched(fcg)
		Expect(fcg.OwnerReferences).To(BeEmpty())
		expectConflict(fd)

		By("clearing the conflict once deployClusterGuard is false")
		fd.Spec.DeployClusterGuard = ptr.To(false)
		Expect(k8sClient.Update(ctx, fd)).To(Succeed())
		fd = reconcileFD(fd)

		expectUntouched(fcg)
		Expect(meta.FindStatusCondition(fd.Status.Conditions, clusterGuardReadyCondition)).To(BeNil())
		expectSuccess(fd)
	})

	It("creates the FalconClusterGuard once the unowned one is deleted", func() {
		fcg := newClusterGuard(common.FalconClusterGuard, nil)
		fd := reconcileFD(newFalconDeployment("fd-unowned-removed", true))
		expectConflict(fd)

		Expect(k8sClient.Delete(ctx, fcg)).To(Succeed())
		fd = reconcileFD(fd)

		created := &falconv1alpha1.FalconClusterGuard{}
		Expect(k8sClient.Get(ctx, clusterGuardKey, created)).To(Succeed())
		Expect(metav1.IsControlledBy(created, fd)).To(BeTrue())
		expectSuccess(fd)
	})

	It("does not touch a FalconClusterGuard controlled by another FalconDeployment", func() {
		other := newFalconDeployment("fd-other", true)
		fcg := newClusterGuard(common.FalconClusterGuard, other)

		fd := reconcileFD(newFalconDeployment("fd-second", true))
		expectUntouched(fcg)
		expectConflict(fd)

		By("not deleting it when deployClusterGuard is false")
		fd.Spec.DeployClusterGuard = ptr.To(false)
		Expect(k8sClient.Update(ctx, fd)).To(Succeed())
		reconcileFD(fd)
		expectUntouched(fcg)
	})

	It("reports a conflict for a standalone FalconClusterGuard with a different name", func() {
		fcg := newClusterGuard("custom-clusterguard", nil)
		fd := reconcileFD(newFalconDeployment("fd-custom-name", true))

		expectUntouched(fcg)
		expectConflict(fd)
		Expect(meta.FindStatusCondition(fd.Status.Conditions, clusterGuardReadyCondition).Message).
			To(ContainSubstring("custom-clusterguard"))
		err := k8sClient.Get(ctx, clusterGuardKey, &falconv1alpha1.FalconClusterGuard{})
		Expect(errors.IsNotFound(err)).To(BeTrue())
	})

	It("finds the FalconClusterGuard it controls by owner reference, not by name", func() {
		fd := newFalconDeployment("fd-owned-custom-name", true)
		fcg := newClusterGuard("custom-clusterguard", fd)

		fd = reconcileFD(fd)
		current := &falconv1alpha1.FalconClusterGuard{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fcg), current)).To(Succeed())
		Expect(current.Spec.InstallNamespace).To(Equal("falcon-clusterguard"))
		err := k8sClient.Get(ctx, clusterGuardKey, &falconv1alpha1.FalconClusterGuard{})
		Expect(errors.IsNotFound(err)).To(BeTrue())
		expectSuccess(fd)

		By("deleting it when deployClusterGuard is false")
		fd.Spec.DeployClusterGuard = ptr.To(false)
		Expect(k8sClient.Update(ctx, fd)).To(Succeed())
		reconcileFD(fd)
		err = k8sClient.Get(ctx, client.ObjectKeyFromObject(fcg), &falconv1alpha1.FalconClusterGuard{})
		Expect(errors.IsNotFound(err)).To(BeTrue())
	})
})

var _ = Describe("FalconDeployment deployClusterGuard validation", func() {
	ctx := context.Background()

	// Unstructured so flags left out of the spec reach the API server unset and take their CRD defaults.
	newFalconDeployment := func(name string, spec map[string]interface{}) *unstructured.Unstructured {
		resource := &unstructured.Unstructured{Object: map[string]interface{}{"spec": spec}}
		resource.SetGroupVersionKind(falconv1alpha1.GroupVersion.WithKind("FalconDeployment"))
		resource.SetName(name)
		return resource
	}

	legacyOff := func(spec map[string]interface{}) map[string]interface{} {
		flags := map[string]interface{}{
			"deployClusterGuard":        true,
			"deployNodeSensor":          false,
			"deployAdmissionController": false,
			"deployImageAnalyzer":       false,
		}
		for k, v := range spec {
			flags[k] = v
		}
		return flags
	}

	DescribeTable("should reject deployClusterGuard with a legacy component",
		func(name string, spec map[string]interface{}) {
			err := k8sClient.Create(ctx, newFalconDeployment(name, spec))
			Expect(err).To(HaveOccurred())
			Expect(errors.IsInvalid(err)).To(BeTrue(), err.Error())
			Expect(err.Error()).To(ContainSubstring("deployClusterGuard"))
		},
		Entry("deployNodeSensor", "cg-with-node-sensor", legacyOff(map[string]interface{}{"deployNodeSensor": true})),
		Entry("deployAdmissionController", "cg-with-admission", legacyOff(map[string]interface{}{"deployAdmissionController": true})),
		Entry("deployImageAnalyzer", "cg-with-image-analyzer", legacyOff(map[string]interface{}{"deployImageAnalyzer": true})),
		Entry("legacy flags left to their defaults", "cg-with-defaults", map[string]interface{}{"deployClusterGuard": true}),
	)

	It("should reject deployClusterGuard without an enabled falconSecret", func() {
		err := k8sClient.Create(ctx, newFalconDeployment("cg-no-secret", legacyOff(map[string]interface{}{})))
		Expect(err).To(HaveOccurred())
		Expect(errors.IsInvalid(err)).To(BeTrue(), err.Error())
		Expect(err.Error()).To(ContainSubstring("falconSecret"))
		Expect(err.Error()).To(ContainSubstring("FalconClusterGuard only reads"))
	})

	It("should reject deployClusterGuard with a disabled falconSecret", func() {
		spec := legacyOff(map[string]interface{}{"falconSecret": map[string]interface{}{"enabled": false}})
		err := k8sClient.Create(ctx, newFalconDeployment("cg-disabled-secret", spec))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("FalconClusterGuard only reads"))
	})

	It("should accept deployClusterGuard with an enabled falconSecret", func() {
		spec := legacyOff(map[string]interface{}{
			"falconSecret": map[string]interface{}{"enabled": true, "namespace": "falcon-secrets", "secretName": "falcon-secret"},
		})
		resource := newFalconDeployment("cg-secret", spec)
		Expect(k8sClient.Create(ctx, resource)).To(Succeed())
		Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
	})

	// The FalconDeployment controller merges falconClusterGuard over the top-level fields, so a falconSecret enabled
	// only there still reaches the FalconClusterGuard.
	It("should accept deployClusterGuard with a falconSecret enabled only under falconClusterGuard", func() {
		spec := legacyOff(map[string]interface{}{
			"falconClusterGuard": map[string]interface{}{
				"falconSecret": map[string]interface{}{"enabled": true, "namespace": "falcon-secrets", "secretName": "falcon-secret"},
			},
		})
		resource := newFalconDeployment("cg-section-secret", spec)
		Expect(k8sClient.Create(ctx, resource)).To(Succeed())
		Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
	})

	// A FalconClusterGuard pulling from a private registry without the image analyzer needs no API credentials, so the
	// FalconDeployment that creates it must not demand them either.
	It("should accept deployClusterGuard without a falconSecret for a private registry without the image analyzer", func() {
		spec := legacyOff(map[string]interface{}{
			"falcon_api":         map[string]interface{}{"cloud_region": "us-1", "cid": "1234567890ABCDEF1234567890ABCDEF-12"},
			"falconClusterGuard": map[string]interface{}{"registry": map[string]interface{}{"type": "private"}},
		})
		resource := newFalconDeployment("cg-private-registry", spec)
		Expect(k8sClient.Create(ctx, resource)).To(Succeed())
		Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
	})

	It("should reject deployClusterGuard without a falconSecret for a private registry with the image analyzer", func() {
		spec := legacyOff(map[string]interface{}{
			"falconClusterGuard": map[string]interface{}{
				"registry":      map[string]interface{}{"type": "private"},
				"imageAnalyzer": map[string]interface{}{"enabled": true},
			},
		})
		err := k8sClient.Create(ctx, newFalconDeployment("cg-private-registry-iar", spec))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("FalconClusterGuard only reads"))
	})

	It("should reject deployClusterGuard without a falconSecret for the crowdstrike registry", func() {
		spec := legacyOff(map[string]interface{}{
			"falconClusterGuard": map[string]interface{}{"registry": map[string]interface{}{"type": "crowdstrike"}},
		})
		err := k8sClient.Create(ctx, newFalconDeployment("cg-crowdstrike-registry", spec))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("FalconClusterGuard only reads"))
	})

	It("should accept deployClusterGuard with the legacy components off", func() {
		resource := newFalconDeployment("cg-legacy-off", legacyOff(map[string]interface{}{"deployContainerSensor": true,
			"falconSecret": map[string]interface{}{"enabled": true, "namespace": "falcon-secrets", "secretName": "falcon-secret"}}))
		Expect(k8sClient.Create(ctx, resource)).To(Succeed())
		Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
	})

	It("should accept the legacy components without deployClusterGuard", func() {
		resource := newFalconDeployment("cg-off-legacy-on", map[string]interface{}{})
		Expect(k8sClient.Create(ctx, resource)).To(Succeed())
		Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
	})
})
