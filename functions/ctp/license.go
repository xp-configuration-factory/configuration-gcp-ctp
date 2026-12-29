package main

import (
	"fmt"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
)

// license installs the license of UXP. The Secret is copied from the management
// cluster, and only its key license.json.
type license struct{ noValidate }

func (license) Build(in *input) (built, error) {
	if in.license == nil {
		return built{}, nil
	}
	if in.installedLicense == nil {
		return built{messages: []string{fmt.Sprintf("uxp-license-secret and uxp-license: composed once ControlPlane %s "+
			"no longer claims the license Secret", in.licenseHolder)}}, nil
	}
	secret := object(in, map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": in.installedLicense.name, "namespace": uxpNamespace},
		"type":       "Opaque",
		"data":       map[string]any{},
	})
	const key = `data["license.json"]`
	secret.Spec.References = &[]kubernetesv1alpha1.ObjectSpecReferencesItem{{
		PatchesFrom: &kubernetesv1alpha1.ObjectSpecReferencesItemPatchesFrom{
			APIVersion: ptr.To("v1"),
			Kind:       ptr.To("Secret"),
			Name:       ptr.To(in.installedLicense.name),
			Namespace:  ptr.To(in.installedLicense.namespace),
			FieldPath:  ptr.To(key),
		},
		ToFieldPath: ptr.To(key),
	}}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyLicenseSecret: secret,
		keyLicense: object(in, map[string]any{
			"apiVersion": "licensing.upbound.io/v1alpha1",
			"kind":       "License",
			// UXP accepts only this name.
			"metadata": map[string]any{"name": "uxp"},
			"spec": map[string]any{
				"secretRef": map[string]any{"name": in.installedLicense.name, "namespace": uxpNamespace},
			},
		}),
	})
	return built{resources: resources}, err
}

// licenseReady is what a gate waits for that the license opens.
const licenseReady = "uxp-license is ready"
