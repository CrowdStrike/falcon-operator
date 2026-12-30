package falcon

import (
	"context"
	"fmt"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

var _ = Describe("FalconImageAnalyzer controller", func() {
	Context("FalconImageAnalyzer controller test", func() {

		const ImageAnalyzerName = "test-falconimageanalyzer"
		const ImageAnalyzerNamespace = "falcon-image-analyzer"
		// The namespaceCounter is a way to create a unique namespace for each test. Namespaces in tests are not reusable.
		// ref: https://book.kubebuilder.io/reference/envtest.html#namespace-usage-limitation
		namespaceCounter := 0
		var testNamespace corev1.Namespace
		var imageAnalyzerNamespacedName types.NamespacedName

		imageAnalyzerImage := "example.com/image:test"
		falconCID := "1234567890ABCDEF1234567890ABCDEF-12"
		ctx := context.Background()

		BeforeEach(func() {
			namespaceCounter += 1
			currentNamespaceString := fmt.Sprintf("%s-%d", ImageAnalyzerNamespace, namespaceCounter)
			testNamespace = corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name:      currentNamespaceString,
					Namespace: currentNamespaceString,
				},
			}

			imageAnalyzerNamespacedName = types.NamespacedName{Name: ImageAnalyzerName, Namespace: currentNamespaceString}

			By("Creating the Namespace to perform the tests")
			err := k8sClient.Create(ctx, &testNamespace)
			Expect(err).To(Not(HaveOccurred()))
		})

		AfterEach(func() {
			// be aware of the current delete namespace limitations. More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Cleaning up previously used Namespace and shared resources")

			// Delete all deployments
			deployList := &appsv1.DeploymentList{}
			Expect(k8sClient.List(ctx, deployList, client.InNamespace(testNamespace.Namespace))).To(Succeed())
			for _, item := range deployList.Items {
				Expect(k8sClient.Delete(ctx, &item)).To(Succeed())
			}

			Eventually(func() int {
				deployList := &appsv1.DeploymentList{}
				_ = k8sClient.List(ctx, deployList, client.InNamespace(testNamespace.Namespace))
				return len(deployList.Items)
			}, 6*time.Second, 2*time.Second).Should(Equal(0))

			// Delete cluster level resources
			clusterRoleBinding := &rbacv1.ClusterRoleBinding{}
			if err := k8sClient.Get(ctx, types.NamespacedName{Name: imageClusterRoleBindingName}, clusterRoleBinding); err == nil {
				Expect(k8sClient.Delete(ctx, clusterRoleBinding)).To(Succeed())
			}

			// Delete FalconImageAnalyzer custom resource
			falconImageAnalyzerCR := &falconv1alpha1.FalconImageAnalyzer{}
			Expect(k8sClient.Get(ctx, imageAnalyzerNamespacedName, falconImageAnalyzerCR)).To(Succeed())

			Expect(k8sClient.Delete(ctx, falconImageAnalyzerCR)).To(Succeed())

			Eventually(func() bool {
				falconImageAnalyzerCR := &falconv1alpha1.FalconImageAnalyzer{}
				err := k8sClient.Get(ctx, imageAnalyzerNamespacedName, falconImageAnalyzerCR)
				return errors.IsNotFound(err)
			}, 6*time.Second, 2*time.Second).Should(BeTrue())

			_ = k8sClient.Delete(ctx, &testNamespace)
		})

		It("should successfully reconcile a custom resource for FalconImageAnalyzer", func() {
			By("Creating the custom resource for the Kind FalconImageAnalyzer")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
				},
			}

			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, found)
			}, 6*time.Second, time.Second).Should(Succeed())

			By("Reconciling the custom resource created")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if Service Account was successfully created in the reconciliation")
			Eventually(func() error {
				found := &corev1.ServiceAccount{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: common.ImageServiceAccountName, Namespace: imageAnalyzerNamespacedName.Namespace}, found)
			}, 20*time.Second, time.Second).Should(Succeed())

			By("Checking if ConfigMap was successfully created in the reconciliation")
			Eventually(func() error {
				found := &corev1.ConfigMap{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: falconImageAnalyzer.Name + "-config", Namespace: imageAnalyzerNamespacedName.Namespace}, found)
			}, 6*time.Second, time.Second).Should(Succeed())

			By("Checking if Deployment was successfully created in the reconciliation")
			Eventually(func() error {
				found := &appsv1.Deployment{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: ImageAnalyzerName, Namespace: imageAnalyzerNamespacedName.Namespace}, found)
			}, 6*time.Second, time.Second).Should(Succeed())

			//TODO: Revisit test setup for pods to be created successfully
			//By("Skip - Checking if pod was successfully created in the reconciliation")
			//Eventually(func() error {
			//	_, err := k8sutils.GetReadyPod(k8sClient, ctx, imageAnalyzerNamespacedName.Namespace, map[string]string{common.FalconComponentKey: common.FalconImageAnalyzer})
			//
			//	return err
			//}, 20*time.Second, time.Second).Should(Succeed())

			By("Checking the latest Status Condition added to the FalconImageAnalyzer instance")
			Eventually(func() error {
				if len(falconImageAnalyzer.Status.Conditions) != 0 {
					latestStatusCondition := falconImageAnalyzer.Status.Conditions[len(falconImageAnalyzer.Status.Conditions)-1]
					expectedLatestStatusCondition := metav1.Condition{Type: falconv1alpha1.ConditionDeploymentReady,
						Status: metav1.ConditionTrue, Reason: falconv1alpha1.ReasonInstallSucceeded,
						Message: "FalconImageAnalyzer installation completed"}
					if latestStatusCondition != expectedLatestStatusCondition {
						return fmt.Errorf("The latest status condition added to the FalconImageAnalyzer instance is not as expected")
					}
				}
				return nil
			}, 6*time.Second, time.Second).Should(Succeed())
		})

		It("should correctly handle and inject existing secrets into configmap", func() {
			By("Creating test secrets")
			clientId := "test-client-id"
			clientSecret := "test-client-secret"
			secretName := "falcon-secret"
			// The pods read the Secret, so it lives in the namespace the image analyzer is installed in.
			testSecretNamespace := imageAnalyzerNamespacedName.Namespace

			testSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      secretName,
					Namespace: testSecretNamespace,
				},
				Type: corev1.SecretTypeOpaque,
				StringData: map[string]string{
					"falcon-client-id":     clientId,
					"falcon-client-secret": clientSecret,
					"falcon-cid":           falconCID,
				},
			}
			err := k8sClient.Create(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))

			By("Creating the FalconImageAnalyzer CR with FalconSecret configured")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					FalconSecret: falconv1alpha1.FalconSecret{
						Enabled:    true,
						Namespace:  testSecretNamespace,
						SecretName: secretName,
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
				},
			}

			err = k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, falconImageAnalyzer)
			}, 6*time.Second, time.Second).Should(Succeed())

			By("Reconciling the custom resource created")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if Deployment was created with updated config map")
			Eventually(func() error {
				imageAnalyzerConfigMap := &corev1.ConfigMap{}
				err = common.GetNamespacedObject(
					ctx,
					falconImageAnalyzerReconciler.Client,
					falconImageAnalyzerReconciler.Reader,
					types.NamespacedName{
						Name:      ImageAnalyzerName + "-config",
						Namespace: imageAnalyzerNamespacedName.Namespace,
					},
					imageAnalyzerConfigMap,
				)
				if err != nil {
					return fmt.Errorf("failed to get imageAnalyzer configmap: %w", err)
				}

				imageAnalyzerDeployment := &appsv1.Deployment{}
				err := k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, imageAnalyzerDeployment)
				if err != nil {
					return fmt.Errorf("failed to get imageAnalyzer deployment: %w", err)
				}

				// Check for environment variables with secret references
				imageAnalyzers := imageAnalyzerDeployment.Spec.Template.Spec.Containers
				if len(imageAnalyzers) == 0 {
					return fmt.Errorf("no imageAnalyzers found in imageAnalyzer deployment")
				}

				Expect(imageAnalyzerDeployment).To(haveContainerNamed("falcon-image-analyzer"))
				Expect(imageAnalyzerDeployment).To(haveContainerWithConfigMapEnvFrom("falcon-image-analyzer", falconImageAnalyzer.Name+"-config"))
				Expect(imageAnalyzerConfigMap.Data["AGENT_CID"]).To(Equal(falconCID))
				Expect(imageAnalyzerConfigMap.Data).NotTo(HaveKey("AGENT_CLIENT_ID"))
				Expect(imageAnalyzerConfigMap.Data).NotTo(HaveKey("AGENT_CLIENT_SECRET"))

				By("Checking the pod reads the credentials from the user's Secret and nothing is copied")
				env := imageAnalyzers[0].Env
				Expect(env).To(ContainElement(And(HaveField("Name", "AGENT_CLIENT_ID"), HaveField("ValueFrom.SecretKeyRef.Name", secretName), HaveField("ValueFrom.SecretKeyRef.Key", "falcon-client-id"))))
				Expect(env).To(ContainElement(And(HaveField("Name", "AGENT_CLIENT_SECRET"), HaveField("ValueFrom.SecretKeyRef.Name", secretName), HaveField("ValueFrom.SecretKeyRef.Key", "falcon-client-secret"))))
				Expect(imageAnalyzerDeployment).NotTo(haveContainerWithSecretEnvFrom("falcon-image-analyzer", falconImageAnalyzer.Name+"-config-secret"))
				err = k8sClient.Get(ctx, types.NamespacedName{Name: falconImageAnalyzer.Name + "-config-secret", Namespace: imageAnalyzerNamespacedName.Namespace}, &corev1.Secret{})
				Expect(errors.IsNotFound(err)).To(BeTrue(), "no operator-owned Secret")

				return nil
			}, 10*time.Second, time.Second).Should(Succeed())

			By("Cleaning up the test specific resources")
			err = k8sClient.Delete(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))
		})

		Context("with a deprecation event recorder", func() {
			const clientSecret = "inline-client-secret-value"

			var reconciler *FalconImageAnalyzerReconciler
			var recorder *events.FakeRecorder

			reconcileAnalyzer := func(times int) {
				for range times {
					_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: imageAnalyzerNamespacedName})
					Expect(err).To(Not(HaveOccurred()))
				}
			}

			newAnalyzer := func(api *falconv1alpha1.FalconAPI) *falconv1alpha1.FalconImageAnalyzer {
				return &falconv1alpha1.FalconImageAnalyzer{
					ObjectMeta: metav1.ObjectMeta{Name: ImageAnalyzerName, Namespace: testNamespace.Name},
					Spec: falconv1alpha1.FalconImageAnalyzerSpec{
						InstallNamespace: testNamespace.Name,
						FalconAPI:        api,
						Image:            imageAnalyzerImage,
						Registry:         falconv1alpha1.RegistrySpec{Type: "crowdstrike"},
					},
				}
			}

			BeforeEach(func() {
				recorder = events.NewFakeRecorder(10)
				reconciler = &FalconImageAnalyzerReconciler{Client: k8sClient, Reader: k8sReader, Scheme: k8sClient.Scheme(), Recorder: recorder}
			})

			It("warns once about the inline credentials without leaking their values", func() {
				analyzer := newAnalyzer(&falconv1alpha1.FalconAPI{CID: &falconCID, CloudRegion: "autodiscover", ClientId: "inline-client-id", ClientSecret: clientSecret})
				Expect(k8sClient.Create(ctx, analyzer)).To(Succeed())

				reconcileAnalyzer(2)

				Expect(recorder.Events).To(HaveLen(1))
				event := <-recorder.Events
				Expect(event).To(ContainSubstring("Warning DeprecatedInlineValue"))
				Expect(event).To(ContainSubstring("spec.falcon_api.client_id"))
				Expect(event).To(ContainSubstring("spec.falcon_api.client_secret"))
				Expect(event).To(ContainSubstring("falconSecret"))
				Expect(event).NotTo(ContainSubstring(clientSecret))
			})

			It("does not warn when the credentials come from falconSecret", func() {
				const secretName = "falcon-credentials"
				Expect(k8sClient.Create(ctx, &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: testNamespace.Name},
					Type:       corev1.SecretTypeOpaque,
					StringData: map[string]string{
						"falcon-client-id":     "secret-client-id",
						"falcon-client-secret": clientSecret,
						"falcon-cid":           falconCID,
					},
				})).To(Succeed())
				analyzer := newAnalyzer(&falconv1alpha1.FalconAPI{CID: &falconCID, CloudRegion: "autodiscover"})
				analyzer.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: testNamespace.Name, SecretName: secretName}
				Expect(k8sClient.Create(ctx, analyzer)).To(Succeed())

				reconcileAnalyzer(2)

				By("Checking the pod reads the user's Secret, and nothing is copied into an operator-owned Secret")
				err := k8sClient.Get(ctx, types.NamespacedName{Name: ImageAnalyzerName + "-config-secret", Namespace: testNamespace.Name}, &corev1.Secret{})
				Expect(errors.IsNotFound(err)).To(BeTrue(), "no operator-owned Secret: %v", err)
				dep := &appsv1.Deployment{}
				Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ImageAnalyzerName, Namespace: testNamespace.Name}, dep)).To(Succeed())
				Expect(dep.Spec.Template.Spec.Containers[0].Env).To(ContainElement(HaveField("ValueFrom.SecretKeyRef.Name", secretName)))
				Expect(recorder.Events).To(BeEmpty())
			})

			It("does not warn when the FalconImageAnalyzer is owned by a FalconDeployment", func() {
				analyzer := newAnalyzer(&falconv1alpha1.FalconAPI{CID: &falconCID, CloudRegion: "autodiscover", ClientId: "inline-client-id", ClientSecret: clientSecret})
				analyzer.OwnerReferences = []metav1.OwnerReference{{
					APIVersion:         falconv1alpha1.GroupVersion.String(),
					Kind:               "FalconDeployment",
					Name:               "deployment",
					UID:                "5b0b6b43-0b0f-4f4e-9d2c-2f3d4b6f6a11",
					Controller:         ptr.To(true),
					BlockOwnerDeletion: ptr.To(true),
				}}
				Expect(k8sClient.Create(ctx, analyzer)).To(Succeed())

				reconcileAnalyzer(2)

				Expect(recorder.Events).To(BeEmpty())
			})
		})

		// Testing reconcileServiceAccount return value
		It("should return false when creating a new service account", func() {
			log := zap.New(zap.UseDevMode(true))

			By("Creating the custom resource for the Kind FalconImageAnalyzer")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "falcon.crowdstrike.com/v1alpha1",
					Kind:       "FalconImageAnalyzer",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						ClientId:     "test-client-id",
						ClientSecret: "test-client-secret",
						CloudRegion:  "us-1",
					},
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Image: imageAnalyzerImage,
				},
			}
			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, found)
			}, 20*time.Second, time.Second).Should(Succeed())

			By("Creating the reconciler")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			By("Calling reconcileServiceAccount when no service account exists")
			updated, err := falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)

			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse(), "reconcileServiceAccount should return false when creating a new service account")

			By("Verifying the service account was created")
			Eventually(func() error {
				found := &corev1.ServiceAccount{}
				return k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
			}, 5*time.Second, time.Second).Should(Succeed())
		})

		It("should return false when only annotations are updated", func() {
			log := zap.New(zap.UseDevMode(true))

			By("Creating the custom resource for the Kind FalconImageAnalyzer")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "falcon.crowdstrike.com/v1alpha1",
					Kind:       "FalconImageAnalyzer",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						ClientId:     "test-client-id",
						ClientSecret: "test-client-secret",
						CloudRegion:  "us-1",
					},
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Image: imageAnalyzerImage,
				},
			}
			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, found)
			}, 20*time.Second, time.Second).Should(Succeed())

			By("Creating the reconciler")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			By("Creating initial service account")
			updated, err := falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse())

			By("Updating annotations in FalconImageAnalyzer spec")
			falconImageAnalyzer.Spec.ImageAnalyzerConfig.ServiceAccount.Annotations = map[string]string{
				"new-annotation": "new-value",
			}

			By("Calling reconcileServiceAccount with updated annotations")
			updated, err = falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)

			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse(), "reconcileServiceAccount should return false when only annotations are updated")

			By("Verifying annotations were updated")
			Eventually(func() map[string]string {
				found := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
				return found.ObjectMeta.Annotations
			}, 5*time.Second, time.Second).Should(HaveKey("new-annotation"))
		})

		It("should return true when imagePullSecrets are updated", func() {
			log := zap.New(zap.UseDevMode(true))

			By("Creating the custom resource for the Kind FalconImageAnalyzer")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "falcon.crowdstrike.com/v1alpha1",
					Kind:       "FalconImageAnalyzer",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						ClientId:     "test-client-id",
						ClientSecret: "test-client-secret",
						CloudRegion:  "us-1",
					},
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Image: imageAnalyzerImage,
				},
			}
			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, found)
			}, 20*time.Second, time.Second).Should(Succeed())

			By("Creating the reconciler")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			By("Creating initial service account with default imagePullSecrets")
			updated, err := falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse())

			By("Verifying initial imagePullSecrets")
			Eventually(func() []corev1.LocalObjectReference {
				found := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
				return found.ImagePullSecrets
			}, 5*time.Second, time.Second).Should(Equal([]corev1.LocalObjectReference{
				{Name: common.FalconPullSecretName},
			}))

			By("Adding a new imagePullSecret to FalconImageAnalyzer spec")
			falconImageAnalyzer.Spec.ImageAnalyzerConfig.ImagePullSecrets = []corev1.LocalObjectReference{
				{Name: "additional-secret"},
			}

			By("Calling reconcileServiceAccount with updated imagePullSecrets")
			updated, err = falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)

			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeTrue(), "reconcileServiceAccount should return true when imagePullSecrets are updated")

			By("Verifying imagePullSecrets were updated")
			Eventually(func() []corev1.LocalObjectReference {
				found := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
				return found.ImagePullSecrets
			}, 5*time.Second, time.Second).Should(Equal([]corev1.LocalObjectReference{
				{Name: common.FalconPullSecretName},
				{Name: "additional-secret"},
			}))
		})

		It("should return false when no changes are made to service account", func() {
			log := zap.New(zap.UseDevMode(true))

			By("Creating the custom resource for the Kind FalconImageAnalyzer")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "falcon.crowdstrike.com/v1alpha1",
					Kind:       "FalconImageAnalyzer",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						ClientId:     "test-client-id",
						ClientSecret: "test-client-secret",
						CloudRegion:  "us-1",
					},
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Image: imageAnalyzerImage,
				},
			}
			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, found)
			}, 20*time.Second, time.Second).Should(Succeed())

			By("Creating the reconciler")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			By("Creating initial service account")
			updated, err := falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse())

			By("Calling reconcileServiceAccount again without any changes")
			updated, err = falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)

			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse(), "reconcileServiceAccount should return false when no changes are made")
		})

		It("should return true when imagePullSecrets are removed", func() {
			log := zap.New(zap.UseDevMode(true))

			By("Creating the custom resource for the Kind FalconImageAnalyzer with extra imagePullSecret")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "falcon.crowdstrike.com/v1alpha1",
					Kind:       "FalconImageAnalyzer",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						ClientId:     "test-client-id",
						ClientSecret: "test-client-secret",
						CloudRegion:  "us-1",
					},
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Image: imageAnalyzerImage,
					ImageAnalyzerConfig: falconv1alpha1.FalconImageAnalyzerConfigSpec{
						ImagePullSecrets: []corev1.LocalObjectReference{
							{Name: "extra-secret"},
						},
					},
				},
			}
			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, found)
			}, 20*time.Second, time.Second).Should(Succeed())

			By("Creating the reconciler")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			By("Creating initial service account with multiple imagePullSecrets")
			updated, err := falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse())

			By("Verifying initial imagePullSecrets include extra secret")
			Eventually(func() int {
				found := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
				return len(found.ImagePullSecrets)
			}, 5*time.Second, time.Second).Should(Equal(2))

			By("Removing extra imagePullSecret from FalconImageAnalyzer spec")
			falconImageAnalyzer.Spec.ImageAnalyzerConfig.ImagePullSecrets = []corev1.LocalObjectReference{}

			By("Calling reconcileServiceAccount with removed imagePullSecret")
			updated, err = falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)

			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeTrue(), "reconcileServiceAccount should return true when imagePullSecrets are removed")

			By("Verifying imagePullSecrets were reduced to default only")
			Eventually(func() []corev1.LocalObjectReference {
				found := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
				return found.ImagePullSecrets
			}, 5*time.Second, time.Second).Should(Equal([]corev1.LocalObjectReference{
				{Name: common.FalconPullSecretName},
			}))
		})

		It("should not trigger reconciliation loop when external annotations are added", func() {
			log := zap.New(zap.UseDevMode(true))

			By("Creating the custom resource for the Kind FalconImageAnalyzer")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "falcon.crowdstrike.com/v1alpha1",
					Kind:       "FalconImageAnalyzer",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						ClientId:     "test-client-id",
						ClientSecret: "test-client-secret",
						CloudRegion:  "us-1",
					},
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Image: imageAnalyzerImage,
					ImageAnalyzerConfig: falconv1alpha1.FalconImageAnalyzerConfigSpec{
						ServiceAccount: falconv1alpha1.FalconImageAnalyzerServiceAccount{
							Annotations: map[string]string{
								"operator-managed-annotation": "value1",
							},
						},
					},
				},
			}
			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconImageAnalyzer{}
				return k8sClient.Get(ctx, imageAnalyzerNamespacedName, found)
			}, 20*time.Second, time.Second).Should(Succeed())

			By("Creating the reconciler")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			By("Creating initial service account with operator-managed annotations")
			updated, err := falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse())

			By("Verifying service account was created with operator-managed annotation")
			Eventually(func() map[string]string {
				found := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
				return found.Annotations
			}, 5*time.Second, time.Second).Should(HaveKeyWithValue("operator-managed-annotation", "value1"))

			By("Simulating external system (like OpenShift) adding annotations to the service account")
			serviceAccount := &corev1.ServiceAccount{}
			err = k8sClient.Get(ctx, types.NamespacedName{
				Name:      common.ImageServiceAccountName,
				Namespace: testNamespace.Name,
			}, serviceAccount)
			Expect(err).To(Not(HaveOccurred()))

			serviceAccount.Annotations["openshift.io/sa.scc.mcs"] = "s0:c27,c4"
			serviceAccount.Annotations["openshift.io/sa.scc.supplemental-groups"] = "1000710000/10000"
			serviceAccount.Annotations["openshift.io/sa.scc.uid-range"] = "1000710000/10000"
			err = k8sClient.Update(ctx, serviceAccount)
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying external annotations were added")
			Eventually(func() bool {
				found := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      common.ImageServiceAccountName,
					Namespace: testNamespace.Name,
				}, found)
				return len(found.Annotations) == 4 // 1 operator-managed + 3 openshift
			}, 5*time.Second, time.Second).Should(BeTrue())

			By("Calling reconcileServiceAccount again - should not trigger update for external annotations")
			updated, err = falconImageAnalyzerReconciler.reconcileServiceAccount(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			}, log, falconImageAnalyzer)

			Expect(err).To(Not(HaveOccurred()))
			Expect(updated).To(BeFalse(), "reconcileServiceAccount should return false when only external annotations exist")

			By("Verifying external annotations are preserved after reconciliation")
			serviceAccount = &corev1.ServiceAccount{}
			err = k8sClient.Get(ctx, types.NamespacedName{
				Name:      common.ImageServiceAccountName,
				Namespace: testNamespace.Name,
			}, serviceAccount)
			Expect(err).To(Not(HaveOccurred()))
			Expect(serviceAccount.Annotations).To(HaveKeyWithValue("openshift.io/sa.scc.mcs", "s0:c27,c4"))
			Expect(serviceAccount.Annotations).To(HaveKeyWithValue("openshift.io/sa.scc.supplemental-groups", "1000710000/10000"))
			Expect(serviceAccount.Annotations).To(HaveKeyWithValue("openshift.io/sa.scc.uid-range", "1000710000/10000"))
			Expect(serviceAccount.Annotations).To(HaveKeyWithValue("operator-managed-annotation", "value1"))
		})

		It("should apply tolerations from spec to deployment", func() {
			By("Creating FalconImageAnalyzer with tolerations")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Tolerations: []corev1.Toleration{
						{
							Key:      "node.kubernetes.io/disk-pressure",
							Operator: corev1.TolerationOpExists,
							Effect:   corev1.TaintEffectNoSchedule,
						},
					},
				},
			}

			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling the custom resource")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying tolerations were applied to deployment")
			Eventually(func() []corev1.Toleration {
				deployment := &appsv1.Deployment{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
				return deployment.Spec.Template.Spec.Tolerations
			}, 10*time.Second, time.Second).Should(ContainElement(corev1.Toleration{
				Key:      "node.kubernetes.io/disk-pressure",
				Operator: corev1.TolerationOpExists,
				Effect:   corev1.TaintEffectNoSchedule,
			}))
		})

		It("should preserve system-added tolerations while applying spec tolerations", func() {
			By("Creating FalconImageAnalyzer with tolerations")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Tolerations: []corev1.Toleration{
						{
							Key:      "custom-taint",
							Operator: corev1.TolerationOpEqual,
							Value:    "custom-value",
							Effect:   corev1.TaintEffectNoSchedule,
						},
					},
				},
			}

			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling to create initial deployment")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Simulating system adding tolerations (e.g., OpenShift)")
			deployment := &appsv1.Deployment{}
			Eventually(func() error {
				return k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
			}, 10*time.Second, time.Second).Should(Succeed())

			// Add system toleration
			systemToleration := corev1.Toleration{
				Key:      "node.kubernetes.io/not-ready",
				Operator: corev1.TolerationOpExists,
				Effect:   corev1.TaintEffectNoExecute,
				TolerationSeconds: func() *int64 {
					seconds := int64(300)
					return &seconds
				}(),
			}
			deployment.Spec.Template.Spec.Tolerations = append(
				deployment.Spec.Template.Spec.Tolerations,
				systemToleration,
			)
			err = k8sClient.Update(ctx, deployment)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling again to verify system tolerations are preserved")
			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying both spec and system tolerations exist")
			Eventually(func() []corev1.Toleration {
				deployment := &appsv1.Deployment{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
				return deployment.Spec.Template.Spec.Tolerations
			}, 10*time.Second, time.Second).Should(And(
				ContainElement(corev1.Toleration{
					Key:      "custom-taint",
					Operator: corev1.TolerationOpEqual,
					Value:    "custom-value",
					Effect:   corev1.TaintEffectNoSchedule,
				}),
				ContainElement(systemToleration),
			))
		})

		It("should update tolerations when spec changes", func() {
			By("Creating FalconImageAnalyzer with initial tolerations")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Tolerations: []corev1.Toleration{
						{
							Key:      "initial-taint",
							Operator: corev1.TolerationOpExists,
							Effect:   corev1.TaintEffectNoSchedule,
						},
					},
				},
			}

			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling to create initial deployment")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying initial toleration")
			Eventually(func() []corev1.Toleration {
				deployment := &appsv1.Deployment{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
				return deployment.Spec.Template.Spec.Tolerations
			}, 10*time.Second, time.Second).Should(ContainElement(corev1.Toleration{
				Key:      "initial-taint",
				Operator: corev1.TolerationOpExists,
				Effect:   corev1.TaintEffectNoSchedule,
			}))

			By("Updating tolerations in spec")
			err = k8sClient.Get(ctx, imageAnalyzerNamespacedName, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			falconImageAnalyzer.Spec.Tolerations = []corev1.Toleration{
				{
					Key:      "updated-taint",
					Operator: corev1.TolerationOpEqual,
					Value:    "updated-value",
					Effect:   corev1.TaintEffectNoExecute,
				},
			}
			err = k8sClient.Update(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling to apply updated tolerations")
			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying both tolerations are present (old toleration preserved as it looks like system-added)")
			Eventually(func() []corev1.Toleration {
				deployment := &appsv1.Deployment{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
				return deployment.Spec.Template.Spec.Tolerations
			}, 10*time.Second, time.Second).Should(And(
				ContainElement(corev1.Toleration{
					Key:      "updated-taint",
					Operator: corev1.TolerationOpEqual,
					Value:    "updated-value",
					Effect:   corev1.TaintEffectNoExecute,
				}),
				ContainElement(corev1.Toleration{
					Key:      "initial-taint",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				}),
			))
		})

		It("should replace toleration when spec has same Key+Effect but different Value/Operator", func() {
			By("Creating FalconImageAnalyzer with Exists toleration")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Tolerations: []corev1.Toleration{
						{
							Key:      "app",
							Operator: corev1.TolerationOpExists,
							Effect:   corev1.TaintEffectNoSchedule,
						},
					},
				},
			}

			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling to create initial deployment")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying initial toleration with Exists operator")
			Eventually(func() []corev1.Toleration {
				deployment := &appsv1.Deployment{}
				_ = k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
				return deployment.Spec.Template.Spec.Tolerations
			}, 10*time.Second, time.Second).Should(ContainElement(corev1.Toleration{
				Key:      "app",
				Operator: corev1.TolerationOpExists,
				Effect:   corev1.TaintEffectNoSchedule,
			}))

			By("Manually updating deployment to simulate existing toleration with different operator/value")
			deployment := &appsv1.Deployment{}
			Eventually(func() error {
				return k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
			}, 10*time.Second, time.Second).Should(Succeed())

			deployment.Spec.Template.Spec.Tolerations[0] = corev1.Toleration{
				Key:      "app",
				Operator: corev1.TolerationOpEqual,
				Value:    "old-value",
				Effect:   corev1.TaintEffectNoSchedule,
			}
			err = k8sClient.Update(ctx, deployment)
			Expect(err).To(Not(HaveOccurred()))

			By("Updating spec with new value for same Key+Effect")
			err = k8sClient.Get(ctx, imageAnalyzerNamespacedName, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			falconImageAnalyzer.Spec.Tolerations = []corev1.Toleration{
				{
					Key:      "app",
					Operator: corev1.TolerationOpEqual,
					Value:    "new-value",
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}
			err = k8sClient.Update(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling to apply updated toleration")
			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying spec toleration replaces existing one (only one toleration with new value)")
			Eventually(func() bool {
				deployment := &appsv1.Deployment{}
				err := k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
				if err != nil {
					return false
				}

				if len(deployment.Spec.Template.Spec.Tolerations) != 1 {
					return false
				}

				tol := deployment.Spec.Template.Spec.Tolerations[0]
				return tol.Key == "app" &&
					tol.Effect == corev1.TaintEffectNoSchedule &&
					tol.Operator == corev1.TolerationOpEqual &&
					tol.Value == "new-value"
			}, 10*time.Second, time.Second).Should(BeTrue())
		})

		It("should allow multiple tolerations with same Key but different Effect", func() {
			By("Creating FalconImageAnalyzer with multiple tolerations for same key")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Tolerations: []corev1.Toleration{
						{
							Key:      "node-role",
							Operator: corev1.TolerationOpExists,
							Effect:   corev1.TaintEffectNoSchedule,
						},
						{
							Key:      "node-role",
							Operator: corev1.TolerationOpExists,
							Effect:   corev1.TaintEffectNoExecute,
						},
					},
				},
			}

			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling to create deployment")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying both tolerations with same Key but different Effect exist")
			Eventually(func() bool {
				deployment := &appsv1.Deployment{}
				err := k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment)
				if err != nil {
					return false
				}

				if len(deployment.Spec.Template.Spec.Tolerations) != 2 {
					return false
				}

				hasNoSchedule := false
				hasNoExecute := false
				for _, tol := range deployment.Spec.Template.Spec.Tolerations {
					if tol.Key == "node-role" && tol.Effect == corev1.TaintEffectNoSchedule {
						hasNoSchedule = true
					}
					if tol.Key == "node-role" && tol.Effect == corev1.TaintEffectNoExecute {
						hasNoExecute = true
					}
				}
				return hasNoSchedule && hasNoExecute
			}, 10*time.Second, time.Second).Should(BeTrue())
		})
		It("should apply resources from spec to deployment and update when spec changes", func() {
			By("Creating FalconImageAnalyzer with resource requirements")
			falconImageAnalyzer := &falconv1alpha1.FalconImageAnalyzer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ImageAnalyzerName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconImageAnalyzerSpec{
					InstallNamespace: imageAnalyzerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CID:         &falconCID,
						CloudRegion: "autodiscover",
					},
					Image: imageAnalyzerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					ImageAnalyzerConfig: falconv1alpha1.FalconImageAnalyzerConfigSpec{
						Resources: &corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("100m"),
								corev1.ResourceMemory: resource.MustParse("128Mi"),
							},
							Limits: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("500m"),
								corev1.ResourceMemory: resource.MustParse("256Mi"),
							},
						},
					},
				},
			}

			err := k8sClient.Create(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling the custom resource")
			falconImageAnalyzerReconciler := &FalconImageAnalyzerReconciler{
				Client: k8sClient,
				Reader: k8sReader,
				Scheme: k8sClient.Scheme(),
			}

			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying resources were applied to the deployment container")
			Eventually(func() bool {
				deployment := &appsv1.Deployment{}
				if err := k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment); err != nil {
					return false
				}
				if len(deployment.Spec.Template.Spec.Containers) == 0 {
					return false
				}
				res := deployment.Spec.Template.Spec.Containers[0].Resources
				return res.Requests.Cpu().String() == "100m" &&
					res.Requests.Memory().String() == "128Mi" &&
					res.Limits.Cpu().String() == "500m" &&
					res.Limits.Memory().String() == "256Mi"
			}, 10*time.Second, time.Second).Should(BeTrue())

			By("Updating resources in spec")
			err = k8sClient.Get(ctx, imageAnalyzerNamespacedName, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			falconImageAnalyzer.Spec.ImageAnalyzerConfig.Resources = &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("200m"),
					corev1.ResourceMemory: resource.MustParse("256Mi"),
				},
				Limits: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("1"),
					corev1.ResourceMemory: resource.MustParse("512Mi"),
				},
			}
			err = k8sClient.Update(ctx, falconImageAnalyzer)
			Expect(err).To(Not(HaveOccurred()))

			By("Reconciling to apply updated resources")
			_, err = falconImageAnalyzerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: imageAnalyzerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying updated resources are reflected in the deployment")
			Eventually(func() bool {
				deployment := &appsv1.Deployment{}
				if err := k8sClient.Get(ctx, types.NamespacedName{
					Name:      ImageAnalyzerName,
					Namespace: imageAnalyzerNamespacedName.Namespace,
				}, deployment); err != nil {
					return false
				}
				if len(deployment.Spec.Template.Spec.Containers) == 0 {
					return false
				}
				res := deployment.Spec.Template.Spec.Containers[0].Resources
				return res.Requests.Cpu().String() == "200m" &&
					res.Requests.Memory().String() == "256Mi" &&
					res.Limits.Cpu().String() == "1" &&
					res.Limits.Memory().String() == "512Mi"
			}, 10*time.Second, time.Second).Should(BeTrue())
		})
	})
})
