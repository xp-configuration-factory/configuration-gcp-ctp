package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
)

const (
	externalNameAnnotation = "crossplane.io/external-name"
	readyAnnotation        = "crossplane.io/ready"
)

// annotated is metadata with these annotations. toComposedResources adds the
// name and the namespace.
func annotated(annotations map[string]string) *metav1.ObjectMeta {
	if len(annotations) == 0 {
		return nil
	}
	return &metav1.ObjectMeta{Annotations: &annotations}
}

// readyOnceDeployed annotates a Release as ready once its chart is deployed.
// provider-helm can leave Ready at Unavailable after that, which the annotation is
// meant to pass over. function-auto-ready v0.7.5 doesn't read it, though: it goes
// by the condition Ready.
func readyOnceDeployed(in *input, key resource.Name) map[string]string {
	if !in.deployed[key] {
		return map[string]string{}
	}
	return map[string]string{readyAnnotation: "True"}
}

// release is a Helm release in the control plane's cluster.
func release(in *input, annotations map[string]string, forProvider *helmv1beta1.ReleaseSpecForProvider) *helmv1beta1.Release {
	return &helmv1beta1.Release{
		Metadata: annotated(annotations),
		Spec: &helmv1beta1.ReleaseSpec{
			ForProvider:       forProvider,
			ProviderConfigRef: inClusterProviderConfig[helmv1beta1.ReleaseSpecProviderConfigRef](in),
		},
	}
}

func chart(name, repository, version string) *helmv1beta1.ReleaseSpecForProviderChart {
	return &helmv1beta1.ReleaseSpecForProviderChart{Name: &name, Repository: &repository, Version: &version}
}

// object is a Kubernetes object in the control plane's cluster.
func object(in *input, manifest map[string]any) *kubernetesv1alpha1.Object {
	return &kubernetesv1alpha1.Object{
		Spec: &kubernetesv1alpha1.ObjectSpec{
			ForProvider:       &kubernetesv1alpha1.ObjectSpecForProvider{Manifest: &manifest},
			ProviderConfigRef: inClusterProviderConfig[kubernetesv1alpha1.ObjectSpecProviderConfigRef](in),
		},
	}
}

// allButDelete are the management policies of a resource whose deletion leaves
// alone what it stands for.
var allButDelete = []string{"Observe", "Create", "Update", "LateInitialize"}

// patched is an object that a Helm release installed, of which the manifest has
// only what is added. Its Object never deletes it.
func patched(in *input, manifest map[string]any) *kubernetesv1alpha1.Object {
	return objectWithPolicies(in, allButDelete, manifest)
}

// objectWithPolicies is an object that its Object doesn't fully manage.
func objectWithPolicies(in *input, policies []string, manifest map[string]any) *kubernetesv1alpha1.Object {
	o := object(in, manifest)
	o.Spec.ManagementPolicies = policyItems[kubernetesv1alpha1.ObjectSpecManagementPoliciesItem](policies)
	return o
}

// A configRef is the providerConfigRef of a model.
type configRef interface {
	~struct {
		Kind *string `json:"kind,omitempty"`
		Name *string `json:"name,omitempty"`
	}
}

// inClusterProviderConfig is the Helm or Kubernetes ProviderConfig of the
// control plane's cluster. The GKE makes both, named after the id.
func inClusterProviderConfig[T configRef](in *input) *T {
	return &T{Kind: ptr.To("ProviderConfig"), Name: ptr.To(in.id)}
}

func gcpProviderConfig[T configRef](in *input) *T {
	return &T{Kind: ptr.To("ProviderConfig"), Name: ptr.To(in.providerConfigName)}
}

// policyItems converts management policies to a model's enum type.
func policyItems[T ~string](policies []string) *[]T {
	out := make([]T, len(policies))
	for i, p := range policies {
		out[i] = T(p)
	}
	return &out
}
