package decode

import (
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Mapper maps every EagleEye kind to its resource without asking the API server, so a client
// built per request (with the viewer's token) costs no discovery calls.
func Mapper() meta.RESTMapper {
	m := meta.NewDefaultRESTMapper(nil)
	for _, k := range v1alpha1.Kinds {
		singular := strings.ToLower(k)
		plural := singular + "s"
		if strings.HasSuffix(singular, "y") {
			plural = strings.TrimSuffix(singular, "y") + "ies"
		}
		gvk := v1alpha1.GroupVersion.WithKind(k)
		m.AddSpecific(gvk, v1alpha1.GroupVersion.WithResource(plural), v1alpha1.GroupVersion.WithResource(singular), meta.RESTScopeNamespace)
		gvk.Kind += "List"
		m.AddSpecific(gvk, v1alpha1.GroupVersion.WithResource(plural), v1alpha1.GroupVersion.WithResource(singular), meta.RESTScopeNamespace)
	}
	// OpenShift projects: the namespaces a viewer may see, when they cannot list cluster-wide.
	project := schema.GroupVersion{Group: "project.openshift.io", Version: "v1"}
	for _, k := range []string{"Project", "ProjectList"} {
		m.AddSpecific(project.WithKind(k), project.WithResource("projects"), project.WithResource("project"), meta.RESTScopeRoot)
	}
	return m
}
