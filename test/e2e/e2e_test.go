package e2e

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/test/utils"
	corev1 "k8s.io/api/core/v1"

	//nolint:golint
	//nolint:revive
	. "github.com/onsi/ginkgo/v2"

	//nolint:golint
	//nolint:revive
	. "github.com/onsi/gomega"
)

// Environment Variables:
//   USE_EXISTING_OPERATOR      - Set to "true" to run tests against an existing operator installation
//                                without installing OLM, building images, installing CRDs,
//                                or deploying the operator. When set, the tests will use
//                                the operator deployment already present in the cluster.
//   OPERATOR_NAMESPACE         - Override the namespace where the operator is deployed.
//                                Defaults to "falcon-operator" when USE_EXISTING_OPERATOR=true,
//                                otherwise defaults to "falcon-operator-system".
//   BUNDLE_IMG                 - (Optional) Use OLM bundle installation method instead of
//                                traditional make deploy. Only used when USE_EXISTING_OPERATOR
//                                is not set.
//   OPERATOR_IMAGE             - (Optional) Custom operator image to use. Only used when
//                                USE_EXISTING_OPERATOR is not set and BUNDLE_IMG is not set.
//   SKIP_TESTS                 - (Optional) Comma-delimited list of resource kinds to skip.
//                                Examples: "FalconNodeSensor", "FalconAdmission,FalconContainer"
//   RECONCILE_LOOP_CHECK       - (Optional) Set to "true" to enable reconcile loop validation.
//
// Example usage with existing operator installation:
//   USE_EXISTING_OPERATOR=true OPERATOR_NAMESPACE=falcon-operator go test ./test/e2e/...
//
// Example usage skipping specific tests:
//   SKIP_TESTS="FalconNodeSensor,FalconAdmission" go test ./test/e2e/...
//
// Example usage enabling reconcile loop checks:
//   RECONCILE_LOOP_CHECK=true go test ./test/e2e/...
//
// Example usage running only the image selection order specs:
//   make test-e2e GINKGO_LABEL_FILTER=ImageSelection

// constant parts of the file
const (
	defaultTimeout                  = 3 * time.Minute
	defaultPollPeriod               = 5 * time.Second
	reconcileLoopValidationDuration = 30 * time.Second
	reconcileLoopThreshold          = 0
	metricsServiceName              = "falcon-operator-controller-manager-metrics-service"
	metricsRoleBindingName          = "falcon-operator-metrics-binding"
	serviceAccountName              = "falcon-operator-controller-manager"
	metricsReaderRoleName           = "falcon-operator-metrics-reader"
	falconSecretNamespace           = "falcon-secrets"
	falconSecretName                = "falcon-secret"
	shouldBeRunning                 = true
	shouldBeTerminated              = false
)

var (
	namespace          string
	skipMetricsTest    bool
	controllerPodName  string
	reconcileLoopCheck bool
)

