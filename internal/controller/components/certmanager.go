package components

import (
	"context"
	"fmt"
	"maps"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"slices"
	"strings"
)

// SyncCertificate creates desired, or replaces the spec and sets the labels of the existing Certificate when they
// drifted. cert-manager reissues the certificate when its spec changes. desired must carry its TypeMeta.
func SyncCertificate(ctx context.Context, r k8sutils.Reconciler, cfg BaseConfig, desired *certv1.Certificate) error {
	return syncCertManagerObject(ctx, r, cfg, desired, &certv1.Certificate{},
		func(e *certv1.Certificate) bool { return equality.Semantic.DeepEqual(e.Spec, desired.Spec) },
		func(e *certv1.Certificate) { e.Spec = desired.Spec })
}

// SyncIssuer creates desired, or replaces the spec and sets the labels of the existing Issuer when they drifted.
// desired must carry its TypeMeta.
func SyncIssuer(ctx context.Context, r k8sutils.Reconciler, cfg BaseConfig, desired *certv1.Issuer) error {
	return syncCertManagerObject(ctx, r, cfg, desired, &certv1.Issuer{},
		func(e *certv1.Issuer) bool { return equality.Semantic.DeepEqual(e.Spec, desired.Spec) },
		func(e *certv1.Issuer) { e.Spec = desired.Spec })
}

// syncCertManagerObject is the shared create-or-update loop of SyncCertificate and SyncIssuer.
func syncCertManagerObject[T client.Object](ctx context.Context, r k8sutils.Reconciler, cfg BaseConfig, desired, existing T,
	specEqual func(T) bool, setSpec func(T)) error {
	key := types.NamespacedName{Name: desired.GetName(), Namespace: desired.GetNamespace()}
	kind := desired.GetObjectKind().GroupVersionKind().Kind
	found, err := k8sutils.GetOrCreate(ctx, r, cfg.Request, cfg.Owner, cfg.Status, desired, existing, key,
		"Failed to get FalconClusterGuard cert-manager "+kind)
	if !found || err != nil {
		return err
	}
	// A same-named object from another install must not be taken over; cert-manager would issue into its Secret.
	if !metav1.IsControlledBy(existing, cfg.Owner) {
		return fmt.Errorf("%s %s/%s is not controlled by FalconClusterGuard %s", kind, key.Namespace, key.Name, cfg.Owner.GetName())
	}
	if specEqual(existing) && !LabelsDrifted(desired.GetLabels(), existing.GetLabels()) {
		return nil
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := pkgcommon.GetNamespacedObject(ctx, r, r.GetK8sReader(), key, existing); err != nil {
			return err
		}
		r.GetLog().V(1).Info("Updating FalconClusterGuard cert-manager object: spec or labels changed", "kind", kind, "name", key.Name)
		setSpec(existing)
		l := existing.GetLabels()
		if l == nil {
			l = map[string]string{}
		}
		maps.Copy(l, desired.GetLabels())
		existing.SetLabels(l)
		existing.GetObjectKind().SetGroupVersionKind(desired.GetObjectKind().GroupVersionKind())
		return k8sutils.Update(r, ctx, cfg.Request, r.GetLog(), cfg.Owner, cfg.Status, existing)
	})
}

// LabelsDrifted reports whether any desired label is missing from existing or has a different value.
func LabelsDrifted(desired, existing map[string]string) bool {
	for k, v := range desired {
		if existing[k] != v {
			return true
		}
	}
	return false
}

// IssuerRef converts spec.certManager.issuerRef to a cert-manager reference. It returns the zero reference when
// issuerRef is unset, which the CRD rejects while cert-manager is enabled.
func IssuerRef(cm falconv1alpha1.FalconClusterGuardCertManager) cmmeta.ObjectReference {
	if cm.IssuerRef == nil {
		return cmmeta.ObjectReference{}
	}
	return cmmeta.ObjectReference{Name: cm.IssuerRef.Name, Kind: cm.IssuerRef.Kind, Group: cm.IssuerRef.Group}
}

