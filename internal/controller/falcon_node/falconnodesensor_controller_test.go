package falcon

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/common/sensorversion"
	"github.com/crowdstrike/falcon-operator/pkg/common"

	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

var _ = Describe("FalconNodeSensor controller", func() {
	Context("FalconNodeSensor controller test", func() {

		const NodeSensorName = "test-falconnodesensor"
		const NodeSensorNamespace = "falcon-system"
		// The namespaceCounter is a way to create a unique testNamespace for each test. Namespaces in tests are not reusable.
		// ref: https://book.kubebuilder.io/reference/envtest.html#namespace-usage-limitation
		namespaceCounter := 0
		var testNamespace *corev1.Namespace
		var sensorNamespacedName types.NamespacedName

		falconCID := "1234567890ABCDEF1234567890ABCDEF-12"
		ctx := context.Background()

		BeforeEach(func() {
			namespaceCounter += 1
			currentNamespaceString := fmt.Sprintf("%s-%d", NodeSensorNamespace, namespaceCounter)
			testNamespace = &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name:      currentNamespaceString,
					Namespace: currentNamespaceString,
				},
			}

			sensorNamespacedName = types.NamespacedName{Name: NodeSensorName, Namespace: currentNamespaceString}

			By("Creating the Namespace to perform the tests")
			err := k8sClient.Create(ctx, testNamespace)
			Expect(err).To(Not(HaveOccurred()))
		})

		AfterEach(func() {
			// be aware of the current delete namespace limitations. More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Cleaning up previously used Namespace and shared resources")

			// Delete all deployments
			deployList := &appsv1.DeploymentList{}
			Expect(k8sClient.List(ctx, deployList, client.InNamespace(sensorNamespacedName.Namespace))).To(Succeed())
			for _, item := range deployList.Items {
				Expect(k8sClient.Delete(ctx, &item)).To(Succeed())
			}

			Eventually(func() int {
				deployList := &appsv1.DeploymentList{}
				_ = k8sClient.List(ctx, deployList, client.InNamespace(sensorNamespacedName.Namespace))
				return len(deployList.Items)
			}, 6*time.Second, 2*time.Second).Should(Equal(0))

			// Delete cluster level resources
			clusterRoleBinding := &rbacv1.ClusterRoleBinding{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: common.NodeClusterRoleBindingName}, clusterRoleBinding)).To(Succeed())
			Expect(k8sClient.Delete(ctx, clusterRoleBinding)).To(Succeed())

			// Delete FalconNodeSensor custom resource
			falconNodeSensorCR := &falconv1alpha1.FalconNodeSensor{}
			Expect(k8sClient.Get(ctx, sensorNamespacedName, falconNodeSensorCR)).To(Succeed())

			// Remove finalizer for successful FalconNodeSensor CR deletion
			patch := client.MergeFrom(falconNodeSensorCR.DeepCopy())
			falconNodeSensorCR.SetFinalizers(nil)
			_ = k8sClient.Patch(ctx, falconNodeSensorCR, patch)

			Expect(k8sClient.Delete(ctx, falconNodeSensorCR)).To(Succeed())

			Eventually(func() bool {
				falconNodeSensorCR := &falconv1alpha1.FalconNodeSensor{}
				err := k8sClient.Get(ctx, sensorNamespacedName, falconNodeSensorCR)
				return errors.IsNotFound(err)
			}, 6*time.Second, 2*time.Second).Should(BeTrue())

			_ = k8sClient.Delete(ctx, testNamespace)
		})

		It("should successfully reconcile a custom resource for FalconNodeSensor", func() {
			By("Creating the custom resource for the Kind FalconNodeSensor")
			falconNode := &falconv1alpha1.FalconNodeSensor{}
			err := k8sClient.Get(ctx, sensorNamespacedName, falconNode)
			if err != nil && errors.IsNotFound(err) {
				// Let's mock our custom resource at the same way that we would
				// apply on the cluster the manifest under config/samples
				falconNode := &falconv1alpha1.FalconNodeSensor{
					ObjectMeta: metav1.ObjectMeta{
						Name:      NodeSensorName,
						Namespace: sensorNamespacedName.Namespace,
					},
					Spec: falconv1alpha1.FalconNodeSensorSpec{
						Falcon: falconv1alpha1.FalconUnified{
							FalconSensor: falconv1alpha1.FalconSensor{
								CID: &falconCID,
							},
						},
						Node: falconv1alpha1.FalconNodeSensorConfig{
							Image: "example.com/image:test",
						},
						InstallNamespace: sensorNamespacedName.Namespace,
					},
				}

				err = k8sClient.Create(ctx, falconNode)
				Expect(err).To(Not(HaveOccurred()))
			}

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				found := &falconv1alpha1.FalconNodeSensor{}
				return k8sClient.Get(ctx, sensorNamespacedName, found)
			}, 10*time.Second, time.Second).Should(Succeed())

			By("Reconciling the custom resource created")
			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			falconNodeReconciler := &FalconNodeSensorReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			_, err = falconNodeReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: sensorNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			_, err = falconNodeReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: sensorNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			// TODO: serviceAccount reconciliation might be removed in the future
			_, err = falconNodeReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: sensorNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			//// TODO: clusterRoleBinding reconciliation might be removed in the future
			_, err = falconNodeReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: sensorNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if ConfigMap was successfully created in the reconciliation")
			Eventually(func() error {
				found := &corev1.ConfigMap{}
				cmName := NodeSensorName + "-config"
				return k8sClient.Get(ctx, types.NamespacedName{Name: cmName, Namespace: sensorNamespacedName.Namespace}, found)
			}, 10*time.Second, time.Second).Should(Succeed())

			_, err = falconNodeReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: sensorNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if DaemonSet was successfully created in the reconciliation")
			Eventually(func() error {
				found := &appsv1.DaemonSet{}
				return k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName, Namespace: sensorNamespacedName.Namespace}, found)
			}, 10*time.Second, time.Second).Should(Succeed())

			By("Checking the latest Status Condition added to the FalconNodeSensor instance")
			Eventually(func() error {
				if len(falconNode.Status.Conditions) != 0 {
					latestStatusCondition := falconNode.Status.Conditions[len(falconNode.Status.Conditions)-1]
					expectedLatestStatusCondition := metav1.Condition{Type: falconv1alpha1.ConditionDaemonSetReady,
						Status: metav1.ConditionTrue, Reason: falconv1alpha1.ReasonInstallSucceeded,
						Message: "FalconNodeSensor DaemonSet has been successfully installed"}
					if latestStatusCondition != expectedLatestStatusCondition {
						return fmt.Errorf("The latest status condition added to the FalconNodeSensor instance is not as expected")
					}
				}
				return nil
			}, 10*time.Second, time.Second).Should(Succeed())

			By("Checking if Deployment was created with updated config map")
			Eventually(func() error {
				nodeSensorConfigMap := &corev1.ConfigMap{}
				err = common.GetNamespacedObject(
					ctx,
					falconNodeReconciler.Client,
					falconNodeReconciler.Reader,
					types.NamespacedName{Name: NodeSensorName + "-config", Namespace: sensorNamespacedName.Namespace},
					nodeSensorConfigMap,
				)
				if err != nil {
					return fmt.Errorf("failed to get nodeSensor configmap: %w", err)
				}

				nodeSensorDaemonSet := &appsv1.DaemonSet{}
				err = k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName, Namespace: sensorNamespacedName.Namespace}, nodeSensorDaemonSet)
				if err != nil {
					return fmt.Errorf("failed to get nodeSensor daemonset: %w", err)
				}

				// Check for environment variables with secret references
				containers := nodeSensorDaemonSet.Spec.Template.Spec.Containers
				if len(containers) == 0 {
					return fmt.Errorf("no containers found in nodeSensor deployment")
				}

				expectedNodeSensorContainerName := "falcon-node-sensor"
				Expect(nodeSensorDaemonSet).To(haveContainerNamed(expectedNodeSensorContainerName))
				Expect(nodeSensorDaemonSet).To(haveContainerWithConfigMapEnvFrom(expectedNodeSensorContainerName, NodeSensorName+"-config"))
				Expect(nodeSensorConfigMap.Data["FALCONCTL_OPT_CID"]).To(Equal(falconCID))
				Expect(nodeSensorConfigMap.Data).NotTo(HaveKey("FALCONCTL_OPT_CLOUD"))

				return nil
			}, 10*time.Second, time.Second).Should(Succeed())
		})

		It("should correctly handle and inject existing secrets into configmap", func() {
			By("Creating test secrets")
			clientId := "test-client-id"
			clientSecret := "test-client-secret"
			provisioningToken := "1a2b3c4d"
			secretName := "falcon-secret"
			testSecretNamespace := "falcon-secret"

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
					"falcon-client-id":          clientId,
					"falcon-client-secret":      clientSecret,
					"falcon-cid":                falconCID,
					"falcon-provisioning-token": provisioningToken,
				},
			}
			err = k8sClient.Create(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))

			By("Creating the FalconNodeSensor CR with FalconSecret configured")
			cloudRegion := "us-1"
			falconNode := &falconv1alpha1.FalconNodeSensor{
				ObjectMeta: metav1.ObjectMeta{
					Name:      NodeSensorName,
					Namespace: sensorNamespacedName.Namespace,
				},
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Falcon: falconv1alpha1.FalconUnified{
						FalconSensor: falconv1alpha1.FalconSensor{
							CID: &falconCID,
						},
						Cloud: cloudRegion,
					},
					Node: falconv1alpha1.FalconNodeSensorConfig{
						Image: "example.com/image:test",
					},
					FalconSecret: falconv1alpha1.FalconSecret{
						Enabled:    true,
						Namespace:  testSecretNamespace,
						SecretName: secretName,
					},
					InstallNamespace: sensorNamespacedName.Namespace,
				},
			}

			err = k8sClient.Create(ctx, falconNode)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				falconNode := &falconv1alpha1.FalconNodeSensor{}
				return k8sClient.Get(ctx, sensorNamespacedName, falconNode)
			}, 6*time.Second, time.Second).Should(Succeed())

			By("Reconciling the custom resource created")
			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			falconNodeSensorReconciler := &FalconNodeSensorReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			// FalconNodeSensor needs to reconcile 5 times to complete all steps of the reconciler
			for range 5 {
				_, err = falconNodeSensorReconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: sensorNamespacedName,
				})
				Expect(err).To(Not(HaveOccurred()))
			}

			By("Checking if Deployment was created with updated config map")
			Eventually(func() error {
				nodeSensorConfigMap := &corev1.ConfigMap{}
				err = common.GetNamespacedObject(
					ctx,
					falconNodeSensorReconciler.Client,
					falconNodeSensorReconciler.Reader,
					types.NamespacedName{Name: NodeSensorName + "-config", Namespace: sensorNamespacedName.Namespace},
					nodeSensorConfigMap,
				)
				if err != nil {
					return fmt.Errorf("failed to get nodeSensor configmap: %w", err)
				}

				nodeSensorDaemonSet := &appsv1.DaemonSet{}
				err = k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName, Namespace: sensorNamespacedName.Namespace}, nodeSensorDaemonSet)
				if err != nil {
					return fmt.Errorf("failed to get nodeSensor daemonset: %w", err)
				}

				// Check for environment variables with secret references
				containers := nodeSensorDaemonSet.Spec.Template.Spec.Containers
				if len(containers) == 0 {
					return fmt.Errorf("no containers found in nodeSensor deployment")
				}

				expectedNodeSensorContainerName := "falcon-node-sensor"
				Expect(nodeSensorDaemonSet).To(haveContainerNamed(expectedNodeSensorContainerName))
				Expect(nodeSensorDaemonSet).To(haveContainerWithConfigMapEnvFrom(expectedNodeSensorContainerName, NodeSensorName+"-config"))
				Expect(nodeSensorConfigMap.Data["FALCONCTL_OPT_CID"]).To(Equal(falconCID))
				Expect(nodeSensorConfigMap.Data).NotTo(HaveKey("FALCONCTL_OPT_PROVISIONING_TOKEN"))
				Expect(nodeSensorConfigMap.Data["FALCONCTL_OPT_CLOUD"]).To(Equal(cloudRegion))

				sensitiveSecret := &corev1.Secret{}
				err = k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName + "-config-secret", Namespace: sensorNamespacedName.Namespace}, sensitiveSecret)
				if err != nil {
					return fmt.Errorf("failed to get nodeSensor sensitive secret: %w", err)
				}
				Expect(string(sensitiveSecret.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"])).To(Equal(provisioningToken))

				return nil
			}, 10*time.Second, time.Second).Should(Succeed())

			By("Cleaning up the test specific resources")
			err = k8sClient.Delete(ctx, testSecret)
			Expect(err).To(Not(HaveOccurred()))
		})

		Context("with a provisioning token", func() {
			const provisioningToken = "0123abcd"
			const cmKey = "FALCONCTL_OPT_PROVISIONING_TOKEN"

			var reconciler *FalconNodeSensorReconciler
			var cancelTracker func()

			reconcileSensor := func(times int) {
				for range times {
					_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: sensorNamespacedName})
					Expect(err).To(Not(HaveOccurred()))
				}
			}

			getSecret := func() (*corev1.Secret, error) {
				secret := &corev1.Secret{}
				err := k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName + "-config-secret", Namespace: sensorNamespacedName.Namespace}, secret)
				return secret, err
			}

			sensorEnvFrom := func() []corev1.EnvFromSource {
				ds := &appsv1.DaemonSet{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, ds)).To(Succeed())
				for _, c := range ds.Spec.Template.Spec.Containers {
					if c.Name == "falcon-node-sensor" {
						return c.EnvFrom
					}
				}
				Fail("falcon-node-sensor container not found")
				return nil
			}

			hasSecretRef := func(envFrom []corev1.EnvFromSource) bool {
				for _, e := range envFrom {
					if e.SecretRef != nil && e.SecretRef.Name == NodeSensorName+"-config-secret" {
						return true
					}
				}
				return false
			}

			BeforeEach(func() {
				tracker, cancel := sensorversion.NewTestTracker()
				cancelTracker = cancel
				reconciler = &FalconNodeSensorReconciler{
					Client:  k8sClient,
					Reader:  k8sReader,
					Scheme:  k8sClient.Scheme(),
					tracker: tracker,
				}

				By("Creating a FalconNodeSensor with a provisioning token")
				falconNode := &falconv1alpha1.FalconNodeSensor{
					ObjectMeta: metav1.ObjectMeta{Name: NodeSensorName, Namespace: sensorNamespacedName.Namespace},
					Spec: falconv1alpha1.FalconNodeSensorSpec{
						Falcon: falconv1alpha1.FalconUnified{
							FalconSensor: falconv1alpha1.FalconSensor{CID: &falconCID, PToken: provisioningToken},
						},
						Node:             falconv1alpha1.FalconNodeSensorConfig{Image: "example.com/image:test"},
						InstallNamespace: sensorNamespacedName.Namespace,
					},
				}
				Expect(k8sClient.Create(ctx, falconNode)).To(Succeed())
				reconcileSensor(5)
			})

			AfterEach(func() {
				cancelTracker()
			})

			It("keeps the token out of the ConfigMap and in a Secret owned by the CR", func() {
				cm := &corev1.ConfigMap{}
				Expect(k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName + "-config", Namespace: sensorNamespacedName.Namespace}, cm)).To(Succeed())
				Expect(cm.Data).NotTo(HaveKey(cmKey))
				Expect(cm.Data["FALCONCTL_OPT_CID"]).To(Equal(falconCID))

				secret, err := getSecret()
				Expect(err).NotTo(HaveOccurred())
				Expect(string(secret.Data[cmKey])).To(Equal(provisioningToken))

				cr := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, cr)).To(Succeed())
				Expect(metav1.IsControlledBy(secret, cr)).To(BeTrue())
			})

			It("loads the Secret in the sensor container and never records the token in annotations", func() {
				ds := &appsv1.DaemonSet{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, ds)).To(Succeed())
				Expect(ds).To(haveContainerWithConfigMapEnvFrom("falcon-node-sensor", NodeSensorName+"-config"))
				Expect(hasSecretRef(sensorEnvFrom())).To(BeTrue())

				for _, annotations := range []map[string]string{ds.Annotations, ds.Spec.Template.Annotations} {
					for k, v := range annotations {
						Expect(k + v).NotTo(ContainSubstring(provisioningToken))
					}
				}
			})

			It("adds the Secret to a DaemonSet created by an older operator and moves the token out of the ConfigMap", func() {
				By("Rewinding to what an older operator left behind: token in the ConfigMap, no Secret, no secretRef")
				cm := &corev1.ConfigMap{}
				Expect(k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName + "-config", Namespace: sensorNamespacedName.Namespace}, cm)).To(Succeed())
				cm.Data[cmKey] = provisioningToken
				Expect(k8sClient.Update(ctx, cm)).To(Succeed())

				secret, err := getSecret()
				Expect(err).NotTo(HaveOccurred())
				Expect(k8sClient.Delete(ctx, secret)).To(Succeed())

				ds := &appsv1.DaemonSet{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, ds)).To(Succeed())
				for i := range ds.Spec.Template.Spec.Containers {
					ds.Spec.Template.Spec.Containers[i].EnvFrom = ds.Spec.Template.Spec.Containers[i].EnvFrom[:1]
				}
				Expect(k8sClient.Update(ctx, ds)).To(Succeed())
				Expect(hasSecretRef(sensorEnvFrom())).To(BeFalse())

				By("Reconciling")
				reconcileSensor(2)

				Expect(hasSecretRef(sensorEnvFrom())).To(BeTrue())
				Expect(k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName + "-config", Namespace: sensorNamespacedName.Namespace}, cm)).To(Succeed())
				Expect(cm.Data).NotTo(HaveKey(cmKey))
				secret, err = getSecret()
				Expect(err).NotTo(HaveOccurred())
				Expect(string(secret.Data[cmKey])).To(Equal(provisioningToken))
			})

			It("adds the Secret and restarts the pods when only the DaemonSet's envFrom is stale", func() {
				pod := &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "sensor-pod",
						Namespace: sensorNamespacedName.Namespace,
						Labels:    common.CRLabels("daemonset", NodeSensorName, common.FalconKernelSensor),
					},
					Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "sensor", Image: "example.com/image:test"}}},
				}
				Expect(k8sClient.Create(ctx, pod)).To(Succeed())

				ds := &appsv1.DaemonSet{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, ds)).To(Succeed())
				for i := range ds.Spec.Template.Spec.Containers {
					ds.Spec.Template.Spec.Containers[i].EnvFrom = ds.Spec.Template.Spec.Containers[i].EnvFrom[:1]
				}
				Expect(k8sClient.Update(ctx, ds)).To(Succeed())
				Expect(hasSecretRef(sensorEnvFrom())).To(BeFalse())

				reconcileSensor(1)

				Expect(hasSecretRef(sensorEnvFrom())).To(BeTrue())
				Eventually(func() bool {
					return errors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), &corev1.Pod{}))
				}, 6*time.Second, 500*time.Millisecond).Should(BeTrue())
			})

			It("restarts the sensor pods when only the token changes, and not otherwise", func() {
				pod := &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "sensor-pod",
						Namespace: sensorNamespacedName.Namespace,
						Labels:    common.CRLabels("daemonset", NodeSensorName, common.FalconKernelSensor),
					},
					Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "sensor", Image: "example.com/image:test"}}},
				}
				Expect(k8sClient.Create(ctx, pod)).To(Succeed())
				podKey := client.ObjectKeyFromObject(pod)

				By("Reconciling without changes leaves the pod alone")
				reconcileSensor(2)
				Expect(k8sClient.Get(ctx, podKey, &corev1.Pod{})).To(Succeed())

				By("Changing only the provisioning token")
				cr := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, cr)).To(Succeed())
				cr.Spec.Falcon.PToken = "4567cdef"
				Expect(k8sClient.Update(ctx, cr)).To(Succeed())
				reconcileSensor(1)

				secret, err := getSecret()
				Expect(err).NotTo(HaveOccurred())
				Expect(string(secret.Data[cmKey])).To(Equal("4567cdef"))
				Eventually(func() bool {
					return errors.IsNotFound(k8sClient.Get(ctx, podKey, &corev1.Pod{}))
				}, 6*time.Second, 500*time.Millisecond).Should(BeTrue())
			})

			It("restarts the sensor pods for a token written to the Secret by a reconcile that failed to restart them", func() {
				pod := &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "sensor-pod",
						Namespace: sensorNamespacedName.Namespace,
						Labels:    common.CRLabels("daemonset", NodeSensorName, common.FalconKernelSensor),
					},
					Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "sensor", Image: "example.com/image:test"}}},
				}
				Expect(k8sClient.Create(ctx, pod)).To(Succeed())
				podKey := client.ObjectKeyFromObject(pod)

				By("Writing the new token to the Secret the way a reconcile that then failed would have")
				secret, err := getSecret()
				Expect(err).NotTo(HaveOccurred())
				secret.Data[cmKey] = []byte("4567cdef")
				Expect(k8sClient.Update(ctx, secret)).To(Succeed())
				cr := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, cr)).To(Succeed())
				cr.Spec.Falcon.PToken = "4567cdef"
				Expect(k8sClient.Update(ctx, cr)).To(Succeed())

				By("Reconciling, when the Secret is already up to date")
				reconcileSensor(1)

				Expect(k8sClient.Get(ctx, sensorNamespacedName, &appsv1.DaemonSet{})).To(Succeed())
				Eventually(func() bool {
					return errors.IsNotFound(k8sClient.Get(ctx, podKey, &corev1.Pod{}))
				}, 6*time.Second, 500*time.Millisecond).Should(BeTrue())
			})
		})

		Context("with a falconSecret in another namespace", func() {
			const userNamespace = "falcon-node-secrets"
			const userSecretName = "user-creds"
			const tokenKey = "FALCONCTL_OPT_PROVISIONING_TOKEN"

			var reconciler *FalconNodeSensorReconciler
			var recorder *events.FakeRecorder
			var cancelTracker func()

			reconcileSensor := func(times int) {
				for range times {
					_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: sensorNamespacedName})
					Expect(err).To(Not(HaveOccurred()))
				}
			}

			newSensor := func(autopilot bool) *falconv1alpha1.FalconNodeSensor {
				return &falconv1alpha1.FalconNodeSensor{
					ObjectMeta: metav1.ObjectMeta{Name: NodeSensorName, Namespace: sensorNamespacedName.Namespace},
					Spec: falconv1alpha1.FalconNodeSensorSpec{
						FalconSecret:     falconv1alpha1.FalconSecret{Enabled: true, Namespace: userNamespace, SecretName: userSecretName},
						Falcon:           falconv1alpha1.FalconUnified{FalconSensor: falconv1alpha1.FalconSensor{CID: &falconCID}},
						Node:             falconv1alpha1.FalconNodeSensorConfig{Image: "example.com/image:test", GKE: falconv1alpha1.AutoPilot{Enabled: &autopilot}},
						InstallNamespace: sensorNamespacedName.Namespace,
					},
				}
			}

			// With falconSecret enabled the node sensor configures the Falcon API, so the Secret has client credentials;
			// the CID in it and the spec's node.image keep the reconcile from calling the API.
			userSecret := func(token string) *corev1.Secret {
				return &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: userSecretName, Namespace: userNamespace},
					Data: map[string][]byte{
						"falcon-client-id":          []byte("test-client-id"),
						"falcon-client-secret":      []byte("test-client-secret"),
						"falcon-cid":                []byte(falconCID),
						"falcon-provisioning-token": []byte(token),
					},
				}
			}

			failedCondition := func() *metav1.Condition {
				stored := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, stored)).To(Succeed())
				return meta.FindStatusCondition(stored.Status.Conditions, falconv1alpha1.ConditionFailed)
			}

			BeforeEach(func() {
				tracker, cancel := sensorversion.NewTestTracker()
				cancelTracker = cancel
				recorder = events.NewFakeRecorder(10)
				reconciler = &FalconNodeSensorReconciler{
					Client:   k8sClient,
					Reader:   k8sReader,
					Scheme:   k8sClient.Scheme(),
					Recorder: recorder,
					tracker:  tracker,
				}
				ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: userNamespace}}
				if err := k8sClient.Create(ctx, ns); err != nil && !errors.IsAlreadyExists(err) {
					Expect(err).NotTo(HaveOccurred())
				}
			})

			AfterEach(func() {
				cancelTracker()
				for _, key := range []types.NamespacedName{
					{Name: userSecretName, Namespace: userNamespace},
					{Name: common.GKEAutoPilotSecretName, Namespace: sensorNamespacedName.Namespace},
					{Name: NodeSensorName + "-config-secret", Namespace: sensorNamespacedName.Namespace},
				} {
					_ = k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}})
				}
			})

			It("copies the token from a Secret in another namespace and rolls the pods when it is rotated", func() {
				Expect(k8sClient.Create(ctx, userSecret("0123abcd"))).To(Succeed())
				Expect(k8sClient.Create(ctx, newSensor(false))).To(Succeed())
				reconcileSensor(5)

				copied := &corev1.Secret{}
				copyKey := types.NamespacedName{Name: NodeSensorName + "-config-secret", Namespace: sensorNamespacedName.Namespace}
				Expect(k8sClient.Get(ctx, copyKey, copied)).To(Succeed())
				Expect(string(copied.Data[tokenKey])).To(Equal("0123abcd"))
				Expect(failedCondition()).To(BeNil())
				ds := &appsv1.DaemonSet{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, ds)).To(Succeed())
				before := ds.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation]
				Expect(before).To(Equal(copied.ResourceVersion))

				By("Rotating the token in the user's Secret")
				user := &corev1.Secret{}
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(userSecret("")), user)).To(Succeed())
				user.Data["falcon-provisioning-token"] = []byte("4567cdef")
				Expect(k8sClient.Update(ctx, user)).To(Succeed())
				reconcileSensor(1)

				Expect(k8sClient.Get(ctx, copyKey, copied)).To(Succeed())
				Expect(string(copied.Data[tokenKey])).To(Equal("4567cdef"))
				Expect(k8sClient.Get(ctx, sensorNamespacedName, ds)).To(Succeed())
				Expect(ds.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation]).To(And(Equal(copied.ResourceVersion), Not(Equal(before))))
			})

			It("reports a missing falconSecret and installs nothing until it exists", func() {
				Expect(k8sClient.Create(ctx, newSensor(false))).To(Succeed())
				reconcileSensor(5)

				cond := failedCondition()
				Expect(cond).NotTo(BeNil())
				Expect(cond.Reason).To(Equal(falconv1alpha1.ReasonFalconSecretNotFound))
				Expect(cond.Message).To(ContainSubstring(userNamespace + "/" + userSecretName))
				Expect(errors.IsNotFound(k8sClient.Get(ctx, sensorNamespacedName, &appsv1.DaemonSet{}))).To(BeTrue())
				Expect(recorder.Events).To(Receive(ContainSubstring(falconv1alpha1.ReasonFalconSecretNotFound)))

				By("Creating the Secret")
				Expect(k8sClient.Create(ctx, userSecret("0123abcd"))).To(Succeed())
				reconcileSensor(5)
				Expect(failedCondition()).To(BeNil())
				Expect(k8sClient.Get(ctx, sensorNamespacedName, &appsv1.DaemonSet{})).To(Succeed())
			})

			It("reports a Secret of the GKE Autopilot name that it does not manage and leaves it alone", func() {
				Expect(k8sClient.Create(ctx, userSecret("0123abcd"))).To(Succeed())
				// The legacy Autopilot docs had users create this Secret themselves, in the install namespace.
				theirs := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: common.GKEAutoPilotSecretName, Namespace: sensorNamespacedName.Namespace},
					Data:       map[string][]byte{"falcon-provisioning-token": []byte("0123abcd")},
				}
				Expect(k8sClient.Create(ctx, theirs)).To(Succeed())
				Expect(k8sClient.Create(ctx, newSensor(true))).To(Succeed())

				result := reconcile.Result{}
				var err error
				for range 5 {
					result, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: sensorNamespacedName})
					Expect(err).NotTo(HaveOccurred())
				}
				Expect(result.RequeueAfter).To(Equal(k8sutils.SecretConflictRequeue), "no watch sees the user remove it, so it is retried")

				cond := failedCondition()
				Expect(cond).NotTo(BeNil())
				Expect(cond.Reason).To(Equal(falconv1alpha1.ReasonSecretConflict))
				Expect(cond.Message).To(ContainSubstring(common.GKEAutoPilotSecretName))
				got := &corev1.Secret{}
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(theirs), got)).To(Succeed())
				Expect(got.OwnerReferences).To(BeEmpty())
				Expect(got.Data).To(Equal(theirs.Data))

				By("Removing the user's Secret, which frees the name")
				Expect(k8sClient.Delete(ctx, theirs)).To(Succeed())
				reconcileSensor(5)
				Expect(failedCondition()).To(BeNil())
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(theirs), got)).To(Succeed())
				stored := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, stored)).To(Succeed())
				Expect(metav1.IsControlledBy(got, stored)).To(BeTrue())
			})
		})

		Context("with a deprecation event recorder", func() {
			const clientSecret = "inline-client-secret-value"
			const provisioningToken = "0123abcd"

			var reconciler *FalconNodeSensorReconciler
			var recorder *events.FakeRecorder
			var cancelTracker func()

			reconcileSensor := func(times int) {
				for range times {
					_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: sensorNamespacedName})
					Expect(err).To(Not(HaveOccurred()))
				}
			}

			newSensor := func() *falconv1alpha1.FalconNodeSensor {
				return &falconv1alpha1.FalconNodeSensor{
					ObjectMeta: metav1.ObjectMeta{Name: NodeSensorName, Namespace: sensorNamespacedName.Namespace},
					Spec: falconv1alpha1.FalconNodeSensorSpec{
						Falcon:           falconv1alpha1.FalconUnified{FalconSensor: falconv1alpha1.FalconSensor{CID: &falconCID}},
						Node:             falconv1alpha1.FalconNodeSensorConfig{Image: "example.com/image:test"},
						InstallNamespace: sensorNamespacedName.Namespace,
					},
				}
			}

			BeforeEach(func() {
				tracker, cancel := sensorversion.NewTestTracker()
				cancelTracker = cancel
				recorder = events.NewFakeRecorder(10)
				reconciler = &FalconNodeSensorReconciler{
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
				falconNode := newSensor()
				falconNode.Spec.FalconAPI = &falconv1alpha1.FalconAPI{ClientId: "inline-client-id", ClientSecret: clientSecret}
				falconNode.Spec.Falcon.PToken = provisioningToken
				Expect(k8sClient.Create(ctx, falconNode)).To(Succeed())

				reconcileSensor(5)

				Expect(recorder.Events).To(HaveLen(1))
				event := <-recorder.Events
				Expect(event).To(ContainSubstring("Warning DeprecatedInlineValue"))
				Expect(event).To(ContainSubstring("spec.falcon_api.client_secret"))
				Expect(event).To(ContainSubstring("spec.falcon.provisioning_token"))
				Expect(event).To(ContainSubstring("falconSecret"))
				Expect(event).NotTo(ContainSubstring(clientSecret))
				Expect(event).NotTo(ContainSubstring(provisioningToken))
			})

			It("warns again after the spec is edited", func() {
				falconNode := newSensor()
				falconNode.Spec.Falcon.PToken = provisioningToken
				Expect(k8sClient.Create(ctx, falconNode)).To(Succeed())
				reconcileSensor(2)
				Expect(recorder.Events).To(HaveLen(1))

				cr := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sClient.Get(ctx, sensorNamespacedName, cr)).To(Succeed())
				cr.Spec.Falcon.PToken = "4567cdef"
				Expect(k8sClient.Update(ctx, cr)).To(Succeed())
				reconcileSensor(1)

				Expect(recorder.Events).To(HaveLen(2))
			})

			It("does not warn when the credentials come from falconSecret", func() {
				const secretName = "falcon-credentials"
				Expect(k8sClient.Create(ctx, &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: sensorNamespacedName.Namespace},
					Type:       corev1.SecretTypeOpaque,
					StringData: map[string]string{
						"falcon-client-id":          "secret-client-id",
						"falcon-client-secret":      clientSecret,
						"falcon-cid":                falconCID,
						"falcon-provisioning-token": provisioningToken,
					},
				})).To(Succeed())

				falconNode := newSensor()
				falconNode.Spec.FalconSecret = falconv1alpha1.FalconSecret{
					Enabled:    true,
					Namespace:  sensorNamespacedName.Namespace,
					SecretName: secretName,
				}
				Expect(k8sClient.Create(ctx, falconNode)).To(Succeed())

				reconcileSensor(5)

				By("Checking the Secret values were injected, so the warning had the chance to fire on them")
				sensitive := &corev1.Secret{}
				Expect(k8sClient.Get(ctx, types.NamespacedName{Name: NodeSensorName + "-config-secret", Namespace: sensorNamespacedName.Namespace}, sensitive)).To(Succeed())
				Expect(string(sensitive.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"])).To(Equal(provisioningToken))
				Expect(recorder.Events).To(BeEmpty())
			})

			It("never writes the falconSecret values to the FalconNodeSensor", func() {
				const secretName = "falcon-credentials"
				Expect(k8sClient.Create(ctx, &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: sensorNamespacedName.Namespace},
					Type:       corev1.SecretTypeOpaque,
					StringData: map[string]string{
						"falcon-client-id":          "secret-client-id",
						"falcon-client-secret":      clientSecret,
						"falcon-cid":                falconCID,
						"falcon-provisioning-token": provisioningToken,
					},
				})).To(Succeed())

				falconNode := newSensor()
				falconNode.Spec.FalconSecret = falconv1alpha1.FalconSecret{
					Enabled:    true,
					Namespace:  sensorNamespacedName.Namespace,
					SecretName: secretName,
				}
				Expect(k8sClient.Create(ctx, falconNode)).To(Succeed())

				// Adds the finalizer and creates the DaemonSet.
				reconcileSensor(5)

				By("Adding a toleration to the DaemonSet, which the controller merges back into the FalconNodeSensor")
				ds := &appsv1.DaemonSet{}
				Expect(k8sReader.Get(ctx, types.NamespacedName{Name: NodeSensorName, Namespace: sensorNamespacedName.Namespace}, ds)).To(Succeed())
				ds.Spec.Template.Spec.Tolerations = append(ds.Spec.Template.Spec.Tolerations,
					corev1.Toleration{Key: "added-on-daemonset", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule})
				Expect(k8sClient.Update(ctx, ds)).To(Succeed())
				reconcileSensor(1)

				stored := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sReader.Get(ctx, sensorNamespacedName, stored)).To(Succeed())
				Expect(stored.Finalizers).To(ContainElement(common.FalconFinalizer), "the finalizer write path must have run")
				Expect(*stored.Spec.Node.Tolerations).To(ContainElement(HaveField("Key", "added-on-daemonset")), "the toleration write path must have run")
				raw, err := json.Marshal(stored)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(raw)).NotTo(ContainSubstring(clientSecret))
				Expect(string(raw)).NotTo(ContainSubstring(provisioningToken))
				Expect(string(raw)).NotTo(ContainSubstring("secret-client-id"))
			})

			It("removes its finalizer so the FalconNodeSensor can be deleted", func() {
				falconNode := newSensor()
				disabled := true
				falconNode.Spec.Node.NodeCleanup = &disabled
				Expect(k8sClient.Create(ctx, falconNode)).To(Succeed())
				reconcileSensor(5)

				stored := &falconv1alpha1.FalconNodeSensor{}
				Expect(k8sReader.Get(ctx, sensorNamespacedName, stored)).To(Succeed())
				Expect(stored.Finalizers).To(ContainElement(common.FalconFinalizer))

				Expect(k8sClient.Delete(ctx, stored)).To(Succeed())
				reconcileSensor(1)

				err := k8sReader.Get(ctx, sensorNamespacedName, &falconv1alpha1.FalconNodeSensor{})
				Expect(errors.IsNotFound(err)).To(BeTrue(), "FalconNodeSensor still exists after reconciling its deletion: %v", err)

				// The shared AfterEach deletes the FalconNodeSensor, so leave one for it like the other specs do.
				Expect(k8sClient.Create(ctx, newSensor())).To(Succeed())
			})

			It("does not warn when the FalconNodeSensor is owned by a FalconDeployment", func() {
				falconNode := newSensor()
				falconNode.Spec.Falcon.PToken = provisioningToken
				falconNode.OwnerReferences = []metav1.OwnerReference{{
					APIVersion:         falconv1alpha1.GroupVersion.String(),
					Kind:               "FalconDeployment",
					Name:               "deployment",
					UID:                "5b0b6b43-0b0f-4f4e-9d2c-2f3d4b6f6a11",
					Controller:         ptr.To(true),
					BlockOwnerDeletion: ptr.To(true),
				}}
				Expect(k8sClient.Create(ctx, falconNode)).To(Succeed())

				reconcileSensor(5)

				Expect(recorder.Events).To(BeEmpty())
			})
		})

		It("should add annotations to service account when configured", func() {
			By("Creating the FalconNodeSensor CR with service account annotations")
			falconNode := &falconv1alpha1.FalconNodeSensor{
				ObjectMeta: metav1.ObjectMeta{
					Name:      NodeSensorName,
					Namespace: sensorNamespacedName.Namespace,
				},
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Falcon: falconv1alpha1.FalconUnified{
						FalconSensor: falconv1alpha1.FalconSensor{
							CID: &falconCID,
						},
					},
					Node: falconv1alpha1.FalconNodeSensorConfig{
						Image: "example.com/image:test",
						ServiceAccount: falconv1alpha1.FalconNodeServiceAccount{
							Annotations: map[string]string{
								"test-annotation": "test-value",
								"another-key":     "another-value",
							},
						},
					},
					InstallNamespace: sensorNamespacedName.Namespace,
				},
			}

			err := k8sClient.Create(ctx, falconNode)
			Expect(err).To(Not(HaveOccurred()))

			By("Checking if the custom resource was successfully created")
			Eventually(func() error {
				falconNode := &falconv1alpha1.FalconNodeSensor{}
				return k8sClient.Get(ctx, sensorNamespacedName, falconNode)
			}, 6*time.Second, time.Second).Should(Succeed())

			By("Reconciling the custom resource")
			tracker, cancel := sensorversion.NewTestTracker()
			defer cancel()

			reconciler := &FalconNodeSensorReconciler{
				Client:  k8sClient,
				Reader:  k8sReader,
				Scheme:  k8sClient.Scheme(),
				tracker: tracker,
			}

			// FalconNodeSensor needs to reconcile multiple times
			for range 5 {
				_, err = reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: sensorNamespacedName,
				})
				Expect(err).To(Not(HaveOccurred()))
			}

			By("Verifying service account was created with annotations")
			serviceAccountNN := types.NamespacedName{
				Name:      common.NodeServiceAccountName,
				Namespace: sensorNamespacedName.Namespace,
			}
			Eventually(func() map[string]string {
				sa := &corev1.ServiceAccount{}
				err := k8sClient.Get(ctx, serviceAccountNN, sa)
				if err != nil {
					return nil
				}
				return sa.Annotations
			}, time.Minute, time.Second).Should(And(
				HaveKeyWithValue("test-annotation", "test-value"),
				HaveKeyWithValue("another-key", "another-value"),
			))

			By("Adding external annotations directly to the service account")
			sa := &corev1.ServiceAccount{}
			Eventually(func() error {
				return k8sClient.Get(ctx, serviceAccountNN, sa)
			}, time.Minute, time.Second).Should(Succeed())

			if sa.Annotations == nil {
				sa.Annotations = make(map[string]string)
			}
			sa.Annotations["external-system/annotation"] = "external-value"
			Expect(k8sClient.Update(ctx, sa)).To(Succeed())

			By("Updating operator-managed annotations in FalconNodeSensor spec")
			Eventually(func() error {
				fn := &falconv1alpha1.FalconNodeSensor{}
				err := k8sClient.Get(ctx, sensorNamespacedName, fn)
				if err != nil {
					return err
				}
				fn.Spec.Node.ServiceAccount.Annotations = map[string]string{
					"test-annotation": "updated-value",
					"new-key":         "new-value",
				}
				return k8sClient.Update(ctx, fn)
			}, time.Minute, time.Second).Should(Succeed())

			By("Reconciling again to apply the annotation changes")
			_, err = reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: sensorNamespacedName,
			})
			Expect(err).To(Not(HaveOccurred()))

			By("Verifying operator annotations are updated")
			Eventually(func() map[string]string {
				updated := &corev1.ServiceAccount{}
				_ = k8sClient.Get(ctx, serviceAccountNN, updated)
				return updated.Annotations
			}, time.Minute, time.Second).Should(And(
				HaveKeyWithValue("test-annotation", "updated-value"),
				HaveKeyWithValue("new-key", "new-value"),
			))

			By("Verifying external annotation is still present")
			finalSA := &corev1.ServiceAccount{}
			Expect(k8sClient.Get(ctx, serviceAccountNN, finalSA)).To(Succeed())
			Expect(finalSA.Annotations).To(HaveKeyWithValue("external-system/annotation", "external-value"))
		})
	})
})
