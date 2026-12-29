package controllers

import (
	"context"
	"strings"
	"testing"

	"slices"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	commonctrl "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/tls"
	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const cmNamespace = "falcon-system"

// certManagerTestCerts lists every Certificate of a full install, issuing CA first.
var certManagerTestCerts = []string{common.ClusterGuardGRPCCACertificateName, common.ClusterGuardControllerAPITLSSecretName,
	common.ClusterGuardNodeSensorTLSSecretName, common.ClusterGuardControllerTLSSecretName, common.FCGImageAnalyzerTLSSecretName}

// newCertManagerReconciler returns a reconciler and its client for an FCG with cert-manager enabled.
func newCertManagerReconciler(t *testing.T, installed bool) (*FalconClusterGuardReconciler, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	_ = certv1.AddToScheme(scheme)
	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
		Spec: falconv1alpha1.FalconClusterGuardSpec{
			InstallNamespace: cmNamespace,
			Image:            "registry.example.com/falcon-clusterguard:1.0",
			Registry:         falconv1alpha1.FalconClusterGuardRegistrySpec{Type: falconv1alpha1.RegistryTypeFalconClusterGuardPrivate},
			Falcon:           falconv1alpha1.FalconClusterGuardFalconSensor{CID: ptr.To("1234567890ABCDEF1234567890ABCDEF-12")},
			ImageAnalyzer:    falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{Enabled: ptr.To(true)},
			CertManager: falconv1alpha1.FalconClusterGuardCertManager{
				Enabled:   ptr.To(true),
				IssuerRef: &falconv1alpha1.FalconClusterGuardIssuerRef{Name: "ca", Kind: certv1.ClusterIssuerKind, Group: "cert-manager.io"},
			},
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fcg).
		WithStatusSubresource(fcg, &certv1.Certificate{}).Build()
	return &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme, log: logr.Discard(),
		CertManagerInstalled: installed}, c
}

// reconcileFCG runs one Reconcile and returns its result and the persisted FCG.
func reconcileFCG(t *testing.T, r *FalconClusterGuardReconciler, c client.Client) (ctrl.Result, *falconv1alpha1.FalconClusterGuard) {
	t.Helper()
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-fcg"}}
	result, err := r.Reconcile(context.Background(), req)
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	fcg := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(context.Background(), req.NamespacedName, fcg); err != nil {
		t.Fatal(err)
	}
	return result, fcg
}

// setCertificateReady writes the Ready condition cert-manager would set on the named Certificate.
func setCertificateReady(t *testing.T, c client.Client, name string, status cmmeta.ConditionStatus, reason, message string) {
	t.Helper()
	cert := &certv1.Certificate{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: name, Namespace: cmNamespace}, cert); err != nil {
		t.Fatalf("get Certificate %s: %v", name, err)
	}
	cert.Status.Conditions = []certv1.CertificateCondition{{Type: certv1.CertificateConditionReady, Status: status, Reason: reason, Message: message}}
	if err := c.Status().Update(context.Background(), cert); err != nil {
		t.Fatal(err)
	}
}

// exists reports whether obj, a namespaced object in cmNamespace, exists.
func exists(t *testing.T, c client.Client, name string, obj client.Object) bool {
	t.Helper()
	err := c.Get(context.Background(), types.NamespacedName{Name: name, Namespace: cmNamespace}, obj)
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestReconcileCertManagerNotInstalled(t *testing.T) {
	r, c := newCertManagerReconciler(t, false)
	result, fcg := reconcileFCG(t, r, c)
	if result != (ctrl.Result{}) {
		t.Errorf("result = %+v, want no requeue", result)
	}
	cond := meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != falconv1alpha1.ReasonCertManagerNotInstalled ||
		!strings.Contains(cond.Message, "restart the operator") {
		t.Errorf("CertManagerReady = %+v", cond)
	}
	if exists(t, c, common.ClusterGuardControllerDeploymentName, &appsv1.Deployment{}) ||
		exists(t, c, common.ClusterGuardNodeSensorDaemonSetName, &appsv1.DaemonSet{}) {
		t.Error("a workload was built while cert-manager is not installed")
	}
}

func TestReconcileCertManagerGatesOnReadiness(t *testing.T) {
	r, c := newCertManagerReconciler(t, true)

	result, fcg := reconcileFCG(t, r, c)
	if result.RequeueAfter != commonctrl.WorkloadNotReadyRequeue {
		t.Errorf("RequeueAfter = %v, want %v", result.RequeueAfter, commonctrl.WorkloadNotReadyRequeue)
	}
	cond := meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != falconv1alpha1.ReasonProgressing ||
		cond.Message != "Certificate falcon-grpc-ca is not issued yet" {
		t.Errorf("CertManagerReady before issuance = %+v", cond)
	}
	for _, name := range certManagerTestCerts {
		if !exists(t, c, name, &certv1.Certificate{}) {
			t.Errorf("Certificate %s was not created", name)
		}
	}
	for _, name := range []string{common.ClusterGuardGRPCSelfSignedIssuerName, common.ClusterGuardGRPCCAIssuerName} {
		if !exists(t, c, name, &certv1.Issuer{}) {
			t.Errorf("Issuer %s was not created", name)
		}
	}
	if exists(t, c, common.ClusterGuardControllerDeploymentName, &appsv1.Deployment{}) {
		t.Error("controller Deployment was built before its Certificates were issued")
	}
	for _, name := range []string{common.ClusterGuardControllerAPICASecretName, common.ClusterGuardControllerTLSSecretName} {
		if exists(t, c, name, &corev1.Secret{}) {
			t.Errorf("self-signed Secret %s was written in cert-manager mode", name)
		}
	}

	for _, name := range certManagerTestCerts {
		setCertificateReady(t, c, name, cmmeta.ConditionTrue, "Ready", "")
	}
	setCertificateReady(t, c, common.ClusterGuardControllerAPITLSSecretName, cmmeta.ConditionFalse, "Failed", "issuer not found")
	_, fcg = reconcileFCG(t, r, c)
	cond = meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady)
	if cond == nil || cond.Reason != "Failed" || cond.Message != "Certificate falcon-api-tls: issuer not found" {
		t.Errorf("CertManagerReady with a failed Certificate = %+v", cond)
	}

	setCertificateReady(t, c, common.ClusterGuardControllerAPITLSSecretName, cmmeta.ConditionTrue, "Ready", "")
	_, fcg = reconcileFCG(t, r, c)
	if !meta.IsStatusConditionTrue(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady) {
		t.Errorf("CertManagerReady once issued = %+v", meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady))
	}
	for _, name := range []string{common.ClusterGuardControllerDeploymentName, common.FCGImageAnalyzerDeploymentName} {
		if !exists(t, c, name, &appsv1.Deployment{}) {
			t.Errorf("Deployment %s was not built once the Certificates were issued", name)
		}
	}
}

