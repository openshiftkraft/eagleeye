package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
)

// cluster holds the onboarding tests' templates (internal/onboard/testdata), as a user would have
// created them in eagleeye-system.
func cluster(t *testing.T) client.Client {
	t.Helper()
	tp, err := onboard.LoadTemplates(os.DirFS("../onboard/testdata"))
	if err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(decode.Scheme)
	for _, w := range tp.Workflows {
		w.Namespace = "eagleeye-system"
		b = b.WithObjects(w)
	}
	for _, f := range tp.Flows {
		f.Namespace = "eagleeye-system"
		b = b.WithObjects(f)
	}
	return b.Build()
}

func TestUserTokenRequired(t *testing.T) {
	srv := httptest.NewServer(Handler(UserToken(nil)))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/runs")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", res.StatusCode)
	}
}
