package decode

import (
	"strings"
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func TestObjects(t *testing.T) {
	objs, err := Objects([]byte(`# comment
---
apiVersion: eagleeye.io/v1alpha1
kind: Gate
metadata: {name: g}
spec: {engine: ao, ref: {node: await_build}, kind: check}
status: {state: Waiting}
---
apiVersion: eagleeye.io/v1alpha1
kind: Build
metadata: {name: b}
spec: {change: c}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 {
		t.Fatalf("got %d objects", len(objs))
	}
	if g := objs[0].(*v1alpha1.Gate); g.Status.State != v1alpha1.Waiting || g.Spec.Ref["node"] != "await_build" || g.Spec.Engine != "ao" {
		t.Errorf("gate = %+v", g)
	}
}

func TestObjectsStrict(t *testing.T) {
	for doc, want := range map[string]string{
		"apiVersion: eagleeye.io/v1alpha1\nkind: Gate\nmetadata: {name: g}\nspec: {nod: x}\n": "unknown field",
		"apiVersion: eagleeye.io/v1alpha1\nkind: Nope\nmetadata: {name: g}\n":                 "no kind",
	} {
		if _, err := Objects([]byte(doc)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}