// updateFCG applies mutate to the stored FCG.
func updateFCG(t *testing.T, c client.Client, mutate func(*falconv1alpha1.FalconClusterGuard)) {
	t.Helper()
	fcg := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: "test-fcg"}, fcg); err != nil {
		t.Fatal(err)
	}
	mutate(fcg)
	if err := c.Update(context.Background(), fcg); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileCertManagerKeepsFinalizer(t *testing.T) {
	r, c := newCertManagerReconciler(t, true)
	// With every component disabled, the finalizer can only come from cert-manager mode, and no component
	// requeues before the node sensor branch that removes it.
	updateFCG(t, c, func(fcg *falconv1alpha1.FalconClusterGuard) {
		fcg.Spec.NodeSensor.Enabled = ptr.To(false)
		fcg.Spec.ImageAnalyzer.Enabled = ptr.To(false)
		fcg.Spec.ClusterGuardControllerConfig.DisableClusterGuardController = falconv1alpha1.DisableClusterGuardControllerAck
	})

	_, fcg := reconcileFCG(t, r, c)
	if !slices.Contains(fcg.Finalizers, common.FalconFinalizer) {
		t.Fatalf("finalizers = %v, want %q in cert-manager mode", fcg.Finalizers, common.FalconFinalizer)
	}

	updateFCG(t, c, func(fcg *falconv1alpha1.FalconClusterGuard) { fcg.Spec.CertManager.Enabled = ptr.To(false) })
	_, fcg = reconcileFCG(t, r, c)
	if slices.Contains(fcg.Finalizers, common.FalconFinalizer) {
		t.Errorf("finalizers = %v, want none once cert-manager and the node sensor are off", fcg.Finalizers)
	}
}

func TestFinalizeDeletesCertManagerSecrets(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	_ = certv1.AddToScheme(scheme)
	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg", Finalizers: []string{common.FalconFinalizer},
			DeletionTimestamp: ptr.To(metav1.Now())},
		Spec: falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: cmNamespace},
	}
	issued := func(name string) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cmNamespace,
			Annotations: map[string]string{certv1.CertificateNameKey: name}}}
	}
	objs := []client.Object{fcg}
	var deleted []client.Object
	for _, name := range certManagerTestCerts {
		cert := &certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cmNamespace}}
		if err := ctrl.SetControllerReference(fcg, cert, scheme); err != nil {
			t.Fatal(err)
		}
		deleted = append(deleted, cert, issued(name))
	}
	unrelated := issued("unrelated")
	objs = append(append(objs, deleted...), unrelated)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithStatusSubresource(fcg).Build()
	r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme, log: logr.Discard(), CertManagerInstalled: true}

	result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: fcg.Name}})
	if err != nil || result != (ctrl.Result{}) {
		t.Fatalf("Reconcile() = %+v, %v; want no requeue and no error", result, err)
	}
	for _, obj := range deleted {
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); !apierrors.IsNotFound(err) {
			t.Errorf("%T %s: Get error = %v, want NotFound", obj, obj.GetName(), err)
		}
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(unrelated), &corev1.Secret{}); err != nil {
		t.Errorf("Secret unrelated was not kept: %v", err)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: fcg.Name}, &falconv1alpha1.FalconClusterGuard{}); !apierrors.IsNotFound(err) {
		t.Errorf("FalconClusterGuard: Get error = %v, want NotFound once the finalizer is removed", err)
	}
}

