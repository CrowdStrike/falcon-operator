package falcon

import (
	"context"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

var _ = Describe("FalconDeployment Cluster Guard samples", func() {
	ctx := context.Background()

	loadSample := func(path string) *unstructured.Unstructured {
		data, err := os.ReadFile(path)
		Expect(err).NotTo(HaveOccurred())
		obj := &unstructured.Unstructured{}
		Expect(yaml.Unmarshal(data, &obj.Object)).To(Succeed())
		return obj
	}

	samples, err := filepath.Glob(filepath.Join("..", "..", "..", "config", "samples", "falcon_v1alpha1_falcondeployment-cluster-guard*.yaml"))
	if err != nil || len(samples) == 0 {
		Fail("no FalconDeployment Cluster Guard samples found")
	}

	for _, path := range samples {
		It("accepts "+filepath.Base(path)+" under strict validation and keeps no credentials in it", func() {
			sample := loadSample(path)
			Expect(k8sClient.Create(ctx, sample, client.FieldValidation("Strict"))).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, sample))).To(Succeed()) })

			secret, found, _ := unstructured.NestedBool(sample.Object, "spec", "falconSecret", "enabled")
			Expect(found && secret).To(BeTrue(), "samples read their credentials from falconSecret")
			_, hasID, _ := unstructured.NestedString(sample.Object, "spec", "falcon_api", "client_id")
			Expect(hasID).To(BeFalse())
		})

		It("rejects "+filepath.Base(path)+" once its falconSecret is removed", func() {
			sample := loadSample(path)
			unstructured.RemoveNestedField(sample.Object, "spec", "falconSecret")
			err := k8sClient.Create(ctx, sample)
			if err == nil {
				Expect(k8sClient.Delete(ctx, sample)).To(Succeed())
			}
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "the sample needs falconSecret, got %v", err)
		})
	}
})
