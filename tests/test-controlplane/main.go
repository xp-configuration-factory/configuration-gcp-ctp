// Package main generates the composition tests of the ControlPlane. Each case renders apis/ctp/composition.yaml for one
// XR and asserts what it composes.
//
// The expectations are plain maps, not the typed models: one names only the fields it is about, and an expression key
// such as "(sort(keys(@)))" is no field of any model.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"

	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
	metav1alpha1 "dev.upbound.io/models/io/upbound/dev/meta/v1alpha1"
)

const (
	compositionPath = "apis/ctp/composition.yaml"
	xrdPath         = "apis/ctp/definition.yaml"
)

func main() {
	cases := slices.Concat(
		basicCases(),
		backupCases(),
		licenseCases(),
		addonCases(),
		k8gbCases(),
		argoCDCases(),
		fullCases(),
	)
	tests := make([]metav1alpha1.CompositionTest, 0, len(cases))
	for _, c := range cases {
		tests = append(tests, c.build())
	}
	// The test runner expects an "items" array, one entry per test.
	out, err := yaml.Marshal(map[string]any{"items": tests})
	if err != nil {
		fmt.Fprintf(os.Stderr, "encoding YAML: %v\n", err)
		os.Exit(1)
	}
	fmt.Print(string(out))
}

// testCase is one CompositionTest.
type testCase struct {
	name string
	xr   obj
	// extra answers the function's request for all ControlPlanes, as Crossplane would.
	extra    list
	observed list
	expected list
}

func (c testCase) build() metav1alpha1.CompositionTest {
	spec := &metav1alpha1.CompositionTestSpec{
		CompositionPath: ptr.To(compositionPath),
		XrdPath:         ptr.To(xrdPath),
		Validate:        ptr.To(true),
		TimeoutSeconds:  ptr.To(60),
		Xr:              ptr.To(convert[metav1alpha1.CompositionTestSpecXr](c.xr)),
		AssertResources: ptr.To(convert[[]metav1alpha1.CompositionTestSpecAssertResourcesItem](c.expected)),
	}
	if c.extra != nil {
		spec.ExtraResources = ptr.To(convert[[]metav1alpha1.CompositionTestSpecExtraResourcesItem](c.extra))
	}
	if c.observed != nil {
		spec.ObservedResources = ptr.To(convert[[]metav1alpha1.CompositionTestSpecObservedResourcesItem](c.observed))
	}
	return metav1alpha1.CompositionTest{
		APIVersion: ptr.To(metav1alpha1.CompositionTestAPIVersionmetaDevUpboundIoV1Alpha1),
		Kind:       ptr.To(metav1alpha1.CompositionTestKindCompositionTest),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To(c.name)},
		Spec:       spec,
	}
}

func convert[T any](in any) T {
	var out T
	bs, err := json.Marshal(in)
	if err == nil {
		err = json.Unmarshal(bs, &out)
	}
	if err != nil {
		panic(fmt.Sprintf("converting %T: %v", in, err))
	}
	return out
}