// CertificateReady reports whether the named Certificate has been issued. When it has not, reason and message
// describe why, for the CertManagerReady condition. A missing Certificate is reported as not issued yet.
func CertificateReady(ctx context.Context, r k8sutils.Reconciler, namespace, name string) (ready bool, reason, message string, err error) {
	cert := &certv1.Certificate{}
	err = pkgcommon.GetNamespacedObject(ctx, r, r.GetK8sReader(), types.NamespacedName{Name: name, Namespace: namespace}, cert)
	if err != nil && !apierrors.IsNotFound(err) {
		return false, "", "", err
	}
	if err == nil {
		for _, c := range cert.Status.Conditions {
			if c.Type != certv1.CertificateConditionReady {
				continue
			}
			if c.Status == cmmeta.ConditionTrue {
				return true, "", "", nil
			}
			return false, c.Reason, fmt.Sprintf("Certificate %s: %s", name, c.Message), nil
		}
	}
	return false, falconv1alpha1.ReasonProgressing, fmt.Sprintf("Certificate %s is not issued yet", name), nil
}

// IssuedByCertManager reports whether cert-manager wrote the Secret.
func IssuedByCertManager(s *corev1.Secret) bool {
	_, ok := s.Annotations[certv1.CertificateNameKey]
	return ok
}

// DeleteCertManagerSecrets deletes each named Secret that owner controls, or that cert-manager wrote for the
// Certificate of the same name. The FalconClusterGuard Certificates are named after their Secrets.
// cert-manager writes Secrets without an owner reference and keeps them after the Certificate is deleted, so
// DeleteOwned alone would leave them behind.
func DeleteCertManagerSecrets(ctx context.Context, r k8sutils.Reconciler, owner client.Object, namespace string, names ...string) error {
	return deleteSecrets(ctx, r, namespace, func(s *corev1.Secret) bool {
		return metav1.IsControlledBy(s, owner) || s.Annotations[certv1.CertificateNameKey] == s.Name
	}, names...)
}

// DeleteSelfSignedSecrets deletes each named Secret that owner controls and cert-manager did not write. It runs when
// cert-manager mode is turned on, before the Certificates are synced.
// cert-manager would otherwise take the Secrets over, reuse their private keys and, when the issuer publishes
// no CA, keep the self-signed ca.crt.
func DeleteSelfSignedSecrets(ctx context.Context, r k8sutils.Reconciler, owner client.Object, namespace string, names ...string) error {
	return deleteSecrets(ctx, r, namespace, func(s *corev1.Secret) bool {
		return metav1.IsControlledBy(s, owner) && !IssuedByCertManager(s)
	}, names...)
}

// deleteSecrets deletes each named Secret in namespace for which match returns true.
func deleteSecrets(ctx context.Context, r k8sutils.Reconciler, namespace string, match func(*corev1.Secret) bool, names ...string) error {
	for _, name := range names {
		s := &corev1.Secret{}
		if err := r.GetK8sReader().Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, s); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		if !match(s) {
			continue
		}
		r.GetLog().Info("Deleting FalconClusterGuard component resource", "kind", "Secret", "name", name, "namespace", namespace)
		if err := r.Delete(ctx, s); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// AdoptCertManagerSecret prepares a Secret that cert-manager wrote for an in-place self-signed update. It removes
// the cert-manager annotations, the cert-manager controller label and any owner reference to a cert-manager object,
// then makes owner the controller.
// k8sutils.Update sets no owner reference, so without this DeleteOwned and garbage collection skip the
// Secret. SetControllerReference fails while a Certificate is the controller, and a leftover
// cert-manager.io/certificate-name annotation would make the next pass treat the Secret as cert-manager's again.
func AdoptCertManagerSecret(scheme *runtime.Scheme, owner client.Object, s *corev1.Secret) error {
	group := certv1.SchemeGroupVersion.Group
	maps.DeleteFunc(s.Annotations, func(k, _ string) bool { return strings.HasPrefix(k, group+"/") })
	delete(s.Labels, certv1.PartOfCertManagerControllerLabelKey)
	s.OwnerReferences = slices.DeleteFunc(s.OwnerReferences, func(ref metav1.OwnerReference) bool {
		gv, err := schema.ParseGroupVersion(ref.APIVersion)
		return err == nil && gv.Group == group
	})
	return controllerutil.SetControllerReference(owner, s, scheme)
}