func TestReconcileCertManagerModeSwitch(t *testing.T) {
	ctx := context.Background()
	r, c := newCertManagerReconciler(t, true)
	selfSigned := []string{common.ClusterGuardControllerTLSSecretName, common.ClusterGuardControllerAPICASecretName,
		common.ClusterGuardControllerAPITLSSecretName, common.ClusterGuardNodeSensorTLSSecretName, common.FCGImageAnalyzerTLSSecretName}
	secret := func(name string) *corev1.Secret {
		t.Helper()
		s := &corev1.Secret{}
		if !exists(t, c, name, s) {
			t.Fatalf("Secret %s does not exist", name)
		}
		return s
	}
	setEnabled := func(enabled bool) {
		updateFCG(t, c, func(fcg *falconv1alpha1.FalconClusterGuard) { fcg.Spec.CertManager.Enabled = ptr.To(enabled) })
	}

	setEnabled(false)
	reconcileFCG(t, r, c)
	for _, name := range selfSigned {
		secret(name)
	}

	// Self-signed to cert-manager: the self-signed Secrets go before cert-manager can take them over.
	setEnabled(true)
	reconcileFCG(t, r, c)
	for _, name := range selfSigned {
		if exists(t, c, name, &corev1.Secret{}) {
			t.Errorf("self-signed Secret %s was kept in cert-manager mode", name)
		}
	}

	// The fake client runs no cert-manager, so write the Secrets it would issue: annotated, fao label, controlled by
	// their Certificate.
	for _, name := range certManagerTestCerts {
		s := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cmNamespace,
				Annotations: map[string]string{certv1.CertificateNameKey: name},
				Labels:      map[string]string{certv1.PartOfCertManagerControllerLabelKey: "true"},
				OwnerReferences: []metav1.OwnerReference{{APIVersion: certv1.SchemeGroupVersion.String(),
					Kind: certv1.CertificateKind, Name: name, UID: "uid-cert-" + types.UID(name), Controller: ptr.To(true)}}},
			Type: corev1.SecretTypeTLS,
			Data: map[string][]byte{"tls.crt": []byte("issued-" + name), "tls.key": []byte("issued"), "ca.crt": []byte("issued")},
		}
		if err := c.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		setCertificateReady(t, c, name, cmmeta.ConditionTrue, "Ready", "")
	}
	_, fcg := reconcileFCG(t, r, c)
	if !meta.IsStatusConditionTrue(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady) {
		t.Fatalf("CertManagerReady = %+v, want True", meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady))
	}
	for _, name := range certManagerTestCerts {
		if got := string(secret(name).Data["tls.crt"]); got != "issued-"+name {
			t.Errorf("Secret %s written by cert-manager was changed in cert-manager mode", name)
		}
	}

	// cert-manager to self-signed.
	setEnabled(false)
	_, fcg = reconcileFCG(t, r, c)
	if cond := meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady); cond != nil {
		t.Errorf("CertManagerReady = %+v, want it removed", cond)
	}
	for _, name := range certManagerTestCerts {
		if exists(t, c, name, &certv1.Certificate{}) {
			t.Errorf("Certificate %s was kept after cert-manager was turned off", name)
		}
	}
	for _, name := range []string{common.ClusterGuardGRPCSelfSignedIssuerName, common.ClusterGuardGRPCCAIssuerName} {
		if exists(t, c, name, &certv1.Issuer{}) {
			t.Errorf("Issuer %s was kept after cert-manager was turned off", name)
		}
	}
	if exists(t, c, common.ClusterGuardGRPCCACertificateName, &corev1.Secret{}) {
		t.Error("the gRPC CA Secret, which holds the CA private key, was kept after cert-manager was turned off")
	}
	for _, name := range selfSigned {
		s := secret(name)
		if components.IssuedByCertManager(s) || s.Labels[certv1.PartOfCertManagerControllerLabelKey] != "" {
			t.Errorf("Secret %s kept cert-manager metadata: annotations %v, labels %v", name, s.Annotations, s.Labels)
		}
		if len(s.OwnerReferences) != 1 || !metav1.IsControlledBy(s, fcg) {
			t.Errorf("Secret %s owner references = %+v, want the FalconClusterGuard as the only controller", name, s.OwnerReferences)
		}
	}
	for _, name := range []string{common.ClusterGuardControllerTLSSecretName, common.FCGImageAnalyzerTLSSecretName} {
		if len(secret(name).Data["ca.crt"]) == 0 || string(secret(name).Data["ca.crt"]) == "issued" {
			t.Errorf("Secret %s has no self-signed ca.crt", name)
		}
	}
	ca := secret(common.ClusterGuardControllerAPICASecretName).Data["ca.crt"]
	for _, name := range []string{common.ClusterGuardControllerAPITLSSecretName, common.ClusterGuardNodeSensorTLSSecretName} {
		if err := tls.FCGCheckSignedBy(secret(name).Data["tls.crt"], ca); err != nil {
			t.Errorf("%s is not signed by %s: %v", name, common.ClusterGuardControllerAPICASecretName, err)
		}
	}
}
