package main

import (
	"strings"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/resource"
)

// The composition resource names. Renaming one deletes the live resource and
// creates another.
const (
	keyNetwork resource.Name = "network"
	keyCluster resource.Name = "gke"

	keyUXPRelease         resource.Name = "uxp-release"
	keyCertManagerRelease resource.Name = "certmanager-release"

	keyEnvoyGatewayRelease resource.Name = "envoy-gateway-release"
	keyEnvoyProxy          resource.Name = "envoy-proxy-config"
	keyGatewayClass        resource.Name = "gateway-class"

	keyK8gbAddress    resource.Name = "k8gb-address"
	keyK8gbRelease    resource.Name = "k8gb-release"
	keyK8gbCoreDNSTCP resource.Name = "k8gb-coredns-tcp"
	keyK8gbCoreDNS    resource.Name = "k8gb-coredns-observe"

	keyArgoCDRelease     resource.Name = "argocd-release"
	keyArgoCDGateway     resource.Name = "argocd-gateway"
	keyArgoCDRoute       resource.Name = "argocd-httproute"
	keyArgoCDIssuer      resource.Name = "argocd-issuer"
	keyArgoCDCertificate resource.Name = "argocd-cert"
	keyArgoCDApplication resource.Name = "argocd-app"

	keyBackupBucket      resource.Name = "backup-bucket"
	keyBackupConfig      resource.Name = "backup-config"
	keyBackupRBAC        resource.Name = "backup-rbac"
	keyBackupRBACBinding resource.Name = "backup-rbac-binding"
	keyBackupSchedule    resource.Name = "backup-schedule"

	keyBackupIdentity         resource.Name = "backup-identity"
	keyBackupWorkloadIdentity resource.Name = "backup-wi-binding"
	keyBackupBucketRole       resource.Name = "backup-bucket-role"
	keyBackupServiceAccount   resource.Name = "backup-sa"
	keyBackupSourceRole       resource.Name = "backup-source-role"
	keyControllerRestart      resource.Name = "controller-restart"

	keyBackupSourceConfig resource.Name = "backup-source-config"
	keyBackupRestore      resource.Name = "backup-restore"

	keyLicenseSecret resource.Name = "uxp-license-secret"
	keyLicense       resource.Name = "uxp-license"

	keyVPARelease resource.Name = "vpa-release"

	keyKnativeOperatorRelease  resource.Name = "knative-operator-release"
	keyKnativeServingNamespace resource.Name = "knative-serving-ns"
	keyKnativeServing          resource.Name = "knative-serving-cr"

	keyRuntimeConfig resource.Name = "upbound-runtime-config"
)

const (
	platformAPI      = "gcp.platform.upbound.io/v1alpha1"
	helmAPI          = "helm.m.crossplane.io/v1beta1"
	kubernetesAPI    = "kubernetes.m.crossplane.io/v1alpha1"
	storageAPI       = "storage.gcp.m.upbound.io/v1beta1"
	cloudPlatformAPI = "cloudplatform.gcp.m.upbound.io/v1beta1"
)

// identity is what a composed resource is. Its composition resource name and
// the parameters decide it, so a Usage can name a resource that isn't composed
// yet.
type identity struct{ apiVersion, kind, name string }

// identities has the resources whose metadata.name is spec.parameters.id with
// this suffix. The XR's own name isn't part of it.
var identities = map[resource.Name]struct{ apiVersion, kind, suffix string }{
	keyNetwork: {platformAPI, "Network", ""},
	keyCluster: {platformAPI, "GKE", ""},

	keyUXPRelease:         {helmAPI, "Release", "-uxp"},
	keyCertManagerRelease: {helmAPI, "Release", "-certmanager"},

	keyEnvoyGatewayRelease: {helmAPI, "Release", "-envoy-gateway"},
	keyEnvoyProxy:          {kubernetesAPI, "Object", "-envoy-proxy-config"},
	keyGatewayClass:        {kubernetesAPI, "Object", "-gateway-class"},

	keyK8gbAddress:    {"compute.gcp.m.upbound.io/v1beta1", "Address", "-k8gb-address"},
	keyK8gbRelease:    {helmAPI, "Release", "-k8gb"},
	keyK8gbCoreDNSTCP: {kubernetesAPI, "Object", "-k8gb-coredns-tcp"},
	keyK8gbCoreDNS:    {kubernetesAPI, "Object", "-k8gb-coredns"},

	keyArgoCDRelease:     {helmAPI, "Release", "-argocd"},
	keyArgoCDGateway:     {kubernetesAPI, "Object", "-argocd-gateway"},
	keyArgoCDRoute:       {kubernetesAPI, "Object", "-argocd-httproute"},
	keyArgoCDIssuer:      {kubernetesAPI, "Object", "-argocd-issuer"},
	keyArgoCDCertificate: {kubernetesAPI, "Object", "-argocd-cert"},
	keyArgoCDApplication: {kubernetesAPI, "Object", "-argocd-app"},

	keyBackupConfig:      {kubernetesAPI, "Object", "-backup-config"},
	keyBackupRBAC:        {kubernetesAPI, "Object", "-backup-rbac"},
	keyBackupRBACBinding: {kubernetesAPI, "Object", "-backup-rbac-binding"},
	keyBackupSchedule:    {kubernetesAPI, "Object", "-backup-schedule"},

	keyBackupIdentity:         {cloudPlatformAPI, "ServiceAccount", "-backup-identity"},
	keyBackupWorkloadIdentity: {cloudPlatformAPI, "ServiceAccountIAMMember", "-backup-wi-binding"},
	keyBackupBucketRole:       {storageAPI, "BucketIAMMember", "-backup-bucket-role"},
	keyBackupServiceAccount:   {kubernetesAPI, "Object", "-backup-sa"},
	keyBackupSourceRole:       {storageAPI, "BucketIAMMember", "-backup-source-role"},
	keyControllerRestart:      {kubernetesAPI, "Object", "-controller-restart"},

	keyBackupSourceConfig: {kubernetesAPI, "Object", "-backup-source-config"},
	keyBackupRestore:      {kubernetesAPI, "Object", "-backup-restore"},

	keyLicenseSecret: {kubernetesAPI, "Object", "-uxp-license-secret"},
	keyLicense:       {kubernetesAPI, "Object", "-uxp-license"},

	keyVPARelease: {helmAPI, "Release", "-vpa"},

	keyKnativeOperatorRelease:  {helmAPI, "Release", "-knative-operator"},
	keyKnativeServingNamespace: {kubernetesAPI, "Object", "-knative-serving-ns"},
	keyKnativeServing:          {kubernetesAPI, "Object", "-knative-serving-cr"},

	keyRuntimeConfig: {kubernetesAPI, "Object", "-upbound-runtime-config"},
}

func (p *parameters) identityOf(key resource.Name) (identity, error) {
	if i, ok := identities[key]; ok {
		return identity{i.apiVersion, i.kind, p.id + i.suffix}, nil
	}
	if key == keyBackupBucket {
		return identity{storageAPI, "Bucket", p.backup.bucket}, nil
	}
	if strings.HasPrefix(string(key), "usage-") {
		return identity{"protection.crossplane.io/v1beta1", "Usage", p.id + "-" + string(key)}, nil
	}
	return identity{}, errors.Errorf("no identity is recorded for the resource %s", key)
}
