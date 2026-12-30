package controllers

import (
	"context"
	"encoding/json"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
)

// validClusterGuard returns a FalconClusterGuard that passes the falconSecret validation, so a test of another field
// is not rejected for the credentials.
func validClusterGuard(name string) *falconv1alpha1.FalconClusterGuard {
	return &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: falconv1alpha1.FalconClusterGuardSpec{
			FalconSecret: falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "falcon-secret"},
		},
	}
}

var _ = Describe("FalconClusterGuard Controller", func() {
	Context("When reconciling a resource", func() {
		const (
			resourceName      = "test-resource"
			resourceNamespace = "default"
		)

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: resourceNamespace,
		}
		falconclusterguard := &falconv1alpha1.FalconClusterGuard{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind FalconClusterGuard")
			err := k8sClient.Get(ctx, typeNamespacedName, falconclusterguard)
			if err != nil && errors.IsNotFound(err) {
				resource := &falconv1alpha1.FalconClusterGuard{
					ObjectMeta: metav1.ObjectMeta{
						Name:      resourceName,
						Namespace: resourceNamespace,
					},
					// A private registry needs no Falcon API credentials, so admission accepts it without a falconSecret.
					Spec: falconv1alpha1.FalconClusterGuardSpec{
						Registry: falconv1alpha1.FalconClusterGuardRegistrySpec{Type: falconv1alpha1.RegistryTypeFalconClusterGuardPrivate},
					},
				}
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			}
		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &falconv1alpha1.FalconClusterGuard{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance FalconClusterGuard")
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
		It("should successfully reconcile the resource", func() {
			By("Reconciling the created resource")
			controllerReconciler := &FalconClusterGuardReconciler{
				Client:        k8sClient,
				Reader:        k8sClient,
				RuntimeScheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			// Without Falcon.CID or FalconAPI credentials the reconciler returns an error
			// rather than panicking; verify it is a CID resolution error.
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("cannot resolve CID"))
		})
	})

	Context("When validating the guardian proxy configuration", func() {
		ctx := context.Background()

		newClusterGuard := func(name string, proxy falconv1alpha1.FalconClusterGuardGuardianProxy) *falconv1alpha1.FalconClusterGuard {
			resource := validClusterGuard(name)
			resource.Spec.NodeSensor.Guardian.Proxy = proxy
			return resource
		}

		It("should reject an enabled proxy without a port", func() {
			enabled := true
			resource := newClusterGuard("guardian-proxy-no-port", falconv1alpha1.FalconClusterGuardGuardianProxy{
				Enabled: &enabled,
			})
			err := k8sClient.Create(ctx, resource)
			Expect(err).To(HaveOccurred())
			Expect(errors.IsInvalid(err)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring("port is required when the guardian proxy is enabled"))
		})

		It("should accept an enabled proxy with a port", func() {
			enabled := true
			port := int32(48080)
			resource := newClusterGuard("guardian-proxy-with-port", falconv1alpha1.FalconClusterGuardGuardianProxy{
				Enabled: &enabled,
				Port:    &port,
			})
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		It("should accept a disabled proxy without a port", func() {
			enabled := false
			resource := newClusterGuard("guardian-proxy-disabled", falconv1alpha1.FalconClusterGuardGuardianProxy{
				Enabled: &enabled,
			})
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
	})

	Context("When validating the cert-manager configuration", func() {
		ctx := context.Background()

		newClusterGuard := func(name string, cm falconv1alpha1.FalconClusterGuardCertManager) *falconv1alpha1.FalconClusterGuard {
			resource := validClusterGuard(name)
			resource.Spec.CertManager = cm
			return resource
		}

		It("should reject cert-manager enabled without an issuerRef", func() {
			err := k8sClient.Create(ctx, newClusterGuard("cm-no-issuer", falconv1alpha1.FalconClusterGuardCertManager{
				Enabled: ptr.To(true),
			}))
			Expect(err).To(HaveOccurred())
			Expect(errors.IsInvalid(err)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring("issuerRef is required when cert-manager is enabled"))
		})

		It("should reject an empty issuer name", func() {
			err := k8sClient.Create(ctx, newClusterGuard("cm-empty-name", falconv1alpha1.FalconClusterGuardCertManager{
				Enabled:   ptr.To(true),
				IssuerRef: &falconv1alpha1.FalconClusterGuardIssuerRef{},
			}))
			Expect(errors.IsInvalid(err)).To(BeTrue())
		})

		It("should reject an unknown issuer kind", func() {
			err := k8sClient.Create(ctx, newClusterGuard("cm-bad-kind", falconv1alpha1.FalconClusterGuardCertManager{
				Enabled:   ptr.To(true),
				IssuerRef: &falconv1alpha1.FalconClusterGuardIssuerRef{Name: "ca", Kind: "Foo"},
			}))
			Expect(errors.IsInvalid(err)).To(BeTrue())
		})

		It("should default the issuer kind and group", func() {
			resource := newClusterGuard("cm-defaults", falconv1alpha1.FalconClusterGuardCertManager{
				Enabled:   ptr.To(true),
				IssuerRef: &falconv1alpha1.FalconClusterGuardIssuerRef{Name: "ca"},
			})
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			got := &falconv1alpha1.FalconClusterGuard{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: resource.Name}, got)).To(Succeed())
			Expect(got.Spec.CertManager.IssuerRef.Kind).To(Equal("Issuer"))
			Expect(got.Spec.CertManager.IssuerRef.Group).To(Equal("cert-manager.io"))
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		It("should accept cert-manager disabled without an issuerRef", func() {
			resource := newClusterGuard("cm-disabled", falconv1alpha1.FalconClusterGuardCertManager{
				Enabled: ptr.To(false),
			})
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
	})

	Context("When validating the node sensor priority class", func() {
		ctx := context.Background()

		newClusterGuard := func(name string, gke *bool, pc falconv1alpha1.FalconClusterGuardPriorityClassConfig) *falconv1alpha1.FalconClusterGuard {
			resource := validClusterGuard(name)
			// GKE Autopilot only accepts the falconSecret names its allowlist lists.
			resource.Spec.FalconSecret.SecretName = "falcon-clusterguard-secret"
			resource.Spec.NodeSensor.GKE.Enabled = gke
			resource.Spec.NodeSensor.PriorityClass = pc
			return resource
		}

		DescribeTable("should reject priorityClass.value when the operator does not deploy the PriorityClass",
			func(name string, gke *bool, pc falconv1alpha1.FalconClusterGuardPriorityClassConfig) {
				err := k8sClient.Create(ctx, newClusterGuard(name, gke, pc))
				Expect(errors.IsInvalid(err)).To(BeTrue())
				Expect(err.Error()).To(ContainSubstring("priorityClass.value requires"))
			},
			Entry("value only", "pc-value-only", nil,
				falconv1alpha1.FalconClusterGuardPriorityClassConfig{Value: ptr.To(int32(1000))}),
			Entry("deploy false", "pc-value-deploy-false", nil,
				falconv1alpha1.FalconClusterGuardPriorityClassConfig{Deploy: ptr.To(false), Value: ptr.To(int32(1000))}),
			Entry("GKE Autopilot with a name", "pc-value-gke-name", ptr.To(true),
				falconv1alpha1.FalconClusterGuardPriorityClassConfig{Name: "existing", Value: ptr.To(int32(1000))}),
			Entry("GKE Autopilot false", "pc-value-gke-false", ptr.To(false),
				falconv1alpha1.FalconClusterGuardPriorityClassConfig{Value: ptr.To(int32(1000))}),
		)

		DescribeTable("should accept a value for a priority class the operator deploys",
			func(name string, gke *bool, pc falconv1alpha1.FalconClusterGuardPriorityClassConfig) {
				resource := newClusterGuard(name, gke, pc)
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
				Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
			},
			Entry("deploy", "pc-value-deploy", nil,
				falconv1alpha1.FalconClusterGuardPriorityClassConfig{Deploy: ptr.To(true), Value: ptr.To(int32(1000))}),
			Entry("GKE Autopilot", "pc-value-gke", ptr.To(true),
				falconv1alpha1.FalconClusterGuardPriorityClassConfig{Value: ptr.To(int32(1000))}),
		)
	})

	Context("When validating the controller ports", func() {
		ctx := context.Background()

		newClusterGuard := func(name string, containerPort, watcherPort *int32) *falconv1alpha1.FalconClusterGuard {
			resource := validClusterGuard(name)
			resource.Spec.ClusterGuardControllerConfig.ContainerPort = containerPort
			resource.Spec.ClusterGuardControllerConfig.WatcherPort = watcherPort
			return resource
		}

		DescribeTable("should reject privileged ports",
			func(name string, containerPort, watcherPort *int32) {
				err := k8sClient.Create(ctx, newClusterGuard(name, containerPort, watcherPort))
				Expect(err).To(HaveOccurred())
				Expect(errors.IsInvalid(err)).To(BeTrue(), err.Error())
			},
			Entry("containerPort 0", "port-container-zero", ptr.To(int32(0)), nil),
			Entry("containerPort 1023", "port-container-1023", ptr.To(int32(1023)), nil),
			Entry("watcherPort 0", "port-watcher-zero", nil, ptr.To(int32(0))),
			Entry("watcherPort 1023", "port-watcher-1023", nil, ptr.To(int32(1023))),
		)

		It("should accept port 1024", func() {
			resource := newClusterGuard("port-1024", ptr.To(int32(1024)), ptr.To(int32(1025)))
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
	})

	Context("When validating the internal build stage", func() {
		ctx := context.Background()

		It("should default the build stage to release", func() {
			resource := validClusterGuard("build-stage-default")
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(resource.Spec.Internal.BuildStage).To(Equal(falconv1alpha1.BuildStageRelease))
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		It("should accept the stage build stage", func() {
			resource := validClusterGuard("build-stage-stage")
			resource.Spec.Internal.BuildStage = falconv1alpha1.BuildStageStage
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(resource.Spec.Internal.BuildStage).To(Equal(falconv1alpha1.BuildStageStage))
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		It("should reject an unknown build stage", func() {
			resource := validClusterGuard("build-stage-unknown")
			resource.Spec.Internal.BuildStage = "nightly"
			err := k8sClient.Create(ctx, resource)
			Expect(err).To(HaveOccurred())
			Expect(errors.IsInvalid(err)).To(BeTrue())
		})
	})

	Context("When validating value formats", func() {
		ctx := context.Background()

		// Unstructured so values the Go types cannot express (string ports, day durations) reach the API server.
		// The falconSecret satisfies the credentials validation, so only the value under test can be rejected.
		newClusterGuard := func(name string, spec map[string]interface{}) *unstructured.Unstructured {
			spec["falconSecret"] = map[string]interface{}{"enabled": true, "namespace": "falcon-secrets", "secretName": "falcon-secret"}
			resource := &unstructured.Unstructured{Object: map[string]interface{}{"spec": spec}}
			resource.SetGroupVersionKind(falconv1alpha1.GroupVersion.WithKind("FalconClusterGuard"))
			resource.SetName(name)
			return resource
		}

		DescribeTable("should reject values the operator cannot decode or parse",
			func(name string, spec map[string]interface{}) {
				err := k8sClient.Create(ctx, newClusterGuard(name, spec))
				Expect(err).To(HaveOccurred())
				Expect(errors.IsInvalid(err)).To(BeTrue(), err.Error())
			},
			Entry("string containerPort", "format-string-port",
				map[string]interface{}{"controller": map[string]interface{}{"containerPort": "4443"}}),
			Entry("string replicas", "format-string-replicas",
				map[string]interface{}{"controller": map[string]interface{}{"replicas": "2"}}),
			Entry("string tls validity", "format-string-validity",
				map[string]interface{}{"controller": map[string]interface{}{"tls": map[string]interface{}{"validity": "365"}}}),
			Entry("day cleanupTimeout", "format-day-cleanup",
				map[string]interface{}{"nodeSensor": map[string]interface{}{"cleanupTimeout": "1d"}}),
			Entry("day snapshotsInterval", "format-day-snapshots",
				map[string]interface{}{"controller": map[string]interface{}{"snapshotsInterval": "1d"}}),
			Entry("zero snapshotsInterval", "format-zero-snapshots",
				map[string]interface{}{"controller": map[string]interface{}{"snapshotsInterval": "0s"}}),
			Entry("cpu with leading letters", "format-bad-cpu",
				map[string]interface{}{"nodeSensor": map[string]interface{}{"resources": map[string]interface{}{"limits": map[string]interface{}{"cpu": "abc1"}}}}),
			Entry("memory with repeated suffix", "format-bad-memory",
				map[string]interface{}{"nodeSensor": map[string]interface{}{"resources": map[string]interface{}{"requests": map[string]interface{}{"memory": "500MiMi"}}}}),
			Entry("non-numeric sizeLimit", "format-bad-sizelimit",
				map[string]interface{}{"imageAnalyzer": map[string]interface{}{"sizeLimit": "big"}}),
		)

		It("should accept valid quantities and durations", func() {
			resource := validClusterGuard("format-valid")
			resource.Spec.NodeSensor.CleanupTimeout = &metav1.Duration{Duration: 90 * time.Minute}
			resource.Spec.NodeSensor.SensorResources = falconv1alpha1.FalconClusterGuardResources{
				Limits:   falconv1alpha1.FalconClusterGuardResourceList{CPU: "1", Memory: "1024Mi"},
				Requests: falconv1alpha1.FalconClusterGuardResourceList{CPU: "300m", Memory: "524288Ki", EphemeralStorage: "0.5G"},
			}
			resource.Spec.ClusterGuardControllerConfig.SnapshotsInterval = &metav1.Duration{Duration: 22 * time.Hour}
			resource.Spec.ImageAnalyzer.VolumeSizeLimit = "50Gi"
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
	})

	Context("When validating the falconSecret requirement", func() {
		ctx := context.Background()

		// Unstructured so fields left out of the manifest take their CRD defaults, as they do from kubectl apply.
		newClusterGuard := func(name string, spec map[string]interface{}) *unstructured.Unstructured {
			resource := &unstructured.Unstructured{Object: map[string]interface{}{"spec": spec}}
			resource.SetGroupVersionKind(falconv1alpha1.GroupVersion.WithKind("FalconClusterGuard"))
			resource.SetName(name)
			return resource
		}
		falconSecret := func(enabled bool) map[string]interface{} {
			return map[string]interface{}{"enabled": enabled, "namespace": "falcon-secrets", "secretName": "falcon-secret"}
		}
		private := map[string]interface{}{"type": "private"}

		It("should default internal and certManager when they are left out of the manifest", func() {
			resource := newClusterGuard("defaults-internal-certmanager", map[string]interface{}{"falconSecret": falconSecret(true)})
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			defer func() { Expect(k8sClient.Delete(ctx, resource)).To(Succeed()) }()

			spec := resource.Object["spec"].(map[string]interface{})
			Expect(spec).To(HaveKeyWithValue("internal", HaveKeyWithValue("buildStage", "release")))
			Expect(spec).To(HaveKeyWithValue("certManager", HaveKeyWithValue("enabled", false)))
		})

		DescribeTable("should reject a missing falconSecret when the Falcon API is needed",
			func(name string, spec map[string]interface{}) {
				err := k8sClient.Create(ctx, newClusterGuard(name, spec))
				Expect(err).To(HaveOccurred())
				Expect(errors.IsInvalid(err)).To(BeTrue(), err.Error())
				Expect(err.Error()).To(ContainSubstring("falconSecret.enabled must be true"))
			},
			Entry("everything defaulted (crowdstrike registry)", "secret-defaults", map[string]interface{}{}),
			Entry("explicit crowdstrike registry", "secret-crowdstrike", map[string]interface{}{"registry": map[string]interface{}{"type": "crowdstrike"}}),
			Entry("crowdstrike registry with falconSecret disabled", "secret-disabled",
				map[string]interface{}{"falconSecret": falconSecret(false)}),
			Entry("private registry with the image analyzer", "secret-private-iar",
				map[string]interface{}{"registry": private, "imageAnalyzer": map[string]interface{}{"enabled": true}}),
		)

		DescribeTable("should accept a configuration that does not need the Falcon API or provides the falconSecret",
			func(name string, spec map[string]interface{}) {
				resource := newClusterGuard(name, spec)
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
				Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
			},
			Entry("private registry without a falconSecret", "secret-private", map[string]interface{}{"registry": private}),
			Entry("private registry with the image analyzer disabled", "secret-private-iar-off",
				map[string]interface{}{"registry": private, "imageAnalyzer": map[string]interface{}{"enabled": false}}),
			Entry("crowdstrike registry with a falconSecret", "secret-enabled", map[string]interface{}{"falconSecret": falconSecret(true)}),
			Entry("private registry with the image analyzer and a falconSecret", "secret-private-iar-secret",
				map[string]interface{}{"registry": private, "imageAnalyzer": map[string]interface{}{"enabled": true}, "falconSecret": falconSecret(true)}),
		)

		DescribeTable("should reject an enabled falconSecret that does not name a secret",
			func(name string, secret map[string]interface{}) {
				err := k8sClient.Create(ctx, newClusterGuard(name, map[string]interface{}{"registry": private, "falconSecret": secret}))
				Expect(err).To(HaveOccurred())
				Expect(errors.IsInvalid(err)).To(BeTrue(), err.Error())
				Expect(err.Error()).To(ContainSubstring("falconSecret.namespace and falconSecret.secretName are required"))
			},
			Entry("no namespace", "secret-no-namespace", map[string]interface{}{"enabled": true, "secretName": "falcon-secret"}),
			Entry("no secretName", "secret-no-name", map[string]interface{}{"enabled": true, "namespace": "falcon-secrets"}),
			Entry("empty namespace", "secret-empty-namespace",
				map[string]interface{}{"enabled": true, "namespace": "", "secretName": "falcon-secret"}),
		)

		autopilotSpec := func(secretName string) map[string]interface{} {
			return map[string]interface{}{
				"registry":     private,
				"nodeSensor":   map[string]interface{}{"gke": map[string]interface{}{"autopilot": true}},
				"falconSecret": map[string]interface{}{"enabled": true, "namespace": "falcon-system", "secretName": secretName},
			}
		}

		// The GKE Autopilot WorkloadAllowlist matches the sensor container's secretRef name.
		It("should reject GKE Autopilot with a falconSecret name the allowlist does not list", func() {
			err := k8sClient.Create(ctx, newClusterGuard("autopilot-bad-name", autopilotSpec("my-creds")))
			Expect(err).To(HaveOccurred())
			Expect(errors.IsInvalid(err)).To(BeTrue(), err.Error())
			Expect(err.Error()).To(ContainSubstring("falcon-clusterguard-secret"))
			Expect(err.Error()).To(ContainSubstring("falcon-node-sensor-secret"))
		})

		DescribeTable("should accept GKE Autopilot with an allowlisted falconSecret name",
			func(name, secretName string) {
				resource := newClusterGuard(name, autopilotSpec(secretName))
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
				Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
			},
			Entry("the recommended name", "autopilot-fcg-name", "falcon-clusterguard-secret"),
			Entry("the legacy node sensor name", "autopilot-legacy-name", "falcon-node-sensor-secret"),
		)

		It("should not restrict the falconSecret name without GKE Autopilot", func() {
			spec := autopilotSpec("my-creds")
			spec["nodeSensor"] = map[string]interface{}{"gke": map[string]interface{}{"autopilot": false}}
			resource := newClusterGuard("no-autopilot-any-name", spec)
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		It("should not restrict the falconSecret name when the node sensor is disabled", func() {
			spec := autopilotSpec("my-creds")
			spec["nodeSensor"] = map[string]interface{}{"enabled": false, "gke": map[string]interface{}{"autopilot": true}}
			resource := newClusterGuard("autopilot-sensor-off", spec)
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		It("should accept a disabled falconSecret without a name", func() {
			resource := newClusterGuard("secret-disabled-unnamed", map[string]interface{}{"registry": private, "falconSecret": map[string]interface{}{"enabled": false}})
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		// kubectl validates strictly by default and the server prunes the fields otherwise, so a credential in the
		// manifest is either refused or dropped, and never stored.
		DescribeTable("should refuse or drop inline credentials, which FalconClusterGuard no longer has fields for",
			func(name string, spec map[string]interface{}, secret string) {
				spec["registry"] = private

				err := k8sClient.Create(ctx, newClusterGuard(name+"-strict", spec), client.FieldValidation("Strict"))
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("unknown field"))

				resource := newClusterGuard(name, spec)
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
				stored, err := json.Marshal(resource.Object)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(stored)).NotTo(ContainSubstring(secret))
				Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
			},
			Entry("falcon_api.client_id", "inline-client-id",
				map[string]interface{}{"falcon_api": map[string]interface{}{"client_id": "inline-secret-value"}}, "inline-secret-value"),
			Entry("falcon_api.client_secret", "inline-client-secret",
				map[string]interface{}{"falcon_api": map[string]interface{}{"client_secret": "inline-secret-value"}}, "inline-secret-value"),
			Entry("falcon.provisioning_token", "inline-token",
				map[string]interface{}{"falcon": map[string]interface{}{"provisioning_token": "abcd1234"}}, "abcd1234"),
			Entry("controller.falcon.provisioning_token", "inline-controller-token",
				map[string]interface{}{"controller": map[string]interface{}{"falcon": map[string]interface{}{"provisioning_token": "abcd1234"}}}, "abcd1234"),
			Entry("nodeSensor.falcon.provisioning_token", "inline-node-token",
				map[string]interface{}{"nodeSensor": map[string]interface{}{"falcon": map[string]interface{}{"provisioning_token": "abcd1234"}}}, "abcd1234"),
		)
	})
})
