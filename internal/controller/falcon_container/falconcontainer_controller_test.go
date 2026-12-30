package falcon

import (
	"context"
	"fmt"
	"maps"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/common/sensorversion"
	internalErrors "github.com/crowdstrike/falcon-operator/internal/errors"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

var _ = Describe("FalconContainer controller", func() {
	Context("FalconContainer controller test", func() {

		const SidecarSensorName = "test-falconsidecarsensor"
		const SidecarSensorNamespace = "falcon-system"
		// The namespaceCounter is a way to create a unique namespace for each test. Namespaces in tests are not reusable.
		// ref: https://book.kubebuilder.io/reference/envtest.html#namespace-usage-limitation
		namespaceCounter := 0
		var testNamespace corev1.Namespace
		var containerNamespacedName types.NamespacedName

		containerImage := "example.com/image:test"
		falconCID := "1234567890ABCDEF1234567890ABCDEF-12"
		ctx := context.Background()

		BeforeEach(func() {
			namespaceCounter += 1
			currentNamespaceString := fmt.Sprintf("%s-%d", SidecarSensorNamespace, namespaceCounter)
			testNamespace = corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name:      currentNamespaceString,
					Namespace: currentNamespaceString,
				},
			}

			containerNamespacedName = types.NamespacedName{Name: SidecarSensorName, Namespace: currentNamespaceString}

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

			// Delete FalconContainer custom resource
			falconContainerCR := &falconv1alpha1.FalconContainer{}
			Expect(k8sClient.Get(ctx, containerNamespacedName, falconContainerCR)).To(Succeed())
			Expect(k8sClient.Delete(ctx, falconContainerCR)).To(Succeed())

			Eventually(func() bool {
				falconContainerCR := &falconv1alpha1.FalconContainer{}
				err := k8sClient.Get(ctx, containerNamespacedName, falconContainerCR)
				return errors.IsNotFound(err)
			}, 6*time.Second, 2*time.Second).Should(BeTrue())

			// Delete cluster level resources
			clusterRoleBinding := &rbacv1.ClusterRoleBinding{}
			if err := k8sClient.Get(ctx, types.NamespacedName{Name: injectorClusterRoleBindingName}, clusterRoleBinding); err == nil {
				Expect(k8sClient.Delete(ctx, clusterRoleBinding)).To(Succeed())
			}

			_ = k8sClient.Delete(ctx, &testNamespace)
		})

		Context("with a deprecation event recorder", func() {
			const clientSecret = "inline-client-secret-value"
			const provisioningToken = "0123abcd"
			const aidrToken = "inline-aidr-token-value"

			var reconciler *FalconContainerReconciler
			var recorder *events.FakeRecorder
			var cancelTracker func()

			reconcileContainer := func(times int) {
				for range times {
					_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: containerNamespacedName})
					Expect(err).To(Not(HaveOccurred()))
				}
			}

			newContainer := func() *falconv1alpha1.FalconContainer {
				return &falconv1alpha1.FalconContainer{
					ObjectMeta: metav1.ObjectMeta{Name: SidecarSensorName, Namespace: testNamespace.Name},
					Spec: falconv1alpha1.FalconContainerSpec{
						InstallNamespace: testNamespace.Name,
						Falcon:           falconv1alpha1.FalconSensor{CID: &falconCID},
						Image:            &containerImage,
						Registry:         falconv1alpha1.RegistrySpec{Type: "crowdstrike"},
					},
				}
			}

			BeforeEach(func() {
				tracker, cancel := sensorversion.NewTestTracker()
				cancelTracker = cancel
				recorder = events.NewFakeRecorder(10)
				reconciler = &FalconContainerReconciler{
					Client:   k8sClient,
					Reader:   k8sReader,
					Scheme:   k8sClient.Scheme(),
					Recorder: recorder,
					tracker:  tracker,
				}
			})

			AfterEach(func() {
				cancelTracker()
			})

			It("warns once about the inline credentials without leaking their values", func() {
				falconContainer := newContainer()
				falconContainer.Spec.FalconAPI = &falconv1alpha1.FalconAPI{ClientId: "inline-client-id", ClientSecret: clientSecret}
				falconContainer.Spec.Falcon.PToken = provisioningToken
				Expect(k8sClient.Create(ctx, falconContainer)).To(Succeed())

				reconcileContainer(3)

				Expect(recorder.Events).To(HaveLen(1))
				event := <-recorder.Events
				Expect(event).To(ContainSubstring("Warning DeprecatedInlineValue"))
				Expect(event).To(ContainSubstring("spec.falcon_api.client_secret"))
				Expect(event).To(ContainSubstring("spec.falcon.provisioning_token"))
				Expect(event).To(ContainSubstring("falconSecret"))
				Expect(event).NotTo(ContainSubstring(clientSecret))
				Expect(event).NotTo(ContainSubstring(provisioningToken))
			})

			It("warns about the AI-DR collector token and points to useExistingSecret", func() {
				falconContainer := newContainer()
				falconContainer.Spec.Injector.AITap.AidrCollectorApiToken = aidrToken
				Expect(k8sClient.Create(ctx, falconContainer)).To(Succeed())

				reconcileContainer(3)

				Expect(recorder.Events).To(HaveLen(1))
				event := <-recorder.Events
				Expect(event).To(ContainSubstring("spec.injector.aitap.aidrCollectorApiToken"))
				Expect(event).To(ContainSubstring("useExistingSecret"))
				Expect(event).NotTo(ContainSubstring(aidrToken))
			})

			It("does not warn when the credentials come from falconSecret", func() {
				const secretName = "falcon-credentials"
				Expect(k8sClient.Create(ctx, &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: testNamespace.Name},
					Type:       corev1.SecretTypeOpaque,
					StringData: map[string]string{
						"falcon-client-id":          "secret-client-id",
						"falcon-client-secret":      clientSecret,
						"falcon-cid":                falconCID,
						"falcon-provisioning-token": provisioningToken,
					},
				})).To(Succeed())
				falconContainer := newContainer()
				falconContainer.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: testNamespace.Name, SecretName: secretName}
				Expect(k8sClient.Create(ctx, falconContainer)).To(Succeed())

				reconcileContainer(4)

				By("Checking the pod reads the user's Secret, and nothing is copied into an operator-owned Secret")
				err := k8sClient.Get(ctx, types.NamespacedName{Name: injectorConfigMapName + "-secret", Namespace: testNamespace.Name}, &corev1.Secret{})
				Expect(errors.IsNotFound(err)).To(BeTrue(), "no operator-owned Secret: %v", err)
				dep := &appsv1.Deployment{}
				Expect(k8sClient.Get(ctx, types.NamespacedName{Name: injectorName, Namespace: testNamespace.Name}, dep)).To(Succeed())
				Expect(dep.Spec.Template.Spec.Containers[0].Env).To(ContainElement(HaveField("ValueFrom.SecretKeyRef.Name", secretName)))
				Expect(recorder.Events).To(BeEmpty())
			})

			It("does not warn when the FalconContainer is owned by a FalconDeployment", func() {
				falconContainer := newContainer()
				falconContainer.Spec.Falcon.PToken = provisioningToken
				falconContainer.OwnerReferences = []metav1.OwnerReference{{
					APIVersion:         falconv1alpha1.GroupVersion.String(),
					Kind:               "FalconDeployment",
					Name:               "deployment",
					UID:                "5b0b6b43-0b0f-4f4e-9d2c-2f3d4b6f6a11",
					Controller:         ptr.To(true),
					BlockOwnerDeletion: ptr.To(true),
				}}
				Expect(k8sClient.Create(ctx, falconContainer)).To(Succeed())

				reconcileContainer(3)

				Expect(recorder.Events).To(BeEmpty())
			})
		})

		It("should successfully reconcile a custom resource for FalconContainer", func() {
			By("Creating the custom resource for the Kind FalconContainer")
			falconContainer := &falconv1alpha1.FalconContainer{}
			err := k8sClient.Get(ctx, containerNamespacedName, falconContainer)
			if err != nil && errors.IsNotFound(err) {
				// Let's mock our custom resource at the same way that we would
				// apply on the cluster the manifest under config/samples
				falconContainer := &falconv1alpha1.FalconContainer{
					ObjectMeta: metav1.ObjectMeta{
						Name:      SidecarSensorName,
						Namespace: testNamespace.Name,
					},
					Spec: falconv1alpha1.FalconContainerSpec{
						Falcon: falconv1alpha1.FalconSensor{
							CID: &falconCID,
						},
						Image: &containerImage,
						Registry: falconv1alpha1.RegistrySpec{
							Type: "crowdstrike",
						},
					},
				}

				err = k8sClient.Create(ctx, falconContainer)
				Expect(err).To(Not(HaveOccurred()))
			}

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconContainer{}
				return k8sClient.Get(ctx, containerNamespacedName, found)
			}, time.Minute, time.Second).Should(Succeed())

			By("Reconciling the custom resource created")
			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			falconContainerReconciler := &FalconContainerReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			// TODO: serviceAccount reconciliation might be removed in the future
			_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			// TODO: clusterRoleBinding reconciliation might be removed in the future
			_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if TLS Secret was successfully created in the reconciliation")
			Eventually(func() error {
				found := &corev1.Secret{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: "falcon-sidecar-injector-tls", Namespace: SidecarSensorNamespace}, found)
			}, time.Minute, time.Second).Should(Succeed())

			By("Checking if ConfigMap was successfully created in the reconciliation")
			Eventually(func() error {
				found := &corev1.ConfigMap{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: "falcon-sidecar-injector-config", Namespace: SidecarSensorNamespace}, found)
			}, time.Minute, time.Second).Should(Succeed())

			_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if Deployment was successfully created in the reconciliation")
			Eventually(func() error {
				found := &appsv1.Deployment{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: "falcon-sidecar-injector", Namespace: SidecarSensorNamespace}, found)
			}, time.Minute, time.Second).Should(Succeed())

			By("Checking if Service was successfully created in the reconciliation")
			Eventually(func() error {
				found := &corev1.Service{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: "falcon-sidecar-injector", Namespace: SidecarSensorNamespace}, found)
			}, time.Minute, time.Second).Should(Succeed())

			By("Checking if pods were successfully created in the reconciliation")
			Eventually(func() error {
				pod, err := k8sutils.GetReadyPod(k8sClient, ctx, SidecarSensorNamespace, map[string]string{common.FalconComponentKey: common.FalconSidecarSensor})
				if err != nil && err != k8sutils.ErrNoWebhookServicePodReady {
					return err
				}
				if pod.Name == "" {
					_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
						NamespacedName: containerNamespacedName,
					})
				}
				return err
			}, time.Minute, time.Second).Should(Succeed())

			By("Checking the latest Status Condition added to the FalconContainer instance")
			Eventually(func() error {
				if len(falconContainer.Status.Conditions) != 0 {
					latestStatusCondition := falconContainer.Status.Conditions[len(falconContainer.Status.Conditions)-1]
					expectedLatestStatusCondition := metav1.Condition{Type: falconv1alpha1.ConditionDeploymentReady,
						Status: metav1.ConditionTrue, Reason: falconv1alpha1.ReasonInstallSucceeded,
						Message: "FalconContainer installation completed"}
					if latestStatusCondition != expectedLatestStatusCondition {
						return fmt.Errorf("The latest status condition added to the FalconContainer instance is not as expected")
					}
				}
				return nil
			}, time.Minute, time.Second).Should(Succeed())
		})

		It("should correctly handle and inject existing secrets into configmap", func() {
			By("Creating test secrets")
			clientId := "test-client-id"
			clientSecret := "test-client-secret"
			provisioningToken := "1a2b3c4d"
			secretName := "falcon-secret"
			// The pods read the Secret, so it lives in the namespace the injector is installed in.
			testSecretNamespace := containerNamespacedName.Namespace

			testSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      secretName,
					Namespace: testSecretNamespace,
				},
				Type: corev1.SecretTypeOpaque,
				StringData: map[string]string{
					"falcon-client-id":          clientId,
					"falcon-client-secret":      clientSecret,
					"falcon-cid":                falconCID,
					"falcon-provisioning-token": provisioningToken,
				},
			}
			err := k8sClient.Create(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))

			By("Creating the FalconContainer CR with FalconSecret configured")
			falconContainer := &falconv1alpha1.FalconContainer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      SidecarSensorName,
					Namespace: containerNamespacedName.Name,
				},
				Spec: falconv1alpha1.FalconContainerSpec{
					InstallNamespace: containerNamespacedName.Namespace,
					FalconSecret: falconv1alpha1.FalconSecret{
						Enabled:    true,
						Namespace:  testSecretNamespace,
						SecretName: secretName,
					},
					Falcon: falconv1alpha1.FalconSensor{
						CID: &falconCID,
					},
					Image: &containerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
				},
			}

			err = k8sClient.Create(ctx, falconContainer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				falconContainer := &falconv1alpha1.FalconContainer{}
				return k8sClient.Get(ctx, containerNamespacedName, falconContainer)
			}, 6*time.Second, time.Second).Should(Succeed())

			By("Reconciling the custom resource created")
			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			falconContainerReconciler := &FalconContainerReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			for range 4 {
				_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: containerNamespacedName,
				})
				Expect(err).To(Not(HaveOccurred()))
			}

			By("Checking if Deployment was created with updated config map")
			Eventually(func() error {
				containerConfigMap := &corev1.ConfigMap{}
				err = common.GetNamespacedObject(
					ctx,
					falconContainerReconciler.Client,
					falconContainerReconciler.Reader,
					types.NamespacedName{Name: injectorConfigMapName, Namespace: containerNamespacedName.Namespace},
					containerConfigMap,
				)
				if err != nil {
					return fmt.Errorf("failed to get container configmap: %w", err)
				}

				containerDeployment := &appsv1.Deployment{}
				err := k8sClient.Get(ctx, types.NamespacedName{
					Name:      injectorName,
					Namespace: containerNamespacedName.Namespace,
				}, containerDeployment)
				if err != nil {
					return fmt.Errorf("failed to get container deployment: %w", err)
				}

				// Check for environment variables with secret references
				containers := containerDeployment.Spec.Template.Spec.Containers
				if len(containers) == 0 {
					return fmt.Errorf("no containers found in container deployment")
				}

				Expect(containerDeployment).To(haveContainerNamed("falcon-sensor"))
				Expect(containerDeployment).To(haveContainerWithConfigMapEnvFrom("falcon-sensor", injectorConfigMapName))
				Expect(containerConfigMap.Data["FALCONCTL_OPT_CID"]).To(Equal(falconCID))
				Expect(containerConfigMap.Data).NotTo(HaveKey("FALCONCTL_OPT_PROVISIONING_TOKEN"))

				By("Checking the pod reads the token from the user's Secret and nothing is copied")
				ctr := containers[0]
				var token *corev1.EnvVar
				for i := range ctr.Env {
					if ctr.Env[i].Name == "FALCONCTL_OPT_PROVISIONING_TOKEN" {
						token = &ctr.Env[i]
					}
				}
				Expect(token).NotTo(BeNil())
				Expect(token.ValueFrom.SecretKeyRef.Name).To(Equal(secretName))
				Expect(token.ValueFrom.SecretKeyRef.Key).To(Equal("falcon-provisioning-token"))
				Expect(containerDeployment).NotTo(haveContainerWithSecretEnvFrom("falcon-sensor", injectorConfigMapName+"-secret"))
				err = k8sClient.Get(ctx, types.NamespacedName{Name: injectorConfigMapName + "-secret", Namespace: containerNamespacedName.Namespace}, &corev1.Secret{})
				Expect(errors.IsNotFound(err)).To(BeTrue(), "no operator-owned Secret")
				Expect(containerDeployment.Spec.Template.Annotations["falcon.sensitive.version"]).NotTo(BeEmpty())

				return nil
			}, 10*time.Second, time.Second).Should(Succeed())

			By("Cleaning up the test specific resources")
			err = k8sClient.Delete(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))
		})

		It("should error if falcon secret is enabled and Falcon API credentials are missing", func() {
			By("Creating test secrets - without Falcon API credentials")
			secretName := "falcon-secrets-1"
			testSecretNamespace := "falcon-secret-1"

			falconSecretNamespace := corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name:      testSecretNamespace,
					Namespace: testSecretNamespace,
				},
			}

			err := k8sClient.Create(ctx, &falconSecretNamespace)
			Expect(err).To(Not(HaveOccurred()))

			testSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      secretName,
					Namespace: testSecretNamespace,
				},
				Type: corev1.SecretTypeOpaque,
				StringData: map[string]string{
					"falcon-cid": falconCID,
				},
			}
			err = k8sClient.Create(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))

			By("Creating the FalconContainer CR with FalconSecret configured")
			falconContainer := &falconv1alpha1.FalconContainer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      SidecarSensorName,
					Namespace: containerNamespacedName.Name,
				},
				Spec: falconv1alpha1.FalconContainerSpec{
					InstallNamespace: containerNamespacedName.Namespace,
					FalconAPI: &falconv1alpha1.FalconAPI{
						CloudRegion: "autodiscover",
					},
					FalconSecret: falconv1alpha1.FalconSecret{
						Enabled:    true,
						Namespace:  testSecretNamespace,
						SecretName: secretName,
					},
					Falcon: falconv1alpha1.FalconSensor{
						CID: &falconCID,
					},
					//Image: &containerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
				},
			}

			err = k8sClient.Create(ctx, falconContainer)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				falconContainer := &falconv1alpha1.FalconContainer{}
				return k8sClient.Get(ctx, containerNamespacedName, falconContainer)
			}, 6*time.Second, time.Second).Should(Succeed())

			By("Reconciling the custom resource created")
			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			falconContainerReconciler := &FalconContainerReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			_, err = falconContainerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(MatchError(ContainSubstring(internalErrors.ErrMissingFalconAPICredentialsInSecret.Error())))

			By("Cleaning up the test specific resources")
			err = k8sClient.Delete(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))
		})

		It("should preserve external annotations on service account when reconciling", func() {
			By("Creating the FalconContainer CR")
			falconContainer := &falconv1alpha1.FalconContainer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      SidecarSensorName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconContainerSpec{
					InstallNamespace: testNamespace.Name,
					Falcon: falconv1alpha1.FalconSensor{
						CID: &falconCID,
					},
					Image: &containerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Injector: falconv1alpha1.FalconContainerInjectorSpec{
						ImagePullSecretName: common.FalconPullSecretName,
						ServiceAccount: falconv1alpha1.FalconContainerServiceAccount{
							Annotations: map[string]string{
								"operator-managed": "true",
							},
						},
					},
				},
			}
			err := k8sClient.Create(ctx, falconContainer)
			Expect(err).To(Not(HaveOccurred()))

			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			reconciler := &FalconContainerReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			By("Reconciling to create service account")
			_, err = reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Waiting for service account to be created")
			serviceAccountNN := types.NamespacedName{
				Name:      common.SidecarServiceAccountName,
				Namespace: testNamespace.Name,
			}
			Eventually(func() error {
				sa := &corev1.ServiceAccount{}
				return k8sClient.Get(ctx, serviceAccountNN, sa)
			}, time.Minute, time.Second).Should(Succeed())

			By("Adding external annotations directly to the service account")
			sa := &corev1.ServiceAccount{}
			Expect(k8sClient.Get(ctx, serviceAccountNN, sa)).To(Succeed())
			if sa.Annotations == nil {
				sa.Annotations = make(map[string]string)
			}
			sa.Annotations["external-system/annotation"] = "external-value"
			sa.Annotations["service-mesh/injected"] = "true"
			Expect(k8sClient.Update(ctx, sa)).To(Succeed())

			By("Updating operator-managed annotations in FalconContainer spec")
			Eventually(func() error {
				fc := &falconv1alpha1.FalconContainer{}
				err := k8sClient.Get(ctx, containerNamespacedName, fc)
				if err != nil {
					return err
				}
				fc.Spec.Injector.ServiceAccount.Annotations = map[string]string{
					"operator-managed": "updated",
					"new-annotation":   "new-value",
				}
				return k8sClient.Update(ctx, fc)
			}, time.Minute, time.Second).Should(Succeed())

			By("Reconciling again to apply the changes")
			_, err = reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying both operator and external annotations are preserved")
			Eventually(func() map[string]string {
				updated := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, serviceAccountNN, updated)
				return updated.Annotations
			}, time.Minute, time.Second).Should(And(
				HaveKeyWithValue("operator-managed", "updated"),
				HaveKeyWithValue("new-annotation", "new-value"),
				HaveKeyWithValue("external-system/annotation", "external-value"),
				HaveKeyWithValue("service-mesh/injected", "true"),
			))
		})

		It("should preserve external labels on service account when reconciling", func() {
			By("Creating the FalconContainer CR")
			falconContainer := &falconv1alpha1.FalconContainer{
				ObjectMeta: metav1.ObjectMeta{
					Name:      SidecarSensorName,
					Namespace: testNamespace.Name,
				},
				Spec: falconv1alpha1.FalconContainerSpec{
					InstallNamespace: testNamespace.Name,
					Falcon: falconv1alpha1.FalconSensor{
						CID: &falconCID,
					},
					Image: &containerImage,
					Registry: falconv1alpha1.RegistrySpec{
						Type: "crowdstrike",
					},
					Injector: falconv1alpha1.FalconContainerInjectorSpec{
						ImagePullSecretName: common.FalconPullSecretName,
					},
				},
			}
			err := k8sClient.Create(ctx, falconContainer)
			Expect(err).To(Not(HaveOccurred()))

			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			reconciler := &FalconContainerReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			By("Reconciling to create service account")
			_, err = reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Waiting for service account to be created")
			serviceAccountNN := types.NamespacedName{
				Name:      common.SidecarServiceAccountName,
				Namespace: testNamespace.Name,
			}
			Eventually(func() error {
				sa := &corev1.ServiceAccount{}
				return k8sClient.Get(ctx, serviceAccountNN, sa)
			}, time.Minute, time.Second).Should(Succeed())

			By("Adding external labels directly to the service account")
			sa := &corev1.ServiceAccount{}
			Expect(k8sClient.Get(ctx, serviceAccountNN, sa)).To(Succeed())
			originalLabels := make(map[string]string)
			maps.Copy(originalLabels, sa.Labels)
			sa.Labels["external-system/label"] = "external-value"
			sa.Labels["openshift.io/managed"] = "true"
			Expect(k8sClient.Update(ctx, sa)).To(Succeed())

			By("Reconciling again")
			_, err = reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: containerNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying both operator and external labels are preserved")
			Eventually(func() map[string]string {
				updated := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, serviceAccountNN, updated)
				return updated.Labels
			}, time.Minute, time.Second).Should(And(
				HaveKeyWithValue("external-system/label", "external-value"),
				HaveKeyWithValue("openshift.io/managed", "true"),
			))

			By("Verifying operator labels are still present")
			updated := &corev1.ServiceAccount{}
			Expect(k8sClient.Get(ctx, serviceAccountNN, updated)).To(Succeed())
			for k, v := range originalLabels {
				Expect(updated.Labels).To(HaveKeyWithValue(k, v))
			}
		})
	})
})