var _ = Describe("falcon", Ordered, func() {
	BeforeAll(func() {
		skipMetricsTest = false

		reconcileLoopCheck = os.Getenv("RECONCILE_LOOP_CHECK") == "true"
		if reconcileLoopCheck {
			By("RECONCILE_LOOP_CHECK: reconcile loop validation will be performed")
		} else {
			By("RECONCILE_LOOP_CHECK not set: skipping reconcile loop validation for faster tests")
		}

		useExistingOperator := os.Getenv("USE_EXISTING_OPERATOR") == "true"

		// Set namespace based on environment or default
		if ns := os.Getenv("OPERATOR_NAMESPACE"); ns != "" {
			namespace = ns
		} else if useExistingOperator {
			namespace = "falcon-operator"
		} else {
			namespace = "falcon-operator-system"
		}

		if useExistingOperator {
			By("using existing operator installation in namespace: " + namespace)
			// Skip namespace creation for existing operator installations

			// Check if metrics service exists in the cluster
			cmd := exec.Command("kubectl", "get", "service", metricsServiceName, "-n", namespace)
			_, err := utils.Run(cmd)
			if err != nil {
				// Metrics service doesn't exist, skip metrics test
				skipMetricsTest = true
				By("metrics service not found in existing operator installation - skipping metrics test")
			}

			return
		}

		// The namespace can be created when we run make install
		// However, in this test we want to ensure that the solution
		// can run in a ns labeled as privileged. Therefore, we are
		// creating the namespace and labeling it.
		By("creating manager namespace")

		cmd := exec.Command("kubectl", "create", "ns", namespace)
		_, _ = utils.Run(cmd)

		By("labeling enforce the namespace where the Operator and Operand(s) will run")
		cmd = exec.Command("kubectl", "label", "--overwrite", "ns", namespace,
			"pod-security.kubernetes.io/audit=privileged",
			"pod-security.kubernetes.io/enforce-version=latest",
			"pod-security.kubernetes.io/enforce=privileged")
		_, err := utils.Run(cmd)
		Expect(err).To(Not(HaveOccurred()))
	})

	AfterEach(func() {
		if !reconcileLoopCheck {
			return
		}

		report := CurrentSpecReport()

		// Only run for "deploy successfully" tests, not "cleanup" tests
		if !strings.Contains(report.LeafNodeText, "should deploy successfully") {
			return
		}

		labels := report.Labels()

		// Handle FalconDeployment specially - it creates multiple resources
		if slices.Contains(labels, "FalconDeployment") {
			var wg sync.WaitGroup
			// Check all possible resources that FalconDeployment might create
			kinds := []string{falconDeploymentConfig.kind, kacConfig.kind, sidecarConfig.kind, nodeConfig.kind, iarConfig.kind}

			for _, kind := range kinds {
				wg.Add(1)
				go func(k string) {
					defer wg.Done()
					defer GinkgoRecover()
					validateNoReconcileLoop(controllerPodName, namespace, k, reconcileLoopValidationDuration, reconcileLoopThreshold)
				}(kind)
			}
			wg.Wait()
			return
		}

		// For single resource tests
		var kind string
		if slices.Contains(labels, "FalconNodeSensor") {
			kind = nodeConfig.kind
		} else if slices.Contains(labels, "FalconAdmission") {
			kind = kacConfig.kind
		} else if slices.Contains(labels, "FalconContainer") {
			kind = sidecarConfig.kind
		} else if slices.Contains(labels, "FalconClusterGuard") {
			kind = fcgConfig.kind
		}

		if kind != "" {
			validateNoReconcileLoop(controllerPodName, namespace, kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
		}
	})

	AfterAll(func() {
		useExistingOperator := os.Getenv("USE_EXISTING_OPERATOR") == "true"

		// Clean up CRD instances for all cluster types (existing operator or not)
		By("cleaning up CRD instances")

		// Delete FalconDeployment instances (which may include multiple sensors)
		By("deleting FalconDeployment instances")
		cmd := exec.Command("kubectl", "delete", "falcondeployment", "--all", "-A", "--timeout=60s", "--ignore-not-found=true")
		_, _ = utils.Run(cmd)

		// Delete individual CRD instances
		By("deleting FalconNodeSensor instances")
		cmd = exec.Command("kubectl", "delete", "falconnodesensor", "--all", "-A", "--timeout=60s", "--ignore-not-found=true")
		_, _ = utils.Run(cmd)

		By("deleting FalconAdmission instances")
		cmd = exec.Command("kubectl", "delete", "falconadmission", "--all", "-A", "--timeout=60s", "--ignore-not-found=true")
		_, _ = utils.Run(cmd)

		By("deleting FalconContainer instances")
		cmd = exec.Command("kubectl", "delete", "falconcontainer", "--all", "-A", "--timeout=60s", "--ignore-not-found=true")
		_, _ = utils.Run(cmd)

		By("deleting FalconImageAnalyzer instances")
		cmd = exec.Command("kubectl", "delete", "falconimageanalyzer", "--all", "-A", "--timeout=60s", "--ignore-not-found=true")
		_, _ = utils.Run(cmd)

		By("deleting FalconClusterGuard instances")
		cmd = exec.Command("kubectl", "delete", "falconclusterguard", "--all", "-A", "--timeout=60s", "--ignore-not-found=true")
		_, _ = utils.Run(cmd)

		// Clean up test-created namespaces
		By("cleaning up test namespaces")
		testNamespaces := []string{
			nodeConfig.namespace,       // falcon-system, also FalconClusterGuard
			kacConfig.namespace,        // falcon-kac
			iarConfig.namespace,        // falcon-iar
			fcgSidecarConfig.namespace, // falcon-container
			falconSecretNamespace,      // falcon-secrets
		}

		for _, ns := range testNamespaces {
			By("deleting namespace: " + ns)
			cmd = exec.Command("kubectl", "delete", "ns", ns, "--timeout=300s", "--ignore-not-found=true")
			_, _ = utils.Run(cmd)
		}

		if useExistingOperator {
			By("skipping operator cleanup for existing operator installation")
			return
		}

		// For non-existing operator installations, also clean up the operator
		// Check if BUNDLE_IMG was used for installation and clean up accordingly
		bundleImg := os.Getenv("BUNDLE_IMG")
		if bundleImg != "" {
			By("cleaning up OLM bundle installation")

			// Get the proper operator-sdk executable path (following Makefile logic)
			operatorSDKPath, err := getOperatorSDKPath()
			if err == nil {
				cmd := exec.Command(operatorSDKPath, "cleanup", "falcon-operator", "--namespace", namespace)
				_, _ = utils.Run(cmd)

				// Uninstall OLM only if not on OpenShift (OpenShift has built-in OLM)
				if !isOpenShift() {
					By("uninstalling OLM")
					cmd = exec.Command(operatorSDKPath, "olm", "uninstall")
					_, _ = utils.Run(cmd)
				} else {
					By("detected OpenShift - skipping OLM uninstall (managed by OpenShift)")
				}
			} else {
				By("operator-sdk not found for cleanup, attempting manual cleanup")
			}
		} else {
			By("cleaning up traditional deployment")
			cmd := exec.Command("make", "undeploy")
			_, _ = utils.Run(cmd)
		}

		By("removing manager namespace")
		cmd = exec.Command("kubectl", "delete", "ns", namespace, "--timeout=300s")
		_, _ = utils.Run(cmd)

		By("removing metrics cluster role binding")
		cmd = exec.Command("kubectl", "delete", "clusterrolebinding", metricsRoleBindingName, "--ignore-not-found=true")
		_, _ = utils.Run(cmd)

		// Only run make install for traditional deployment cleanup
		if bundleImg == "" {
			cmd = exec.Command("make", "uninstall")
			_, _ = utils.Run(cmd)
		}
	})

	Context("Falcon Operator", Label("FalconNodeSensor", "FalconAdmission", "FalconImageAnalyzer", "FalconContainer", "FalconDeployment", "FalconClusterGuard", "ImageSelection"), func() {
		It("should run successfully", func() {

			var err error
			useExistingOperator := os.Getenv("USE_EXISTING_OPERATOR") == "true"

			// Skip installation if using existing operator
			if useExistingOperator {
				By("skipping operator installation - using existing operator deployment")
			} else {
				// operatorImage stores the name of the image used in the example
				var operatorImage = "example.com/falcon-operator:v0.0.1"
				if image, ok := os.LookupEnv("OPERATOR_IMAGE"); ok {
					operatorImage = image
				}

				var outputMake []byte
				var cmd *exec.Cmd

				// Conditional installation: Use OLM bundle if BUNDLE_IMG is set, otherwise use traditional deployment
				// This allows testing both installation methods:
				// - OLM bundle: Set BUNDLE_IMG=<bundle-image-url> to test operator-sdk run bundle installation
				// - Traditional: Leave BUNDLE_IMG unset to use make deploy with custom operator image
				bundleImg := os.Getenv("BUNDLE_IMG")
				if bundleImg != "" {
					By("installing using OLM bundle: " + bundleImg)

					// Get the proper operator-sdk executable path (following Makefile logic)
					operatorSDKPath, err := getOperatorSDKPath()
					if err != nil {
						ExpectWithOffset(1, err).NotTo(HaveOccurred(), "operator-sdk is required when BUNDLE_IMG is set")
					}

					// Check if operator-sdk is available and working
					cmd = exec.Command(operatorSDKPath, "version")
					_, err = utils.Run(cmd)
					if err != nil {
						ExpectWithOffset(1, err).NotTo(HaveOccurred(), "operator-sdk is required when BUNDLE_IMG is set")
					}

					// Install OLM if not already present (skip on OpenShift as it has OLM built-in)
					if !isOpenShift() {
						By("installing OLM")
						cmd = exec.Command(operatorSDKPath, "olm", "install")
						_, err = utils.Run(cmd)
						if err != nil {
							By("OLM may already be installed, continuing...")
						}
					} else {
						By("detected OpenShift - skipping OLM installation (already built-in)")
					}

					// Run bundle installation
					By("deploying operator via OLM bundle")
					cmd = exec.Command(operatorSDKPath, "run", "bundle", bundleImg, "--namespace", namespace)
					outputMake, err = utils.Run(cmd)
					ExpectWithOffset(1, err).NotTo(HaveOccurred())
				} else {
					By("installing using traditional deployment method")

					cmd = exec.Command("kind", "get", "clusters")
					_, err = utils.Run(cmd)
					if err == nil {
						By("building the manager (Operator) image")
						cmd = exec.Command("make", "docker-build", fmt.Sprintf("IMG=%s", operatorImage))
						_, err = utils.Run(cmd)
						ExpectWithOffset(1, err).NotTo(HaveOccurred())

						By("loading the the manager(Operator) image on Kind")
						err = utils.LoadImageToKindClusterWithName(operatorImage)
						ExpectWithOffset(1, err).NotTo(HaveOccurred())
					}

					By("installing CRDs")
					cmd = exec.Command("make", "install")
					_, err = utils.Run(cmd)
					ExpectWithOffset(1, err).NotTo(HaveOccurred())

					By("deploying the controller-manager")
					cmd = exec.Command("make", "deploy", fmt.Sprintf("IMG=%s", operatorImage))
					outputMake, err = utils.Run(cmd)
					ExpectWithOffset(1, err).NotTo(HaveOccurred())
				}

				By("validating that manager Pod/container(s) are not restricted")
				ExpectWithOffset(1, outputMake).NotTo(ContainSubstring("Warning: would violate PodSecurity"))
			}

			By("validating that the controller-manager pod is running as expected")
			verifyControllerUp := func() error {
				// Get pod name
				cmd := exec.Command("kubectl", "get",
					"pods", "-l", "control-plane=controller-manager",
					"-o", "go-template={{ range .items }}{{ if not .metadata.deletionTimestamp }}{{ .metadata.name }}"+
						"{{ \"\\n\" }}{{ end }}{{ end }}",
					"-n", namespace,
				)
				podOutput, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				podNames := utils.GetNonEmptyLines(string(podOutput))
				if len(podNames) != 1 {
					return fmt.Errorf("expect 1 controller pods running, but got %d", len(podNames))
				}
				controllerPodName = podNames[0]
				ExpectWithOffset(2, controllerPodName).Should(ContainSubstring("controller-manager"))

				// Validate pod status
				cmd = exec.Command("kubectl", "get",
					"pods", controllerPodName, "-o", "jsonpath={.status.phase}",
					"-n", namespace,
				)
				status, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if string(status) != "Running" {
					return fmt.Errorf("controller pod in %s status", status)
				}
				return nil
			}
			EventuallyWithOffset(1, verifyControllerUp, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should ensure the metrics endpoint is serving metrics", func() {
			if skipMetricsTest {
				By("skipping metrics test - metrics service not available in non-OLM installation by default")
				Skip("Metrics test skipped due to missing metrics service")
			}

			// Skip ClusterRoleBinding creation on OpenShift as it may already exist or have different permissions
			if !isOpenShift() {
				By("creating a ClusterRoleBinding for the service account to allow access to metrics")
				cmd := exec.Command("kubectl", "create", "clusterrolebinding", metricsRoleBindingName,
					fmt.Sprintf("--clusterrole=%s", metricsReaderRoleName),
					fmt.Sprintf("--serviceaccount=%s:%s", namespace, serviceAccountName),
				)
				_, err := utils.Run(cmd)
				Expect(err).NotTo(HaveOccurred(), "Failed to create ClusterRoleBinding")

				// Ensure cleanup of ClusterRoleBinding even if test fails
				DeferCleanup(func() {
					By("cleaning up test ClusterRoleBinding")
					cmd := exec.Command("kubectl", "delete", "clusterrolebinding", metricsRoleBindingName, "--ignore-not-found=true")
					_, _ = utils.Run(cmd)
				})
			} else {
				By("skipping ClusterRoleBinding creation on OpenShift - using existing permissions")
			}

			By("validating that the metrics service is available")
			cmd := exec.Command("kubectl", "get", "service", metricsServiceName, "-n", namespace)
			_, err := utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Metrics service should exist")

			By("getting the service account token")
			token, err := serviceAccountToken()
			Expect(err).NotTo(HaveOccurred())
			Expect(token).NotTo(BeEmpty())

			By("waiting for the metrics endpoint to be ready")
			verifyMetricsEndpointReady := func(g Gomega) {
				cmd := exec.Command("kubectl", "get", "endpoints", metricsServiceName, "-n", namespace)
				output, err := utils.Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(output).To(ContainSubstring("8443"), "Metrics endpoint is not ready")
			}
			EventuallyWithOffset(1, verifyMetricsEndpointReady, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("verifying that the controller manager is serving the metrics server")
			verifyMetricsServerStarted := func(g Gomega) {
				cmd := exec.Command("kubectl", "logs", controllerPodName, "-n", namespace)
				output, err := utils.Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(output).To(ContainSubstring("controller-runtime.metrics\tServing metrics server"),
					"Metrics server not yet started")
			}
			EventuallyWithOffset(1, verifyMetricsServerStarted, defaultTimeout, defaultPollPeriod).Should(Succeed())

			// Skip curl-metrics pod on OpenShift due to security restrictions
			if !isOpenShift() {
				By("creating the curl-metrics pod to access the metrics endpoint")
				cmd = exec.Command("kubectl", "run", "curl-metrics", "--restart=Never",
					"--namespace", namespace,
					"--image=curlimages/curl:latest",
					"--overrides",
					fmt.Sprintf(`{
					"spec": {
						"containers": [{
							"name": "curl",
							"image": "curlimages/curl:latest",
							"command": ["/bin/sh", "-c"],
							"args": ["curl -v -k -H 'Authorization: Bearer %s' https://%s.%s.svc.cluster.local:8443/metrics"],
							"securityContext": {
								"allowPrivilegeEscalation": false,
								"capabilities": {
									"drop": ["ALL"]
								},
								"runAsNonRoot": true,
								"runAsUser": 1000,
								"seccompProfile": {
									"type": "RuntimeDefault"
								}
							}
						}],
						"serviceAccount": "%s"
					}
				}`, token, metricsServiceName, namespace, serviceAccountName))
				_, err = utils.Run(cmd)
				Expect(err).NotTo(HaveOccurred(), "Failed to create curl-metrics pod")

				// Ensure cleanup of curl-metrics pod
				DeferCleanup(func() {
					By("cleaning up curl-metrics pod")
					cmd := exec.Command("kubectl", "delete", "pod", "curl-metrics", "-n", namespace, "--ignore-not-found=true")
					_, _ = utils.Run(cmd)
				})

				By("waiting for the curl-metrics pod to complete.")
				verifyCurlUp := func(g Gomega) {
					cmd := exec.Command("kubectl", "get", "pods", "curl-metrics",
						"-o", "jsonpath={.status.phase}",
						"-n", namespace)
					output, err := utils.Run(cmd)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(output).To(ContainSubstring("Succeeded"), "curl pod in wrong status")
				}
				EventuallyWithOffset(1, verifyCurlUp, defaultTimeout, defaultPollPeriod).Should(Succeed())

				By("getting the metrics by checking curl-metrics logs")
				metricsOutput := getMetricsOutput()
				Expect(metricsOutput).To(ContainSubstring(
					"controller_runtime_reconcile_total",
				))
			} else {
				By("skipping curl-metrics pod on OpenShift - metrics endpoint verified via logs")
			}
		})
	})

	Context("Falcon Node Sensor", Label("FalconNodeSensor"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconnodesensor.yaml"
		It("should deploy successfully", func() {
			updateManifestApiCreds(manifest)
			nodeConfig.manageCrdInstance(crApply, manifest)
			nodeConfig.validateCrStatus()
			nodeConfig.validateDefaultValues()
			nodeConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			nodeConfig.manageCrdInstance(crDelete, manifest)
			nodeConfig.validateRunningStatus(shouldBeTerminated)
			nodeConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Node Sensor - GKE Autopilot", Label("FalconNodeSensor"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconnodesensor-gke-autopilot.yaml"
		It("should deploy successfully", func() {
			updateManifestApiCreds(manifest)
			nodeConfig.manageCrdInstance(crApply, manifest)
			nodeConfig.validateCrStatus()
			nodeConfig.validateInitContainerReadOnlyRootFilesystem()
			nodeConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			nodeConfig.manageCrdInstance(crDelete, manifest)
			nodeConfig.validateRunningStatus(shouldBeTerminated)
			nodeConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Admission Controller", Label("FalconAdmission"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconadmission.yaml"
		It("should deploy successfully", func() {
			updateManifestApiCreds(manifest)
			kacConfig.manageCrdInstance(crApply, manifest)
			kacConfig.validateRunningStatus(shouldBeRunning)
			kacConfig.validateCrStatus()
			kacConfig.validateDefaultValues()
			kacConfig.validateOperatorEnvVars()
		})
	})

	Context("Falcon Admission Controller", Label("FalconAdmission"), func() {
		It("should manage falcon-kac-meta configMap changes successfully", func() {
			manifest := "./config/samples/falcon_v1alpha1_falconadmission_custom_clustername.yaml"
			updateManifestApiCreds(manifest)

			By("update with a clustom clusterName")
			EventuallyWithOffset(1, func() error {
				cmd := exec.Command("kubectl", "apply", "-f", filepath.Join(projectDir, manifest), "-n", namespace)
				_, err := utils.Run(cmd)
				return err
			}, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("validate the cluster name in the falcon-kac-meta configMap has updated")
			EventuallyWithOffset(1, func() error {
				cmd := exec.Command("kubectl", "get", "configmap", "falcon-kac-meta",
					"-n", kacConfig.namespace, "-o", "jsonpath='{.data.ClusterName}'")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "test-cluster") {
					return fmt.Errorf("falcon-admission pod configMap not updated: %s", output)
				}
				return nil
			}, defaultTimeout, defaultPollPeriod).Should(Succeed())

			kacConfig.validateRunningStatus(shouldBeRunning)
		})
	})

	Context("Falcon Admission Controller", Label("FalconAdmission"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconadmission.yaml"
		It("should cleanup successfully", func() {
			kacConfig.manageCrdInstance(crDelete, manifest)
			kacConfig.validateRunningStatus(shouldBeTerminated)
			kacConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Sidecar Sensor", Label("FalconContainer"), func() {
		BeforeEach(func() {
			if isOpenShift() {
				Skip("FalconContainer is not supported on OpenShift - skipping")
			}
		})
		manifest := "./config/samples/falcon_v1alpha1_falconcontainer.yaml"
		It("should deploy successfully", func() {
			updateManifestApiCreds(manifest)
			sidecarConfig.manageCrdInstance(crApply, manifest)
			sidecarConfig.validateRunningStatus(shouldBeRunning)
			sidecarConfig.validateCrStatus()
			sidecarConfig.validateDefaultValues()
			sidecarConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			sidecarConfig.manageCrdInstance(crDelete, manifest)
			sidecarConfig.validateRunningStatus(shouldBeTerminated)
			sidecarConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Sidecar Sensor with Falcon Secret", Label("FalconContainer"), func() {
		BeforeEach(func() {
			if isOpenShift() {
				Skip("FalconContainer is not supported on OpenShift - skipping")
			}
		})
		manifest := "./config/samples/falcon_v1alpha1_falconcontainer-with-falcon-secret.yaml"
		It("should deploy successfully", func() {
			addFalconSecretToManifest(manifest)
			sidecarConfig.manageCrdInstance(crApply, manifest)
			sidecarConfig.validateRunningStatus(shouldBeRunning)
			sidecarConfig.validateCrStatus()
			sidecarConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			sidecarConfig.manageCrdInstance(crDelete, manifest)
			sidecarConfig.validateRunningStatus(shouldBeTerminated)
			secretConfig.deleteNamespace()
			sidecarConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Sidecar Sensor with AITap", Label("FalconContainer"), func() {
		BeforeEach(func() {
			if isOpenShift() {
				Skip("FalconContainer is not supported on OpenShift - skipping")
			}
		})
		manifest := "./config/samples/falcon_v1alpha1_falconcontainer-with-aitap.yaml"
		It("should deploy successfully", func() {
			updateManifestApiCreds(manifest)
			updateManifestWithAITapToken(manifest)
			updateManifestWithAITapBaseURL(manifest)
			sidecarConfig.manageCrdInstance(crApply, manifest)
			sidecarConfig.validateRunningStatus(shouldBeRunning)
			sidecarConfig.validateCrStatus()
			validateAITapSecrets()
			sidecarConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			sidecarConfig.manageCrdInstance(crDelete, manifest)
			sidecarConfig.validateRunningStatus(shouldBeTerminated)
			sidecarConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Deployment Controller with Container Sensor", Label("FalconDeployment"), func() {
		BeforeEach(func() {
			if isOpenShift() {
				Skip("FalconDeployment with Container sensor is not supported on OpenShift - skipping")
			}
		})
		manifest := "./config/samples/falcon_v1alpha1_falcondeployment-container-sensor.yaml"
		It("should deploy successfully", func() {
			err := applyManifestFile(manifest)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			kacConfig.validateRunningStatus(shouldBeRunning)
			kacConfig.validateCrStatus()
			kacConfig.validateOperatorEnvVars()
			sidecarConfig.validateRunningStatus(shouldBeRunning)
			sidecarConfig.validateCrStatus()
			sidecarConfig.validateOperatorEnvVars()
			iarConfig.validateRunningStatus(shouldBeRunning)
			iarConfig.validateCrStatus()
			iarConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			falconDeploymentConfig.manageCrdInstance(crDelete, manifest)
			kacConfig.validateRunningStatus(shouldBeTerminated)
			sidecarConfig.validateRunningStatus(shouldBeTerminated)
			iarConfig.validateRunningStatus(shouldBeTerminated)
			_, err := utils.Run(exec.Command("kubectl", "delete", "ns", falconSecretNamespace, "--ignore-not-found=true"))
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			sidecarConfig.waitForNamespaceDeletion()
			kacConfig.waitForNamespaceDeletion()
			iarConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Deployment Controller with Node Sensor", Label("FalconDeployment"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falcondeployment-node-sensor.yaml"
		It("should deploy successfully", func() {
			err := applyManifestFile(manifest)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			kacConfig.validateRunningStatus(shouldBeRunning)
			kacConfig.validateCrStatus()
			kacConfig.validateOperatorEnvVars()
			nodeConfig.validateRunningStatus(shouldBeRunning)
			nodeConfig.validateCrStatus()
			nodeConfig.validateOperatorEnvVars()
			iarConfig.validateRunningStatus(shouldBeRunning)
			iarConfig.validateCrStatus()
			iarConfig.validateDefaultValues()
			iarConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			falconDeploymentConfig.manageCrdInstance(crDelete, manifest)
			kacConfig.validateRunningStatus(shouldBeTerminated)
			nodeConfig.validateRunningStatus(shouldBeTerminated)
			iarConfig.validateRunningStatus(shouldBeTerminated)
			_, err := utils.Run(exec.Command("kubectl", "delete", "ns", falconSecretNamespace, "--ignore-not-found=true"))
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			nodeConfig.waitForNamespaceDeletion()
			kacConfig.waitForNamespaceDeletion()
			iarConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Deployment Controller with Node Sensor and Falcon Secret", Label("FalconDeployment"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falcondeployment-node-sensor-with-falcon-secret.yaml"
		It("should deploy successfully", func() {
			applyFalconDeploymentWithFalconSecret(manifest)
			kacConfig.validateRunningStatus(shouldBeRunning)
			kacConfig.validateCrStatus()
			kacConfig.validateOperatorEnvVars()
			nodeConfig.validateRunningStatus(shouldBeRunning)
			nodeConfig.validateCrStatus()
			nodeConfig.validateOperatorEnvVars()
			iarConfig.validateRunningStatus(shouldBeRunning)
			iarConfig.validateCrStatus()
			iarConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			falconDeploymentConfig.manageCrdInstance(crDelete, manifest)
			kacConfig.validateRunningStatus(shouldBeTerminated)
			nodeConfig.validateRunningStatus(shouldBeTerminated)
			iarConfig.validateRunningStatus(shouldBeTerminated)
			secretConfig.deleteNamespace()
			nodeConfig.waitForNamespaceDeletion()
			kacConfig.waitForNamespaceDeletion()
			iarConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Deployment Controller with Cluster Guard and Container Sensor", Label("FalconDeployment", "FalconClusterGuard"), func() {
		BeforeEach(func() {
			if isOpenShift() {
				Skip("FalconDeployment with Container sensor is not supported on OpenShift - skipping")
			}
		})
		manifest := "./config/samples/falcon_v1alpha1_falcondeployment-cluster-guard-container-sensor.yaml"
		// nodeSensor is disabled in the container-sensor manifest; skip the NodeSensorReady check.
		fcgContainerConfig := crConfig{
			kind:               fcgConfig.kind,
			namespace:          fcgConfig.namespace,
			metadataName:       fcgConfig.metadataName,
			componentName:      fcgConfig.componentName,
			nodeSensorDisabled: true,
		}
		It("should deploy successfully", func() {
			err := applyManifestFile(manifest)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			fcgContainerConfig.validateRunningStatus(shouldBeRunning)
			fcgContainerConfig.validateCrStatus()
			fcgContainerConfig.validateOperatorEnvVars()
			fcgIarConfig.validateRunningStatus(shouldBeRunning)
			fcgSidecarConfig.validateRunningStatus(shouldBeRunning)
			fcgSidecarConfig.validateCrStatus()
			fcgSidecarConfig.validateOperatorEnvVars()
		})
		It("should cleanup successfully", func() {
			falconDeploymentConfig.manageCrdInstance(crDelete, manifest)
			fcgContainerConfig.validateRunningStatus(shouldBeTerminated)
			fcgIarConfig.validateRunningStatus(shouldBeTerminated)
			fcgSidecarConfig.validateRunningStatus(shouldBeTerminated)
			_, err := utils.Run(exec.Command("kubectl", "delete", "ns", falconSecretNamespace, "--ignore-not-found=true"))
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			fcgSidecarConfig.waitForNamespaceDeletion()
			fcgContainerConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Deployment Controller with Cluster Guard", Label("FalconDeployment", "FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falcondeployment-cluster-guard-node-sensor.yaml"
		It("should deploy successfully", func() {
			err := applyManifestFile(manifest)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			fcgConfig.validateRunningStatus(shouldBeRunning)
			fcgConfig.validateCrStatus()
			fcgConfig.validateOperatorEnvVars()
			fcgNodeConfig.validateRunningStatus(shouldBeRunning)
			fcgIarConfig.validateRunningStatus(shouldBeRunning)
		})
		It("should cleanup successfully", func() {
			falconDeploymentConfig.manageCrdInstance(crDelete, manifest)
			fcgConfig.validateRunningStatus(shouldBeTerminated)
			fcgNodeConfig.validateRunningStatus(shouldBeTerminated)
			fcgIarConfig.validateRunningStatus(shouldBeTerminated)
			_, err := utils.Run(exec.Command("kubectl", "delete", "ns", falconSecretNamespace, "--ignore-not-found=true"))
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			fcgConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Deployment Controller with Cluster Guard and Falcon Secret", Label("FalconDeployment", "FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falcondeployment-cluster-guard-node-sensor-with-falcon-secret.yaml"
		It("should deploy successfully", func() {
			applyFalconDeploymentWithFalconSecret(manifest)
			fcgConfig.validateRunningStatus(shouldBeRunning)
			fcgConfig.validateCrStatus()
			fcgConfig.validateOperatorEnvVars()
			fcgNodeConfig.validateRunningStatus(shouldBeRunning)
			fcgIarConfig.validateRunningStatus(shouldBeRunning)
		})
		It("should cleanup successfully", func() {
			falconDeploymentConfig.manageCrdInstance(crDelete, manifest)
			fcgConfig.validateRunningStatus(shouldBeTerminated)
			fcgNodeConfig.validateRunningStatus(shouldBeTerminated)
			fcgIarConfig.validateRunningStatus(shouldBeTerminated)
			secretConfig.deleteNamespace()
			fcgConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Image Analyzer", Label("FalconImageAnalyzer"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconimageanalyzer.yaml"
		It("should deploy successfully", func() {
			By("loading and modifying the FalconImageAnalyzer manifest")
			var iar falconv1alpha1.FalconImageAnalyzer
			err := loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("applying the modified manifest")
			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			iarConfig.validateRunningStatus(shouldBeRunning)
			iarConfig.validateCrStatus()
			iarConfig.validateOperatorEnvVars()

			if reconcileLoopCheck {
				By("validating no reconcile loop after IAR deployment")
				validateNoReconcileLoop(controllerPodName, namespace, iarConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})

		It("should cleanup successfully", func() {
			iarConfig.manageCrdInstance(crDelete, manifest)
			iarConfig.validateRunningStatus(shouldBeTerminated)
			iarConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Image Analyzer Tolerations", Label("FalconImageAnalyzer"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconimageanalyzer.yaml"
		It("should deploy with tolerations successfully", func() {
			By("loading and modifying the FalconImageAnalyzer manifest")
			var iar falconv1alpha1.FalconImageAnalyzer
			err := loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Add tolerations at the spec level
			iar.Spec.Tolerations = []corev1.Toleration{
				{
					Key:               "node.kubernetes.io/not-ready",
					Operator:          corev1.TolerationOpExists,
					Effect:            corev1.TaintEffectNoExecute,
					TolerationSeconds: func(i int64) *int64 { return &i }(300),
				},
			}

			By("applying the modified manifest")
			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			iarConfig.validateRunningStatus(shouldBeRunning)
			iarConfig.validateCrStatus()
			iarConfig.validateOperatorEnvVars()

			if reconcileLoopCheck {
				By("validating no reconcile loop after IAR deployment")
				validateNoReconcileLoop(controllerPodName, namespace, iarConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}

			By("validating the deployment has the expected tolerations")
			validateTolerationsInDeployment := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-image-analyzer",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node.kubernetes.io/not-ready')].effect}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "NoExecute") {
					return fmt.Errorf("expected toleration not found in deployment: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateTolerationsInDeployment, defaultTimeout, defaultPollPeriod).Should(Succeed())

			if reconcileLoopCheck {
				By("validating no reconcile loop after adding tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, iarConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})

		It("should replace toleration when Key+Effect match but Value/Operator differ", func() {
			By("loading and modifying the FalconImageAnalyzer manifest with initial toleration")
			var iar falconv1alpha1.FalconImageAnalyzer
			err := loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Set initial toleration with Exists operator
			iar.Spec.Tolerations = []corev1.Toleration{
				{
					Key:      "app",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the manifest with initial toleration")
			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			if reconcileLoopCheck {
				By("validating no reconcile loop after initial tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, iarConfig.kind, reconcileLoopValidationDuration, 3)
			}

			By("validating initial toleration with Exists operator")
			validateInitialToleration := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-image-analyzer",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Exists") {
					return fmt.Errorf("expected Exists operator not found: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateInitialToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("updating toleration with same Key+Effect but different Operator and Value")
			err = loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Update to Equal operator with value for same Key+Effect
			iar.Spec.Tolerations = []corev1.Toleration{
				{
					Key:      "app",
					Operator: corev1.TolerationOpEqual,
					Value:    "falcon",
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the updated manifest")
			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating toleration was replaced with new Value and Operator")
			validateReplacedToleration := func() error {
				// Check for new operator
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-image-analyzer",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Equal") {
					return fmt.Errorf("expected Equal operator not found: %s", output)
				}

				// Check for new value
				cmd = exec.Command("kubectl", "get", "deployment", "falcon-image-analyzer",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')].value}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "falcon") {
					return fmt.Errorf("expected value 'falcon' not found: %s", output)
				}

				// Verify only one toleration with key 'app' exists
				cmd = exec.Command("kubectl", "get", "deployment", "falcon-image-analyzer",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')]}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				// Should only have one match (not duplicate)
				matches := strings.Count(string(output), `"key":"app"`)
				if matches > 1 {
					return fmt.Errorf("found %d tolerations with key 'app', expected 1: %s", matches, output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateReplacedToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())

			if reconcileLoopCheck {
				By("validating no reconcile loop after updating tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, iarConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})

		It("should allow multiple tolerations with same Key but different Effect", func() {
			By("loading and modifying the FalconImageAnalyzer manifest with multiple tolerations")
			var iar falconv1alpha1.FalconImageAnalyzer
			err := loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Set multiple tolerations with same Key but different Effects
			iar.Spec.Tolerations = []corev1.Toleration{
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
			}

			By("applying the manifest with multiple tolerations")
			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating both tolerations with same Key but different Effect exist")
			validateBothEffects := func() error {
				// Get all tolerations with key 'node-role'
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-image-analyzer",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node-role')]}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())

				// Verify both effects are present
				outputStr := string(output)
				if !strings.Contains(outputStr, "NoSchedule") {
					return fmt.Errorf("NoSchedule effect not found for key 'node-role': %s", outputStr)
				}
				if !strings.Contains(outputStr, "NoExecute") {
					return fmt.Errorf("NoExecute effect not found for key 'node-role': %s", outputStr)
				}

				// Verify we have exactly 2 tolerations with this key (one for each effect)
				effectCount := strings.Count(outputStr, `"effect":`)
				if effectCount != 2 {
					return fmt.Errorf("expected 2 tolerations with key 'node-role', found %d: %s", effectCount, outputStr)
				}
				return nil
			}
			EventuallyWithOffset(1, validateBothEffects, defaultTimeout, defaultPollPeriod).Should(Succeed())

			if reconcileLoopCheck {
				By("validating no reconcile loop after adding same Key but different Effect tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, iarConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})

		It("should cleanup successfully", func() {
			iarConfig.manageCrdInstance(crDelete, manifest)
			iarConfig.validateRunningStatus(shouldBeTerminated)
			iarConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Image Analyzer Log Verbosity", Label("FalconImageAnalyzer"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconimageanalyzer.yaml"
		It("should set LOG_VERBOSITY in the ConfigMap and trigger a rollout when logVerbosity changes", func() {
			By("loading and deploying the FalconImageAnalyzer manifest with logVerbosity=warn")
			var iar falconv1alpha1.FalconImageAnalyzer
			err := loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			iar.Spec.ImageAnalyzerConfig.LogVerbosity = "warn"

			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			iarConfig.validateRunningStatus(shouldBeRunning)

			By("validating LOG_VERBOSITY=warn is set in the ConfigMap")
			validateLogVerbosity := func() error {
				cmd := exec.Command("kubectl", "get", "configmap", "falcon-image-analyzer-config",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.data.LOG_VERBOSITY}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if string(output) != "warn" {
					return fmt.Errorf("expected LOG_VERBOSITY=warn, got %q", string(output))
				}
				return nil
			}
			EventuallyWithOffset(1, validateLogVerbosity, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("updating logVerbosity to error and validating ConfigMap and rollout")
			err = loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			iar.Spec.ImageAnalyzerConfig.LogVerbosity = "error"

			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating LOG_VERBOSITY=error is reflected in the ConfigMap")
			validateLogVerbosityUpdated := func() error {
				cmd := exec.Command("kubectl", "get", "configmap", "falcon-image-analyzer-config",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.data.LOG_VERBOSITY}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if string(output) != "error" {
					return fmt.Errorf("expected LOG_VERBOSITY=error, got %q", string(output))
				}
				return nil
			}
			EventuallyWithOffset(1, validateLogVerbosityUpdated, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("validating the deployment was rolled (falcon.config.version annotation incremented)")
			validateRollout := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-image-analyzer",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.spec.template.metadata.annotations.falcon\\.config\\.version}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if string(output) == "" {
					return fmt.Errorf("expected falcon.config.version annotation to be set after config change")
				}
				return nil
			}
			EventuallyWithOffset(1, validateRollout, defaultTimeout, defaultPollPeriod).Should(Succeed())

			if reconcileLoopCheck {
				By("validating no reconcile loop after logVerbosity change")
				validateNoReconcileLoop(controllerPodName, namespace, iarConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})

		It("should default LOG_VERBOSITY to info when logVerbosity is not set", func() {
			By("loading and deploying the FalconImageAnalyzer manifest without setting logVerbosity")
			var iar falconv1alpha1.FalconImageAnalyzer
			err := loadManifest(manifest, &iar)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			err = applyManifest(&iar, iarConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			iarConfig.validateRunningStatus(shouldBeRunning)
			iarConfig.validateDefaultValues()

			By("validating LOG_VERBOSITY defaults to info in the ConfigMap")
			validateDefaultLogVerbosity := func() error {
				cmd := exec.Command("kubectl", "get", "configmap", "falcon-image-analyzer-config",
					"-n", iarConfig.namespace,
					"-o", "jsonpath={.data.LOG_VERBOSITY}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if string(output) != "info" {
					return fmt.Errorf("expected LOG_VERBOSITY=info (default), got %q", string(output))
				}
				return nil
			}
			EventuallyWithOffset(1, validateDefaultLogVerbosity, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should cleanup successfully", func() {
			iarConfig.manageCrdInstance(crDelete, manifest)
			iarConfig.validateRunningStatus(shouldBeTerminated)
			iarConfig.waitForNamespaceDeletion()
		})
	})

	Context("Falcon Admission Controller Tolerations", Label("FalconAdmission"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconadmission.yaml"
		It("should deploy successfully", func() {
			By("loading and modifying the FalconAdmission manifest")
			var admission falconv1alpha1.FalconAdmission
			err := loadManifest(manifest, &admission)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Add tolerations to AdmissionConfig
			admission.Spec.AdmissionConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "node.kubernetes.io/memory-pressure",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the modified manifest")
			err = applyManifest(&admission, kacConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			kacConfig.validateRunningStatus(shouldBeRunning)
			kacConfig.validateCrStatus()

			By("validating the deployment has the expected tolerations")
			validateTolerationsInDeployment := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-kac",
					"-n", kacConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node.kubernetes.io/memory-pressure')].effect}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "NoSchedule") {
					return fmt.Errorf("expected toleration not found in deployment: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateTolerationsInDeployment, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should preserve system-added tolerations", func() {
			By("getting current tolerations")
			cmd := exec.Command("kubectl", "get", "deployment", "falcon-kac",
				"-n", kacConfig.namespace,
				"-o", "jsonpath={.spec.template.spec.tolerations}")
			currentTolerations, err := utils.Run(cmd)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("loading and modifying the FalconAdmission manifest with additional tolerations")
			var admission falconv1alpha1.FalconAdmission
			err = loadManifest(manifest, &admission)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Add multiple tolerations to AdmissionConfig
			admission.Spec.AdmissionConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "node.kubernetes.io/memory-pressure",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
				{
					Key:      "custom-taint",
					Operator: corev1.TolerationOpEqual,
					Value:    "true",
					Effect:   corev1.TaintEffectNoExecute,
				},
			}

			By("applying the updated manifest")
			err = applyManifest(&admission, kacConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating both old and new tolerations are present")
			validateBothTolerations := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-kac",
					"-n", kacConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations}")
				updatedTolerations, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())

				tolerationsStr := string(updatedTolerations)
				if !strings.Contains(tolerationsStr, "node.kubernetes.io/memory-pressure") {
					return fmt.Errorf("previous toleration not preserved: %s", tolerationsStr)
				}
				if !strings.Contains(tolerationsStr, "custom-taint") {
					return fmt.Errorf("new toleration not found: %s", tolerationsStr)
				}

				// Verify we have at least the tolerations we specified
				// (may have additional system-added ones)
				if len(currentTolerations) > 0 && len(updatedTolerations) < len(currentTolerations) {
					return fmt.Errorf("tolerations count decreased unexpectedly")
				}
				return nil
			}
			EventuallyWithOffset(1, validateBothTolerations, defaultTimeout, defaultPollPeriod).Should(Succeed())

			if reconcileLoopCheck {
				By("validating no reconcile loop after toleration changes")
				// Triggers a rollout of a new deployment
				validateNoReconcileLoop(controllerPodName, namespace, kacConfig.kind, reconcileLoopValidationDuration, 3)
			}
		})

		It("should replace toleration when Key+Effect match but Value/Operator differ", func() {
			By("loading and modifying the FalconAdmission manifest with initial toleration")
			var admission falconv1alpha1.FalconAdmission
			err := loadManifest(manifest, &admission)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Set initial toleration with Exists operator
			admission.Spec.AdmissionConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "environment",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the manifest with initial toleration")
			err = applyManifest(&admission, kacConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			if reconcileLoopCheck {
				By("validating no reconcile loop after initial tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, kacConfig.kind, reconcileLoopValidationDuration, 4)
			}

			By("validating initial toleration with Exists operator")
			validateInitialToleration := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-kac",
					"-n", kacConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Exists") {
					return fmt.Errorf("expected Exists operator not found: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateInitialToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("updating toleration with same Key+Effect but different Operator and Value")
			err = loadManifest(manifest, &admission)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Update to Equal operator with value for same Key+Effect
			admission.Spec.AdmissionConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "environment",
					Operator: corev1.TolerationOpEqual,
					Value:    "production",
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the updated manifest")
			err = applyManifest(&admission, kacConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			if reconcileLoopCheck {
				By("validating no reconcile loop after updating tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, kacConfig.kind, reconcileLoopValidationDuration, 4)
			}

			By("validating toleration was replaced with new Value and Operator")
			validateReplacedToleration := func() error {
				// Check for new operator
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-kac",
					"-n", kacConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Equal") {
					return fmt.Errorf("expected Equal operator not found: %s", output)
				}

				// Check for new value
				cmd = exec.Command("kubectl", "get", "deployment", "falcon-kac",
					"-n", kacConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')].value}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "production") {
					return fmt.Errorf("expected value 'production' not found: %s", output)
				}

				// Verify only one toleration with key 'environment' exists
				cmd = exec.Command("kubectl", "get", "deployment", "falcon-kac",
					"-n", kacConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')]}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				// Should only have one match (not duplicate)
				matches := strings.Count(string(output), `"key":"environment"`)
				if matches > 1 {
					return fmt.Errorf("found %d tolerations with key 'environment', expected 1: %s", matches, output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateReplacedToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should allow multiple tolerations with same Key but different Effect", func() {
			By("loading and modifying the FalconAdmission manifest with multiple tolerations")
			var admission falconv1alpha1.FalconAdmission
			err := loadManifest(manifest, &admission)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			// Set multiple tolerations with same Key but different Effects
			admission.Spec.AdmissionConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "node-type",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
				{
					Key:      "node-type",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoExecute,
				},
			}

			By("applying the manifest with multiple tolerations")
			err = applyManifest(&admission, kacConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			if reconcileLoopCheck {
				By("validating no reconcile loop after adding multiple tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, kacConfig.kind, reconcileLoopValidationDuration, 4)
			}

			By("validating both tolerations with same Key but different Effect exist")
			validateBothEffects := func() error {
				// Get all tolerations with key 'node-type'
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-kac",
					"-n", kacConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node-type')]}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())

				// Verify both effects are present
				outputStr := string(output)
				if !strings.Contains(outputStr, "NoSchedule") {
					return fmt.Errorf("NoSchedule effect not found for key 'node-type': %s", outputStr)
				}
				if !strings.Contains(outputStr, "NoExecute") {
					return fmt.Errorf("NoExecute effect not found for key 'node-type': %s", outputStr)
				}

				// Verify we have exactly 2 tolerations with this key (one for each effect)
				effectCount := strings.Count(outputStr, `"effect":`)
				if effectCount != 2 {
					return fmt.Errorf("expected 2 tolerations with key 'node-type', found %d: %s", effectCount, outputStr)
				}
				return nil
			}
			EventuallyWithOffset(1, validateBothEffects, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should cleanup successfully", func() {
			kacConfig.manageCrdInstance(crDelete, manifest)
			kacConfig.validateRunningStatus(shouldBeTerminated)
			kacConfig.waitForNamespaceDeletion()
		})
	})

	// The image selection specs check which image the operator puts in the component Deployment or DaemonSet:
	// image → CrowdStrike API (when credentials are configured) → RELATED_IMAGE_* bundled image → not deployed.
	// The operator runs with RELATED_IMAGE_* set, as it does when installed through the OpenShift OLM bundle.
	// The fake example.com images are only compared against the workload spec; their pods are not expected to run.
	Context("Falcon Admission Controller Image Selection", Label("FalconAdmission", "ImageSelection"), func() {
		const (
			relatedImageEnv = "RELATED_IMAGE_ADMISSION_CONTROLLER"
			customImage     = "example.com/falcon-kac:custom-e2e"
		)
		manifest := "./config/samples/falcon_v1alpha1_falconadmission.yaml"
		fakeCID := "0123456789abcdef0123456789abcdef-12"
		var bundledImage string
		restoreOperatorEnv := func() {}

		// newAdmission returns the sample FalconAdmission configured as in an isolated environment:
		// no Falcon API credentials and an explicit CID
		newAdmission := func() *falconv1alpha1.FalconAdmission {
			var admission falconv1alpha1.FalconAdmission
			ExpectWithOffset(1, loadManifest(manifest, &admission)).To(Succeed())
			admission.Spec.FalconAPI = nil
			admission.Spec.Falcon.CID = &fakeCID
			return &admission
		}

		BeforeAll(func() {
			bundledImage, restoreOperatorEnv = useBundledImage(relatedImageEnv, "example.com/falcon-kac:bundled-e2e")
		})

		AfterEach(func() {
			kacConfig.deleteCrInstance()
		})

		AfterAll(func() {
			restoreOperatorEnv()
		})

		It("should use the bundled image when no Falcon API credentials are configured", func() {
			Expect(applyManifest(newAdmission(), kacConfig.namespace)).To(Succeed())
			kacConfig.validateWorkloadImage(Equal(bundledImage))
		})

		It("should use the bundled image when only client_id is set", func() {
			admission := newAdmission()
			admission.Spec.FalconAPI = &falconv1alpha1.FalconAPI{ClientId: "e2e-client-id-only", CloudRegion: "us-1"}
			Expect(applyManifest(admission, kacConfig.namespace)).To(Succeed())
			kacConfig.validateWorkloadImage(Equal(bundledImage))
		})

		It("should prefer image over the bundled image", func() {
			admission := newAdmission()
			admission.Spec.Image = customImage
			Expect(applyManifest(admission, kacConfig.namespace)).To(Succeed())
			kacConfig.validateWorkloadImage(Equal(customImage))
		})

		It("should use the CrowdStrike API instead of the bundled image when credentials are configured", func() {
			clientID, clientSecret := getCredentials()
			if clientID == "" || clientSecret == "" {
				Skip("FALCON_CLIENT_ID and FALCON_CLIENT_SECRET are required")
			}

			admission := newAdmission()
			admission.Spec.Falcon.CID = nil
			admission.Spec.FalconAPI = &falconv1alpha1.FalconAPI{
				ClientId:     clientID,
				ClientSecret: clientSecret,
				CloudRegion:  "autodiscover",
			}
			Expect(applyManifest(admission, kacConfig.namespace)).To(Succeed())
			kacConfig.validateWorkloadImage(And(ContainSubstring("crowdstrike.com/"), Not(Equal(bundledImage))))
		})

		It("should not deploy when no image, credentials or bundled image are available", func() {
			deployment := operatorDeploymentName()
			if isOperatorManagedByOLM(deployment) {
				Skip(fmt.Sprintf("%s cannot be unset on an operator managed by OLM", relatedImageEnv))
			}

			// The env var is restored in AfterAll
			setOperatorEnv(deployment, relatedImageEnv, "")
			Expect(applyManifest(newAdmission(), kacConfig.namespace)).To(Succeed())
			kacConfig.validateNotDeployed(time.Minute)
			validateOperatorLogError("missing falcon_api in CRD spec")
		})
	})

	Context("Falcon Image Analyzer Image Selection", Label("FalconImageAnalyzer", "ImageSelection"), func() {
		const customImage = "example.com/falcon-imageanalyzer:custom-e2e"
		manifest := "./config/samples/falcon_v1alpha1_falconimageanalyzer.yaml"
		var bundledImage string
		restoreOperatorEnv := func() {}

		BeforeAll(func() {
			clientID, clientSecret := getCredentials()
			if clientID == "" || clientSecret == "" {
				Skip("FALCON_CLIENT_ID and FALCON_CLIENT_SECRET are required: FalconImageAnalyzer always requires Falcon API credentials")
			}
			bundledImage, restoreOperatorEnv = useBundledImage("RELATED_IMAGE_IMAGE_ANALYZER", "example.com/falcon-imageanalyzer:bundled-e2e")
		})

		AfterEach(func() {
			iarConfig.deleteCrInstance()
		})

		AfterAll(func() {
			restoreOperatorEnv()
		})

		It("should not use the bundled image because credentials are always configured", func() {
			var iar falconv1alpha1.FalconImageAnalyzer
			Expect(loadManifest(manifest, &iar)).To(Succeed())
			Expect(applyManifest(&iar, iarConfig.namespace)).To(Succeed())
			iarConfig.validateWorkloadImage(And(ContainSubstring("crowdstrike.com/"), Not(Equal(bundledImage))))
		})

		It("should use image for isolated environments", func() {
			var iar falconv1alpha1.FalconImageAnalyzer
			Expect(loadManifest(manifest, &iar)).To(Succeed())
			iar.Spec.Image = customImage
			Expect(applyManifest(&iar, iarConfig.namespace)).To(Succeed())
			iarConfig.validateWorkloadImage(Equal(customImage))
		})
	})

	Context("Falcon Sidecar Sensor Image Selection", Label("FalconContainer", "ImageSelection"), func() {
		const (
			relatedImageEnv = "RELATED_IMAGE_SIDECAR_SENSOR"
			customImage     = "example.com/falcon-container:custom-e2e"
		)
		manifest := "./config/samples/falcon_v1alpha1_falconcontainer.yaml"
		fakeCID := "0123456789abcdef0123456789abcdef-12"
		var bundledImage string
		restoreOperatorEnv := func() {}

		// newContainer returns the sample FalconContainer configured as in an isolated environment:
		// no Falcon API credentials and an explicit CID. Default namespace injection is disabled because
		// the injector webhook fails closed, so an injector that cannot pull its image would block pod
		// creation in every namespace.
		newContainer := func() *falconv1alpha1.FalconContainer {
			var container falconv1alpha1.FalconContainer
			ExpectWithOffset(1, loadManifest(manifest, &container)).To(Succeed())
			container.Spec.FalconAPI = nil
			container.Spec.Falcon.CID = &fakeCID
			container.Spec.Injector.DisableDefaultNSInjection = true
			return &container
		}

		BeforeAll(func() {
			if isOpenShift() {
				Skip("FalconContainer is not supported on OpenShift - skipping")
			}
			bundledImage, restoreOperatorEnv = useBundledImage(relatedImageEnv, "example.com/falcon-container:bundled-e2e")
		})

		AfterEach(func() {
			sidecarConfig.deleteCrInstance()
		})

		AfterAll(func() {
			restoreOperatorEnv()
		})

		It("should use the bundled image when no Falcon API credentials are configured", func() {
			Expect(applyManifest(newContainer(), sidecarConfig.namespace)).To(Succeed())
			sidecarConfig.validateWorkloadImage(Equal(bundledImage))
		})

		It("should use the bundled image when only client_id is set", func() {
			container := newContainer()
			container.Spec.FalconAPI = &falconv1alpha1.FalconAPI{ClientId: "e2e-client-id-only", CloudRegion: "us-1"}
			Expect(applyManifest(container, sidecarConfig.namespace)).To(Succeed())
			sidecarConfig.validateWorkloadImage(Equal(bundledImage))
		})

		It("should prefer image over the bundled image", func() {
			container := newContainer()
			image := customImage
			container.Spec.Image = &image
			Expect(applyManifest(container, sidecarConfig.namespace)).To(Succeed())
			sidecarConfig.validateWorkloadImage(Equal(customImage))
		})

		It("should use the CrowdStrike API instead of the bundled image when credentials are configured", func() {
			clientID, clientSecret := getCredentials()
			if clientID == "" || clientSecret == "" {
				Skip("FALCON_CLIENT_ID and FALCON_CLIENT_SECRET are required")
			}

			container := newContainer()
			container.Spec.Falcon.CID = nil
			container.Spec.FalconAPI = &falconv1alpha1.FalconAPI{
				ClientId:     clientID,
				ClientSecret: clientSecret,
				CloudRegion:  "autodiscover",
			}
			Expect(applyManifest(container, sidecarConfig.namespace)).To(Succeed())
			sidecarConfig.validateWorkloadImage(And(ContainSubstring("crowdstrike.com/"), Not(Equal(bundledImage))))
		})

		It("should not deploy when no image, credentials or bundled image are available", func() {
			deployment := operatorDeploymentName()
			if isOperatorManagedByOLM(deployment) {
				Skip(fmt.Sprintf("%s cannot be unset on an operator managed by OLM", relatedImageEnv))
			}

			// The env var is restored in AfterAll
			setOperatorEnv(deployment, relatedImageEnv, "")
			Expect(applyManifest(newContainer(), sidecarConfig.namespace)).To(Succeed())
			sidecarConfig.validateNotDeployed(time.Minute)
			validateOperatorLogError("missing falcon_api in CRD spec")
		})
	})

	Context("Falcon Node Sensor Image Selection", Label("FalconNodeSensor", "ImageSelection"), func() {
		const (
			relatedImageEnv = "RELATED_IMAGE_NODE_SENSOR"
			customImage     = "example.com/falcon-sensor:custom-e2e"
		)
		manifest := "./config/samples/falcon_v1alpha1_falconnodesensor.yaml"
		fakeCID := "0123456789abcdef0123456789abcdef-12"
		var bundledImage string
		restoreOperatorEnv := func() {}

		// newNodeSensor returns the sample FalconNodeSensor configured as in an isolated environment:
		// no Falcon API credentials and an explicit CID. Node cleanup is disabled because the cleanup
		// DaemonSet runs the sensor image and the operator waits for its pods before removing the finalizer,
		// so deleting a FalconNodeSensor with an image that cannot be pulled would never finish.
		newNodeSensor := func() *falconv1alpha1.FalconNodeSensor {
			var nodeSensor falconv1alpha1.FalconNodeSensor
			ExpectWithOffset(1, loadManifest(manifest, &nodeSensor)).To(Succeed())
			nodeSensor.Spec.FalconAPI = nil
			nodeSensor.Spec.Falcon.CID = &fakeCID
			disableCleanup := true
			nodeSensor.Spec.Node.NodeCleanup = &disableCleanup
			return &nodeSensor
		}

		BeforeAll(func() {
			bundledImage, restoreOperatorEnv = useBundledImage(relatedImageEnv, "example.com/falcon-sensor:bundled-e2e")
		})

		AfterEach(func() {
			nodeConfig.deleteCrInstance()
		})

		AfterAll(func() {
			restoreOperatorEnv()
		})

		It("should use the bundled image when no Falcon API credentials are configured", func() {
			Expect(applyManifest(newNodeSensor(), nodeConfig.namespace)).To(Succeed())
			nodeConfig.validateWorkloadImage(Equal(bundledImage))
		})

		It("should use the bundled image when only client_id is set", func() {
			nodeSensor := newNodeSensor()
			nodeSensor.Spec.FalconAPI = &falconv1alpha1.FalconAPI{ClientId: "e2e-client-id-only", CloudRegion: "us-1"}
			Expect(applyManifest(nodeSensor, nodeConfig.namespace)).To(Succeed())
			nodeConfig.validateWorkloadImage(Equal(bundledImage))
		})

		It("should prefer node.image over the bundled image", func() {
			nodeSensor := newNodeSensor()
			nodeSensor.Spec.Node.Image = customImage
			Expect(applyManifest(nodeSensor, nodeConfig.namespace)).To(Succeed())
			nodeConfig.validateWorkloadImage(Equal(customImage))
		})

		It("should use the CrowdStrike API instead of the bundled image when credentials are configured", func() {
			clientID, clientSecret := getCredentials()
			if clientID == "" || clientSecret == "" {
				Skip("FALCON_CLIENT_ID and FALCON_CLIENT_SECRET are required")
			}

			// The real sensor image is pulled, so node cleanup can run and remove the sensor from the node
			nodeSensor := newNodeSensor()
			nodeSensor.Spec.Falcon.CID = nil
			nodeSensor.Spec.FalconAPI = &falconv1alpha1.FalconAPI{
				ClientId:     clientID,
				ClientSecret: clientSecret,
				CloudRegion:  "autodiscover",
			}
			enableCleanup := false
			nodeSensor.Spec.Node.NodeCleanup = &enableCleanup
			Expect(applyManifest(nodeSensor, nodeConfig.namespace)).To(Succeed())
			nodeConfig.validateWorkloadImage(And(ContainSubstring("crowdstrike.com/"), Not(Equal(bundledImage))))
		})

		It("should not deploy when no image, credentials or bundled image are available", func() {
			deployment := operatorDeploymentName()
			if isOperatorManagedByOLM(deployment) {
				Skip(fmt.Sprintf("%s cannot be unset on an operator managed by OLM", relatedImageEnv))
			}

			// The env var is restored in AfterAll
			setOperatorEnv(deployment, relatedImageEnv, "")
			Expect(applyManifest(newNodeSensor(), nodeConfig.namespace)).To(Succeed())
			nodeConfig.validateNotDeployed(time.Minute)
			validateOperatorLogError("missing falcon_api configuration")
		})
	})
	Context("Falcon Cluster Guard", Label("FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconclusterguard.yaml"
		It("should deploy successfully", func() {
			By("loading and modifying the FalconClusterGuard manifest")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("applying the modified manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcgConfig.validateRunningStatus(shouldBeRunning)
			fcgConfig.validateCrStatus()
			// fcgConfig.validateDefaultValues()

			if reconcileLoopCheck {
				By("validating no reconcile loop after FalconClusterGuard deployment")
				validateNoReconcileLoop(controllerPodName, namespace, fcgConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})
	})

	Context("Falcon Cluster Guard Sensitive Values", Label("FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconclusterguard.yaml"
		// A valid but fake token: the sensor provisions with it only on hosts that enforce one.
		const inlineToken = "0000ffff"
		sensitiveKeys := []string{"FALCONCTL_OPT_PROVISIONING_TOKEN", "AGENT_CLIENT_ID", "AGENT_CLIENT_SECRET"}

		It("keeps inline credentials out of ConfigMaps and warns that they will be deprecated", func() {
			By("deploying the sample FalconClusterGuard with an inline provisioning token")
			var fcg falconv1alpha1.FalconClusterGuard
			ExpectWithOffset(1, loadManifest(manifest, &fcg)).To(Succeed())
			fcg.Spec.Falcon.PToken = inlineToken
			ExpectWithOffset(1, applyManifest(&fcg, fcgConfig.namespace)).To(Succeed())
			fcgConfig.validateCrStatus()

			By("validating no FalconClusterGuard ConfigMap holds a sensitive key")
			for _, cm := range []string{"falcon-clusterguard-config", "falcon-sensor-config"} {
				out, err := utils.Run(exec.Command("kubectl", "get", "configmap", cm, "-n", fcgConfig.namespace, "-o", "jsonpath={.data}"))
				ExpectWithOffset(1, err).NotTo(HaveOccurred())
				for _, key := range sensitiveKeys {
					ExpectWithOffset(1, string(out)).NotTo(ContainSubstring(key), "ConfigMap %s holds %s", cm, key)
				}
				ExpectWithOffset(1, string(out)).NotTo(ContainSubstring(inlineToken), "ConfigMap %s holds the token", cm)
			}

			By("validating the token is in the operator-owned Secret the node sensor loads")
			out, err := utils.Run(exec.Command("kubectl", "get", "secret", "falcon-sensor-config-secret", "-n", fcgConfig.namespace,
				"-o", "jsonpath={.data.FALCONCTL_OPT_PROVISIONING_TOKEN}"))
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			ExpectWithOffset(1, strings.TrimSpace(string(out))).NotTo(BeEmpty())

			out, err = utils.Run(exec.Command("kubectl", "get", "daemonset", "falcon-sensor", "-n", fcgConfig.namespace,
				"-o", "jsonpath={.spec.template.spec.containers[0].envFrom[*].secretRef.name}"))
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			ExpectWithOffset(1, string(out)).To(ContainSubstring("falcon-sensor-config-secret"))

			By("validating a deprecation warning names the field but not the value")
			EventuallyWithOffset(1, func() (string, error) {
				out, err := utils.Run(exec.Command("kubectl", "get", "events", "-A",
					"--field-selector", "reason=DeprecatedInlineValue,regarding.name="+fcgConfig.metadataName, "-o", "jsonpath={.items[*].note}"))
				return string(out), err
			}, defaultTimeout, defaultPollPeriod).Should(And(
				ContainSubstring("spec.falcon.provisioning_token"),
				ContainSubstring("will be deprecated"),
				Not(ContainSubstring(inlineToken)),
			))

			By("restoring the sample FalconClusterGuard, which reads its credentials from falconSecret only")
			var sample falconv1alpha1.FalconClusterGuard
			ExpectWithOffset(1, loadManifest(manifest, &sample)).To(Succeed())
			ExpectWithOffset(1, applyManifest(&sample, fcgConfig.namespace)).To(Succeed())
			fcgConfig.validateCrStatus()
		})
	})

	Context("Falcon Cluster Guard ClusterName", Label("FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconclusterguard.yaml"
		It("should manage falcon-kac-meta configMap changes successfully", func() {
			By("loading and modifying the FalconClusterGuard manifest with a custom clusterName")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			clusterName := "test-cluster"
			fcg.Spec.ClusterName = &clusterName

			By("applying the modified manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating the cluster name in the falcon-kac-meta configMap has updated")
			EventuallyWithOffset(1, func() error {
				cmd := exec.Command("kubectl", "get", "configmap", "falcon-kac-meta",
					"-n", fcgConfig.namespace, "-o", "jsonpath='{.data.ClusterName}'")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "test-cluster") {
					return fmt.Errorf("falcon-kac-meta configMap not updated: %s", output)
				}
				return nil
			}, defaultTimeout, defaultPollPeriod).Should(Succeed())

			fcgConfig.validateRunningStatus(shouldBeRunning)
		})
	})

	Context("Falcon Cluster Guard Admission Tolerations", Label("FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconclusterguard.yaml"
		It("should deploy with admission tolerations successfully", func() {
			By("loading and modifying the FalconClusterGuard manifest")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcg.Spec.ClusterGuardControllerConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "node.kubernetes.io/memory-pressure",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the modified manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcgConfig.validateRunningStatus(shouldBeRunning)
			fcgConfig.validateCrStatus()

			By("validating the deployment has the expected admission tolerations")
			validateTolerationsInDeployment := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node.kubernetes.io/memory-pressure')].effect}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "NoSchedule") {
					return fmt.Errorf("expected toleration not found in deployment: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateTolerationsInDeployment, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should preserve system-added admission tolerations", func() {
			By("getting current tolerations")
			cmd := exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
				"-n", fcgConfig.namespace,
				"-o", "jsonpath={.spec.template.spec.tolerations}")
			currentTolerations, err := utils.Run(cmd)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("loading and modifying the FalconClusterGuard manifest with additional admission tolerations")
			var fcg falconv1alpha1.FalconClusterGuard
			err = loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcg.Spec.ClusterGuardControllerConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "node.kubernetes.io/memory-pressure",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
				{
					Key:      "custom-taint",
					Operator: corev1.TolerationOpEqual,
					Value:    "true",
					Effect:   corev1.TaintEffectNoExecute,
				},
			}

			By("applying the updated manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating both old and new admission tolerations are present")
			validateBothTolerations := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations}")
				updatedTolerations, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())

				tolerationsStr := string(updatedTolerations)
				if !strings.Contains(tolerationsStr, "node.kubernetes.io/memory-pressure") {
					return fmt.Errorf("previous toleration not preserved: %s", tolerationsStr)
				}
				if !strings.Contains(tolerationsStr, "custom-taint") {
					return fmt.Errorf("new toleration not found: %s", tolerationsStr)
				}

				if len(currentTolerations) > 0 && len(updatedTolerations) < len(currentTolerations) {
					return fmt.Errorf("tolerations count decreased unexpectedly")
				}
				return nil
			}
			EventuallyWithOffset(1, validateBothTolerations, defaultTimeout, defaultPollPeriod).Should(Succeed())

			if reconcileLoopCheck {
				By("validating no reconcile loop after admission toleration changes")
				validateNoReconcileLoop(controllerPodName, namespace, fcgConfig.kind, reconcileLoopValidationDuration, 3)
			}
		})

		It("should replace admission toleration when Key+Effect match but Value/Operator differ", func() {
			By("loading and modifying the FalconClusterGuard manifest with initial admission toleration")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcg.Spec.ClusterGuardControllerConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "environment",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the manifest with initial admission toleration")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating initial toleration with Exists operator")
			validateInitialToleration := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Exists") {
					return fmt.Errorf("expected Exists operator not found: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateInitialToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("updating admission toleration with same Key+Effect but different Operator and Value")
			err = loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcg.Spec.ClusterGuardControllerConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "environment",
					Operator: corev1.TolerationOpEqual,
					Value:    "production",
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}

			By("applying the updated manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating admission toleration was replaced with new Value and Operator")
			validateReplacedToleration := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Equal") {
					return fmt.Errorf("expected Equal operator not found: %s", output)
				}

				cmd = exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')].value}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "production") {
					return fmt.Errorf("expected value 'production' not found: %s", output)
				}

				cmd = exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='environment')]}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				matches := strings.Count(string(output), `"key":"environment"`)
				if matches > 1 {
					return fmt.Errorf("found %d tolerations with key 'environment', expected 1: %s", matches, output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateReplacedToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should allow multiple admission tolerations with same Key but different Effect", func() {
			By("loading and modifying the FalconClusterGuard manifest with multiple admission tolerations")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcg.Spec.ClusterGuardControllerConfig.Tolerations = []corev1.Toleration{
				{
					Key:      "node-type",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
				{
					Key:      "node-type",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoExecute,
				},
			}

			By("applying the manifest with multiple admission tolerations")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating both admission tolerations with same Key but different Effect exist")
			validateBothEffects := func() error {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node-type')]}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())

				outputStr := string(output)
				if !strings.Contains(outputStr, "NoSchedule") {
					return fmt.Errorf("NoSchedule effect not found for key 'node-type': %s", outputStr)
				}
				if !strings.Contains(outputStr, "NoExecute") {
					return fmt.Errorf("NoExecute effect not found for key 'node-type': %s", outputStr)
				}

				effectCount := strings.Count(outputStr, `"effect":`)
				if effectCount != 2 {
					return fmt.Errorf("expected 2 tolerations with key 'node-type', found %d: %s", effectCount, outputStr)
				}
				return nil
			}
			EventuallyWithOffset(1, validateBothEffects, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})
	})

	Context("Falcon Cluster Guard Node Sensor Tolerations", Label("FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconclusterguard.yaml"
		It("should deploy with node sensor tolerations successfully", func() {
			By("loading and modifying the FalconClusterGuard manifest")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			tolerations := []corev1.Toleration{
				{
					Key:               "node.kubernetes.io/not-ready",
					Operator:          corev1.TolerationOpExists,
					Effect:            corev1.TaintEffectNoExecute,
					TolerationSeconds: func(i int64) *int64 { return &i }(300),
				},
			}
			fcg.Spec.NodeSensor.Tolerations = &tolerations

			By("applying the modified manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			fcgConfig.validateRunningStatus(shouldBeRunning)
			fcgConfig.validateCrStatus()

			By("validating the daemonset has the expected node sensor tolerations")
			validateTolerationsInDaemonSet := func() error {
				cmd := exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node.kubernetes.io/not-ready')].effect}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "NoExecute") {
					return fmt.Errorf("expected toleration not found in daemonset: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateTolerationsInDaemonSet, defaultTimeout, defaultPollPeriod).Should(Succeed())

			if reconcileLoopCheck {
				By("validating no reconcile loop after adding node sensor tolerations")
				validateNoReconcileLoop(controllerPodName, namespace, fcgConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})

		It("should replace node sensor toleration when Key+Effect match but Value/Operator differ", func() {
			By("loading and modifying the FalconClusterGuard manifest with initial node sensor toleration")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			initialTolerations := []corev1.Toleration{
				{
					Key:      "app",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}
			fcg.Spec.NodeSensor.Tolerations = &initialTolerations

			By("applying the manifest with initial node sensor toleration")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating initial node sensor toleration with Exists operator")
			validateInitialToleration := func() error {
				cmd := exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Exists") {
					return fmt.Errorf("expected Exists operator not found: %s", output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateInitialToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("updating node sensor toleration with same Key+Effect but different Operator and Value")
			err = loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			updatedTolerations := []corev1.Toleration{
				{
					Key:      "app",
					Operator: corev1.TolerationOpEqual,
					Value:    "falcon",
					Effect:   corev1.TaintEffectNoSchedule,
				},
			}
			fcg.Spec.NodeSensor.Tolerations = &updatedTolerations

			By("applying the updated manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating node sensor toleration was replaced with new Value and Operator")
			validateReplacedToleration := func() error {
				cmd := exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')].operator}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "Equal") {
					return fmt.Errorf("expected Equal operator not found: %s", output)
				}

				cmd = exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')].value}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				if !strings.Contains(string(output), "falcon") {
					return fmt.Errorf("expected value 'falcon' not found: %s", output)
				}

				cmd = exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='app')]}")
				output, err = utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())
				matches := strings.Count(string(output), `"key":"app"`)
				if matches > 1 {
					return fmt.Errorf("found %d tolerations with key 'app', expected 1: %s", matches, output)
				}
				return nil
			}
			EventuallyWithOffset(1, validateReplacedToleration, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})

		It("should allow multiple node sensor tolerations with same Key but different Effect", func() {
			By("loading and modifying the FalconClusterGuard manifest with multiple node sensor tolerations")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			tolerations := []corev1.Toleration{
				{
					Key:      "node-type",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoSchedule,
				},
				{
					Key:      "node-type",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoExecute,
				},
			}
			fcg.Spec.NodeSensor.Tolerations = &tolerations

			By("applying the manifest with multiple node sensor tolerations")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("validating both node sensor tolerations with same Key but different Effect exist")
			validateBothEffects := func() error {
				cmd := exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.spec.tolerations[?(@.key=='node-type')]}")
				output, err := utils.Run(cmd)
				ExpectWithOffset(2, err).NotTo(HaveOccurred())

				outputStr := string(output)
				if !strings.Contains(outputStr, "NoSchedule") {
					return fmt.Errorf("NoSchedule effect not found for key 'node-type': %s", outputStr)
				}
				if !strings.Contains(outputStr, "NoExecute") {
					return fmt.Errorf("NoExecute effect not found for key 'node-type': %s", outputStr)
				}

				effectCount := strings.Count(outputStr, `"effect":`)
				if effectCount != 2 {
					return fmt.Errorf("expected 2 tolerations with key 'node-type', found %d: %s", effectCount, outputStr)
				}
				return nil
			}
			EventuallyWithOffset(1, validateBothEffects, defaultTimeout, defaultPollPeriod).Should(Succeed())
		})
	})

	Context("Falcon Cluster Guard DaemonSet Rerollout", Label("FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconclusterguard.yaml"

		// dsGeneration fetches the current generation of the node sensor DaemonSet.
		dsGeneration := func() (string, error) {
			cmd := exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
				"-n", fcgConfig.namespace,
				"-o", "jsonpath={.metadata.generation}")
			out, err := utils.Run(cmd)
			return strings.TrimSpace(string(out)), err
		}

		// Rolling the sensor pods node by node takes longer than defaultTimeout on a multi-node cluster.
		const sensorRolloutTimeout = 10 * time.Minute

		// applyFCG applies the sample FalconClusterGuard after mutate, or the unchanged sample when mutate is nil.
		applyFCG := func(mutate func(*falconv1alpha1.FalconClusterGuard)) {
			var fcg falconv1alpha1.FalconClusterGuard
			ExpectWithOffset(1, loadManifest(manifest, &fcg)).To(Succeed())
			if mutate != nil {
				mutate(&fcg)
			}
			ExpectWithOffset(1, applyManifest(&fcg, fcgConfig.namespace)).To(Succeed())
		}

		// waitForFCGReconciled waits until the Success condition is True for the current FalconClusterGuard
		// generation. The node sensor only reports ready once the DaemonSet rollout is complete, so this also waits for
		// the rollout of any change in that generation.
		waitForFCGReconciled := func() {
			EventuallyWithOffset(1, func(g Gomega) {
				out, err := utils.Run(exec.Command("kubectl", "get", "falconclusterguard", fcgConfig.metadataName, "-o",
					`jsonpath={.metadata.generation} {.status.conditions[?(@.type=="Success")].observedGeneration} {.status.conditions[?(@.type=="Success")].status}`))
				g.Expect(err).NotTo(HaveOccurred())
				fields := strings.Fields(string(out))
				g.Expect(fields).To(HaveLen(3), "unexpected FalconClusterGuard status: %s", out)
				g.Expect(fields[1]).To(Equal(fields[0]), "Success condition is from an older generation")
				g.Expect(fields[2]).To(Equal("True"))
			}, sensorRolloutTimeout, defaultPollPeriod).Should(Succeed())
		}

		// sensorPods returns the controller-revision-hash of each node sensor pod, keyed by pod UID. It fails while a
		// pod is terminating or a scheduled node has no pod, so a result always describes a settled rollout.
		sensorPods := func() (map[string]string, error) {
			out, err := utils.Run(exec.Command("kubectl", "get", "daemonset", "falcon-sensor", "-n", fcgConfig.namespace,
				"-o", "jsonpath={.status.desiredNumberScheduled}"))
			if err != nil {
				return nil, err
			}
			desired := strings.TrimSpace(string(out))

			out, err = utils.Run(exec.Command("kubectl", "get", "pods", "-n", fcgConfig.namespace, "-l", "app=falcon-sensor",
				"-o", `jsonpath={range .items[*]}{.metadata.uid} {.metadata.labels['controller-revision-hash']} {.metadata.deletionTimestamp}{"\n"}{end}`))
			if err != nil {
				return nil, err
			}
			pods := map[string]string{}
			for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
				fields := strings.Fields(line)
				if len(fields) == 0 {
					continue
				}
				if len(fields) != 2 {
					return nil, fmt.Errorf("node sensor pod %s is terminating", fields[0])
				}
				pods[fields[0]] = fields[1]
			}
			if fmt.Sprint(len(pods)) != desired {
				return nil, fmt.Errorf("found %d node sensor pods, want %s", len(pods), desired)
			}
			return pods, nil
		}

		settledSensorPods := func() map[string]string {
			var pods map[string]string
			EventuallyWithOffset(1, func() (err error) {
				pods, err = sensorPods()
				return err
			}, sensorRolloutTimeout, defaultPollPeriod).Should(Succeed())
			return pods
		}

		type rerollCase struct {
			mutate func(*falconv1alpha1.FalconClusterGuard)
			// jsonPath and want confirm that the change reached the DaemonSet. An empty jsonPath skips the check.
			jsonPath string
			want     string
			reroll   bool
		}

		DescribeTable("should roll the node sensor pods only when the pod template changes",
			func(c rerollCase) {
				By("applying the sample FalconClusterGuard")
				applyFCG(nil)
				waitForFCGReconciled()
				before := settledSensorPods()

				By("changing the FalconClusterGuard field")
				applyFCG(c.mutate)
				waitForFCGReconciled()
				if c.jsonPath != "" {
					out, err := utils.Run(exec.Command("kubectl", "get", "daemonset", "falcon-sensor",
						"-n", fcgConfig.namespace, "-o", "jsonpath="+c.jsonPath))
					Expect(err).NotTo(HaveOccurred())
					Expect(strings.TrimSpace(string(out))).To(Equal(c.want))
				}

				if c.reroll {
					By("verifying every node sensor pod was replaced with the new revision")
					Eventually(func(g Gomega) {
						after, err := sensorPods()
						g.Expect(err).NotTo(HaveOccurred())
						for uid, hash := range after {
							g.Expect(before).NotTo(HaveKey(uid), "node sensor pod %s was not replaced", uid)
							g.Expect(slices.Collect(maps.Values(before))).NotTo(ContainElement(hash),
								"node sensor pod %s still runs the old revision", uid)
						}
					}, sensorRolloutTimeout, defaultPollPeriod).Should(Succeed())
				} else {
					By("verifying the node sensor pods were not replaced")
					Consistently(sensorPods, reconcileLoopValidationDuration, defaultPollPeriod).Should(Equal(before))
				}

				if reconcileLoopCheck {
					By("validating no reconcile loop after the change")
					validateNoReconcileLoop(controllerPodName, namespace, fcgConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
				}

				By("restoring the sample FalconClusterGuard")
				applyFCG(nil)
				waitForFCGReconciled()
				settledSensorPods()
			},
			Entry("falcon.trace (sensor ConfigMap)", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) { fcg.Spec.Falcon.Trace = "debug" },
				reroll: true,
			}),
			Entry("nodeSensor.terminationGracePeriod", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) {
					grace := int64(90)
					fcg.Spec.NodeSensor.TerminationGracePeriod = &grace
				},
				jsonPath: "{.spec.template.spec.terminationGracePeriodSeconds}",
				want:     "90",
				reroll:   true,
			}),
			// The restore leaves this toleration on the DaemonSet, because tolerations missing from the spec are kept.
			Entry("nodeSensor.tolerations", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) {
					fcg.Spec.NodeSensor.Tolerations = &[]corev1.Toleration{
						{Key: "e2e.crowdstrike.com/reroll", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule},
					}
				},
				jsonPath: `{.spec.template.spec.tolerations[?(@.key=="e2e.crowdstrike.com/reroll")].effect}`,
				want:     "NoSchedule",
				reroll:   true,
			}),
			// Matches every node the DaemonSet already schedules to. The restore leaves this affinity on the DaemonSet,
			// because an empty nodeAffinity is not applied.
			Entry("nodeSensor.nodeAffinity", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) {
					fcg.Spec.NodeSensor.NodeAffinity = corev1.NodeAffinity{
						RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
							NodeSelectorTerms: []corev1.NodeSelectorTerm{{
								MatchExpressions: []corev1.NodeSelectorRequirement{
									{Key: "kubernetes.io/os", Operator: corev1.NodeSelectorOpIn, Values: []string{"linux"}},
								},
							}},
						},
					}
				},
				jsonPath: "{.spec.template.spec.affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms[0].matchExpressions[0].key}",
				want:     "kubernetes.io/os",
				reroll:   true,
			}),
			Entry("nodeSensor.resources", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) {
					fcg.Spec.NodeSensor.SensorResources.Requests = falconv1alpha1.FalconClusterGuardResourceList{CPU: "10m", Memory: "50Mi"}
				},
				jsonPath: "{.spec.template.spec.containers[0].resources.requests.cpu}",
				want:     "10m",
				reroll:   true,
			}),
			Entry("nodeSensor.priorityClass.deploy", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) {
					deploy := true
					fcg.Spec.NodeSensor.PriorityClass.Deploy = &deploy
				},
				jsonPath: "{.spec.template.spec.priorityClassName}",
				want:     "falcon-clusterguard-node-security-critical",
				reroll:   true,
			}),
			Entry("nodeSensor.dnsConfig", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) {
					ndots := "2"
					fcg.Spec.NodeSensor.DNSConfig = &corev1.PodDNSConfig{Options: []corev1.PodDNSConfigOption{{Name: "ndots", Value: &ndots}}}
				},
				jsonPath: "{.spec.template.spec.dnsConfig.options[0].value}",
				want:     "2",
				reroll:   true,
			}),
			// Pending until reconcileDaemonSet compares ImagePullPolicy. A failure here would skip the rest of the
			// Ordered suite.
			PEntry("imagePullPolicy", rerollCase{
				mutate:   func(fcg *falconv1alpha1.FalconClusterGuard) { fcg.Spec.ImagePullPolicy = corev1.PullAlways },
				jsonPath: "{.spec.template.spec.containers[0].imagePullPolicy}",
				want:     "Always",
				reroll:   true,
			}),
			Entry("nodeSensor.serviceAccount.annotations (not in the pod template)", rerollCase{
				mutate: func(fcg *falconv1alpha1.FalconClusterGuard) {
					fcg.Spec.NodeSensor.ServiceAccount.Annotations = map[string]string{"e2e.crowdstrike.com/reroll": "true"}
				},
				reroll: false,
			}),
		)

		It("should roll the controller Deployment when the webhook TLS secret is regenerated", func() {
			// The webhook TLS secret is mounted only by the controller Deployment, so the node sensor DaemonSet
			// doesn't roll.
			controllerConfigVersion := func() (string, error) {
				cmd := exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace,
					"-o", "jsonpath={.spec.template.metadata.annotations['falcon\\.config\\.version']}")
				out, err := utils.Run(cmd)
				return strings.TrimSpace(string(out)), err
			}

			By("deploying a FalconClusterGuard with admission control enabled")
			// The rollout comes from the caBundle change on the ValidatingWebhookConfiguration, which exists only
			// with admission control enabled.
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			admissionControlEnabled := true
			fcg.Spec.ClusterGuardControllerConfig.AdmissionControlEnabled = &admissionControlEnabled
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			// Enabling admission control changes the ConfigMap, which rolls the controller in the pass that creates
			// the ValidatingWebhookConfiguration. Wait for both before recording the version.
			EventuallyWithOffset(1, func() error {
				_, err := utils.Run(exec.Command("kubectl", "get", "validatingwebhookconfiguration",
					"validating.falcon-kac.crowdstrike.com"))
				return err
			}, defaultTimeout, defaultPollPeriod).Should(Succeed())
			fcgConfig.validateCrStatus()

			By("recording the controller Deployment falcon.config.version annotation")
			versionBefore, err := controllerConfigVersion()
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("deleting the webhook TLS secret to force certificate regeneration")
			cmd := exec.Command("kubectl", "delete", "secret", "falcon-cg-controller-tls",
				"-n", fcgConfig.namespace, "--ignore-not-found")
			_, err = utils.Run(cmd)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("waiting for the operator to recreate the TLS secret")
			EventuallyWithOffset(1, func() error {
				cmd := exec.Command("kubectl", "get", "secret", "falcon-cg-controller-tls",
					"-n", fcgConfig.namespace)
				_, err := utils.Run(cmd)
				return err
			}, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("waiting for the controller Deployment falcon.config.version annotation to change")
			EventuallyWithOffset(1, controllerConfigVersion, defaultTimeout, defaultPollPeriod).
				ShouldNot(Equal(versionBefore))

			fcgConfig.validateCrStatus()

			if reconcileLoopCheck {
				By("validating no reconcile loop after TLS rotation")
				validateNoReconcileLoop(controllerPodName, namespace, fcgConfig.kind, reconcileLoopValidationDuration, reconcileLoopThreshold)
			}
		})

		It("should retry a denied controller rollout after a ConfigMap change", func() {
			// Arming install guard needs uninstall protection in the Falcon console, so a ValidatingAdmissionPolicy
			// stands in for it. Like install guard, it denies the pod template change and allows the ConfigMap write.
			out, err := utils.Run(exec.Command("kubectl", "get", "--raw", "/apis/admissionregistration.k8s.io/v1"))
			Expect(err).NotTo(HaveOccurred())
			if !strings.Contains(string(out), `"validatingadmissionpolicies"`) {
				Skip("ValidatingAdmissionPolicy v1 is not available on this cluster")
			}

			const policyName = "e2e-deny-fcg-config-rollout"
			// After the policy is removed, the retry waits out the operator's failure backoff, which is capped at 5 minutes.
			const deniedRolloutTimeout = 6 * time.Minute
			controllerChecksum := func() (string, error) {
				out, err := utils.Run(exec.Command("kubectl", "get", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace, "-o", "jsonpath={.spec.template.metadata.annotations['checksum/config']}"))
				return strings.TrimSpace(string(out)), err
			}
			controllerPods := func() (string, error) {
				out, err := utils.Run(exec.Command("kubectl", "get", "pods", "-n", fcgConfig.namespace,
					"-l", "app=falcon-clusterguard", "-o", "jsonpath={.items[*].metadata.uid}"))
				return strings.TrimSpace(string(out)), err
			}
			deploymentReady := func() (string, error) {
				out, err := utils.Run(exec.Command("kubectl", "get", "falconclusterguard", fcgConfig.metadataName, "-o",
					`jsonpath={.status.conditions[?(@.type=="DeploymentReady")].status} {.status.conditions[?(@.type=="DeploymentReady")].reason}`))
				return strings.TrimSpace(string(out)), err
			}

			By("applying the sample FalconClusterGuard")
			applyFCG(nil)
			waitForFCGReconciled()
			checksumBefore, err := controllerChecksum()
			Expect(err).NotTo(HaveOccurred())
			Expect(checksumBefore).NotTo(BeEmpty())
			podsBefore, err := controllerPods()
			Expect(err).NotTo(HaveOccurred())
			Expect(podsBefore).NotTo(BeEmpty())

			By("denying controller Deployment updates that change checksum/config")
			policy := fmt.Sprintf(`apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata:
  name: %[1]s
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
    - apiGroups: ["apps"]
      apiVersions: ["v1"]
      operations: ["UPDATE"]
      resources: ["deployments"]
  matchConditions:
  - name: controller-deployment
    expression: "object.metadata.namespace == '%[2]s' && object.metadata.name == 'falcon-clusterguard-controller'"
  validations:
  - expression: >-
      !has(oldObject.spec.template.metadata.annotations) ||
      !('checksum/config' in oldObject.spec.template.metadata.annotations) ||
      (has(object.spec.template.metadata.annotations) &&
      'checksum/config' in object.spec.template.metadata.annotations &&
      object.spec.template.metadata.annotations['checksum/config'] == oldObject.spec.template.metadata.annotations['checksum/config'])
    message: denied by %[1]s
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata:
  name: %[1]s
spec:
  policyName: %[1]s
  validationActions: ["Deny"]
`, policyName, fcgConfig.namespace)
			cmd := exec.Command("kubectl", "apply", "-f", "-")
			cmd.Stdin = strings.NewReader(policy)
			_, err = utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred())
			removePolicy := func() {
				_, _ = utils.Run(exec.Command("kubectl", "delete", "validatingadmissionpolicybinding", policyName, "--ignore-not-found"))
				_, _ = utils.Run(exec.Command("kubectl", "delete", "validatingadmissionpolicy", policyName, "--ignore-not-found"))
			}
			DeferCleanup(removePolicy)

			// The API server enforces a new policy only after it has loaded it.
			Eventually(func() error {
				_, err := utils.Run(exec.Command("kubectl", "patch", "deployment", "falcon-clusterguard-controller",
					"-n", fcgConfig.namespace, "--dry-run=server", "--type=merge",
					"-p", `{"spec":{"template":{"metadata":{"annotations":{"checksum/config":"e2e-probe"}}}}}`))
				if err == nil || !strings.Contains(err.Error(), "denied by "+policyName) {
					return fmt.Errorf("%s is not enforced yet: %v", policyName, err)
				}
				return nil
			}, defaultTimeout, defaultPollPeriod).Should(Succeed())

			By("changing a value that is only in the controller ConfigMap")
			applyFCG(func(fcg *falconv1alpha1.FalconClusterGuard) {
				tlsVersion := "TLS1.3"
				fcg.Spec.ClusterGuardControllerConfig.TLSVersionMinimum = &tlsVersion
			})
			Eventually(func() (string, error) {
				out, err := utils.Run(exec.Command("kubectl", "get", "configmap", "falcon-clusterguard-config",
					"-n", fcgConfig.namespace, "-o", "jsonpath={.data.__CS_TLS_PROTOCOL_MIN}"))
				return strings.TrimSpace(string(out)), err
			}, defaultTimeout, defaultPollPeriod).Should(Equal("TLS1.3"))

			By("verifying the controller rollout is denied")
			Eventually(deploymentReady, defaultTimeout, defaultPollPeriod).Should(Equal("False UpdateFailed"))
			Consistently(controllerChecksum, reconcileLoopValidationDuration, defaultPollPeriod).Should(Equal(checksumBefore))

			By("removing the policy and waiting for the operator to retry the rollout")
			removePolicy()
			Eventually(controllerChecksum, deniedRolloutTimeout, defaultPollPeriod).ShouldNot(Equal(checksumBefore))
			Eventually(deploymentReady, defaultTimeout, defaultPollPeriod).Should(Equal("True UpdateSucceeded"))
			Eventually(controllerPods, defaultTimeout, defaultPollPeriod).ShouldNot(ContainSubstring(podsBefore))

			By("restoring the sample FalconClusterGuard")
			applyFCG(nil)
			waitForFCGReconciled()
		})

		It("should not reroll pods when spec is unchanged (idempotency)", func() {
			By("ensuring a baseline FalconClusterGuard is deployed")
			var fcg falconv1alpha1.FalconClusterGuard
			err := loadManifest(manifest, &fcg)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			fcgConfig.validateCrStatus()

			By("recording the current DaemonSet generation")
			genBefore, err := dsGeneration()
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("re-applying the identical manifest")
			err = applyManifest(&fcg, fcgConfig.namespace)
			ExpectWithOffset(1, err).NotTo(HaveOccurred())

			By("verifying the DaemonSet generation did not change")
			Consistently(func() (string, error) {
				return dsGeneration()
			}, reconcileLoopValidationDuration, defaultPollPeriod).Should(Equal(genBefore))
		})
	})

	Context("Falcon Cluster Guard Cleanup", Label("FalconClusterGuard"), func() {
		manifest := "./config/samples/falcon_v1alpha1_falconclusterguard.yaml"
		It("should cleanup successfully", func() {
			fcgConfig.manageCrdInstance(crDelete, manifest)
			fcgConfig.validateRunningStatus(shouldBeTerminated)
			// loadManifest created the falconSecret the FalconClusterGuard samples read, when credentials were set.
			_, err := utils.Run(exec.Command("kubectl", "delete", "ns", falconSecretNamespace, "--ignore-not-found=true"))
			ExpectWithOffset(1, err).NotTo(HaveOccurred())
			fcgConfig.waitForNamespaceDeletion()
			secretConfig.waitForNamespaceDeletion()
		})
	})

})
