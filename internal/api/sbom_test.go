package api

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
)

// An SBOM named after the app (a TPA subject, not the image digest) opens from the digest of an
// image an environment runs.
func TestSBOMByRunningImage(t *testing.T) {
	const digest = "sha256:784d887c6f52"
	s := &v1alpha1.SBOM{ObjectMeta: metav1.ObjectMeta{Name: "app-01a2", Namespace: "build-t"},
		Spec: v1alpha1.SBOMSpec{App: "app", Subject: "urn:uuid:01a2"}}
	s.Status.Packages = []string{"pkg:maven/org.apache.commons/commons-text@1.9"}
	d := &v1alpha1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "app-prod", Namespace: "build-t"}}
	d.Spec.App, d.Spec.Environment = "app", "prod"
	d.Status.Image = &v1alpha1.Image{Name: "app", Digest: digest, SBOM: "app-01a2"}
	c := fake.NewClientBuilder().WithScheme(decode.Scheme).WithObjects(s, d).Build()

	v, err := DashboardSBOM(context.Background(), c, digest)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "app-01a2" || len(v.Packages) != 1 || v.Packages[0].Version != "1.9" {
		t.Errorf("view = %+v", v)
	}
	if _, err := DashboardSBOM(context.Background(), c, "sha256:other"); err == nil {
		t.Error("an image nobody runs has no SBOM")
	}
}
