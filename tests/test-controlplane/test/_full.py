"""The control plane with every add-on on, in the states it goes through.

RESOURCES has everything that XR composes, 51 resources, each written out whole: name,
annotations and spec, with no key left unnamed (_exact.py). The cases below it render the XR
with nothing observed, with every gate open, settled, and settled with one gate closed.

The XR's name, its id and its namespace differ, and so does every parameter from its default
and from every other one. The names of the composed resources come from the id, their
namespace from the XR.

An observed resource keeps its observed name in the render, whatever the function calls it.
So a name is only proven where the resource isn't observed: in the first render, or once the
gates are open. The releases of the VPA and the Knative operator are missing in the first and
observed in the second; the cases with-vpa and with-knative prove their names.
"""

from copy import deepcopy

from test._exact import SET, exact, metadata, resource_refs

NAMESPACE = 'platform'
RESOURCE_NAME = 'crossplane.io/composition-resource-name'
EXTERNAL_NAME = 'crossplane.io/external-name'
READY = 'crossplane.io/ready'

# These reach the Network and the GKE, and nothing else.
POLICIES = ['Observe', 'Create', 'Update', 'LateInitialize']

PARAMETERS = {
    'id': 'my-ctp',
    'location': 'europe-west4',
    'project': 'platform-prod',
    'providerConfigName': 'gcp-platform',
    'version': '1.33',
    'nodes': {'count': 5, 'machineType': 'n2-standard-8'},
    'uxp': {'version': '2.3.0-up.2'},
    'backup': {'enabled': 'yes',
               'location': 'my-ctp-backups',
               'retainOnDelete': 'no',
               'schedule': '0 4 * * *',
               'installFrom': {'location': 'old-ctp-backups', 'name': 'old-ctp-042'}},
    'license': {'secretRef': {'name': 'uxp-license-my-ctp', 'namespace': 'licenses'}},
    # The bounds reach nothing.
    'providerVerticalPodAutoscaling': {'enabled': 'yes',
                                       'minCpu': '150m',
                                       'maxCpu': '3',
                                       'minMemory': '120Mi',
                                       'maxMemory': '3500Mi'},
    'knative': {'enabled': 'yes'},
    # Nor does the strategy.
    'k8gb': {'enabled': 'yes',
             'dnsZone': 'gslb.apps.example.org',
             'parentZone': 'example.org',
             'clusterGeoTag': 'eu-one',
             'strategy': 'roundRobin'},
    'argocd': {'enabled': 'yes',
               'hostname': 'argocd.example.org',
               'url': 'https://git.example.org/apps'},
    'managementPolicies': POLICIES,
}

# --- What the XR composes: {composition-resource-name: resource} ---

RESOURCES = {}

GKE = ('gcp.platform.upbound.io/v1alpha1', 'GKE', 'my-ctp')
NETWORK = ('gcp.platform.upbound.io/v1alpha1', 'Network', 'my-ctp')
ADDRESS = ('compute.gcp.m.upbound.io/v1beta1', 'Address', 'my-ctp-k8gb-address')


def release_ref(name):
    return ('helm.m.crossplane.io/v1beta1', 'Release', name)


def object_ref(name):
    return ('kubernetes.m.crossplane.io/v1alpha1', 'Object', name)


def add(key, ref, spec, annotations=None):
    api_version, kind, name = ref
    RESOURCES[key] = {'apiVersion': api_version,
                      'kind': kind,
                      'metadata': {'name': name,
                                   'annotations': {RESOURCE_NAME: key, **(annotations or {})}},
                      'spec': spec}


def in_gcp(key, ref, for_provider, external_name=None, **spec):
    """A managed resource."""
    add(key, ref, {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'gcp-platform'},
                   'forProvider': for_provider, **spec},
        {EXTERNAL_NAME: external_name} if external_name else None)


def in_cluster(key, name, manifest, **spec):
    """An object in the new cluster."""
    add(key, object_ref(name), {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'my-ctp'},
                                'forProvider': {'manifest': manifest}, **spec})


def chart(key, name, chart_name, repository, for_provider, version=SET, external_name=None,
          **spec):
    """A Helm release in the new cluster."""
    add(key, release_ref(name),
        {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'my-ctp'},
         'forProvider': {'chart': {'name': chart_name, 'repository': repository,
                                   'version': version},
                         'skipCreateNamespace': False,
                         'wait': True,
                         **for_provider}, **spec},
        {EXTERNAL_NAME: external_name} if external_name else None)


def usage(key, of, by, reason):
    """`of` isn't deleted before `by` is gone."""
    add(key, ('protection.crossplane.io/v1beta1', 'Usage', f'my-ctp-{key}'),
        {'of': {'apiVersion': of[0], 'kind': of[1],
                'resourceRef': {'name': of[2], 'namespace': NAMESPACE}},
         'by': {'apiVersion': by[0], 'kind': by[1], 'resourceRef': {'name': by[2]}},
         'reason': reason,
         'replayDeletion': True})


# The cluster, UXP and cert-manager.
add('network', NETWORK,
    {'parameters': {'id': 'my-ctp',
                    'region': 'europe-west4',
                    'providerConfigName': 'gcp-platform',
                    'managementPolicies': POLICIES}})
add('gke', GKE,
    {'parameters': {'id': 'my-ctp',
                    'project': 'platform-prod',
                    'region': 'europe-west4',
                    'providerConfigName': 'gcp-platform',
                    'managementPolicies': POLICIES,
                    'version': '1.33',
                    'workloadIdentity': {'enabled': True},
                    'nodes': {'count': 5, 'instanceType': 'n2-standard-8'}}})
chart('uxp-release', 'my-ctp-uxp', 'crossplane', 'oci://xpkg.upbound.io/upbound',
      {'namespace': 'crossplane-system',
       'waitTimeout': '20m',
       'values': {'upbound': {'manager': {
           'metering': {'podSecurityContext': {'fsGroup': 65532,
                                               'fsGroupChangePolicy': 'OnRootMismatch'}}}}}},
      version='2.3.0-up.2')
chart('certmanager-release', 'my-ctp-certmanager', 'cert-manager', 'https://charts.jetstack.io',
      {'namespace': 'cert-manager',
       'set': [{'name': 'crds.enabled', 'value': 'true'}]})

# The backup. The bucket goes with the XR, since retainOnDelete is "no".
in_gcp('backup-bucket', ('storage.gcp.m.upbound.io/v1beta1', 'Bucket', 'my-ctp-backups'),
       {'project': 'platform-prod',
        'location': 'europe-west4',
        'uniformBucketLevelAccess': True,
        'forceDestroy': True},
       external_name='my-ctp-backups', managementPolicies=['*'])
in_cluster('backup-config', 'my-ctp-backup-config',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'BackupConfig',
            'metadata': {'name': 'my-ctp-backup'},
            'spec': {'objectStorage': {'provider': 'GCP',
                                       'bucket': 'my-ctp-backups',
                                       'credentials': {'source': 'InjectedIdentity'}}}})
in_cluster('backup-rbac', 'my-ctp-backup-rbac',
           {'apiVersion': 'rbac.authorization.k8s.io/v1',
            'kind': 'ClusterRole',
            'metadata': {'name': 'upbound-backup-storeconfigs'},
            'rules': [{'apiGroups': ['secrets.crossplane.io'],
                       'resources': ['storeconfigs'],
                       'verbs': ['get', 'list']}]})
in_cluster('backup-rbac-binding', 'my-ctp-backup-rbac-binding',
           {'apiVersion': 'rbac.authorization.k8s.io/v1',
            'kind': 'ClusterRoleBinding',
            'metadata': {'name': 'upbound-backup-storeconfigs'},
            'roleRef': {'apiGroup': 'rbac.authorization.k8s.io',
                        'kind': 'ClusterRole',
                        'name': 'upbound-backup-storeconfigs'},
            'subjects': [{'kind': 'ServiceAccount',
                          'name': 'upbound-controller-manager',
                          'namespace': 'crossplane-system'}]})
in_cluster('backup-schedule', 'my-ctp-backup-schedule',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'BackupSchedule',
            'metadata': {'name': 'my-ctp-schedule'},
            'spec': {'schedule': '0 4 * * *', 'configRef': {'name': 'my-ctp-backup'}}})
in_cluster('backup-restore', 'my-ctp-backup-restore',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'Restore',
            'metadata': {'name': 'my-ctp-restore'},
            'spec': {'backupRef': {'name': 'old-ctp-042'},
                     'backupLocation': {'provider': 'GCP',
                                        'bucket': 'old-ctp-backups',
                                        'credentials': {'source': 'InjectedIdentity'}}}})

# UXP's access to the bucket, through GKE Workload Identity.
BACKUP_EMAIL = 'my-ctp-backup@platform-prod.iam.gserviceaccount.com'
in_gcp('backup-identity',
       ('cloudplatform.gcp.m.upbound.io/v1beta1', 'ServiceAccount', 'my-ctp-backup-identity'),
       {'project': 'platform-prod', 'displayName': 'UXP backup identity for my-ctp'},
       external_name='my-ctp-backup')
in_gcp('backup-wi-binding',
       ('cloudplatform.gcp.m.upbound.io/v1beta1', 'ServiceAccountIAMMember',
        'my-ctp-backup-wi-binding'),
       {'serviceAccountId': f'projects/platform-prod/serviceAccounts/{BACKUP_EMAIL}',
        'role': 'roles/iam.workloadIdentityUser',
        'member': 'serviceAccount:platform-prod.svc.id.goog'
                  '[crossplane-system/upbound-controller-manager]'})
in_gcp('backup-bucket-role',
       ('storage.gcp.m.upbound.io/v1beta1', 'BucketIAMMember', 'my-ctp-backup-bucket-role'),
       {'bucketRef': {'name': 'my-ctp-backups'},
        'role': 'roles/storage.objectAdmin',
        'member': f'serviceAccount:{BACKUP_EMAIL}'})
in_cluster('backup-sa', 'my-ctp-backup-sa',
           {'apiVersion': 'v1',
            'kind': 'ServiceAccount',
            'metadata': {'name': 'upbound-controller-manager',
                         'namespace': 'crossplane-system',
                         'annotations': {'iam.gke.io/gcp-service-account': BACKUP_EMAIL}}})
in_cluster('controller-restart', 'my-ctp-controller-restart',
           {'apiVersion': 'apps/v1',
            'kind': 'Deployment',
            'metadata': {'name': 'upbound-controller-manager',
                         'namespace': 'crossplane-system',
                         'annotations': {'kubectl.kubernetes.io/restartedAt': '{{ now }}'}}})

# The license, and the UXP features that need one.
in_cluster('uxp-license-secret', 'my-ctp-uxp-license-secret',
           {'apiVersion': 'v1',
            'kind': 'Secret',
            'metadata': {'name': 'uxp-license-my-ctp', 'namespace': 'crossplane-system'},
            'type': 'Opaque',
            'data': {}},
           references=[{'patchesFrom': {'apiVersion': 'v1',
                                        'kind': 'Secret',
                                        'name': 'uxp-license-my-ctp',
                                        'namespace': 'licenses',
                                        'fieldPath': 'data["license.json"]'},
                        'toFieldPath': 'data["license.json"]'}])
in_cluster('uxp-license', 'my-ctp-uxp-license',
           {'apiVersion': 'licensing.upbound.io/v1alpha1',
            'kind': 'License',
            'metadata': {'name': 'uxp'},
            'spec': {'secretRef': {'name': 'uxp-license-my-ctp',
                                   'namespace': 'crossplane-system'}}})
chart('vpa-release', 'my-ctp-vpa', 'vpa', 'https://charts.fairwinds.com/stable',
      {'namespace': 'kube-system'})
chart('knative-operator-release', 'my-ctp-knative-operator', 'knative-operator',
      'https://knative.github.io/operator', {'namespace': 'default'},
      managementPolicies=['Create', 'Observe'])
in_cluster('knative-serving-ns', 'my-ctp-knative-serving-ns',
           {'apiVersion': 'v1',
            'kind': 'Namespace',
            'metadata': {'name': 'knative-serving'}})
in_cluster('knative-serving-cr', 'my-ctp-knative-serving-cr',
           {'apiVersion': 'operator.knative.dev/v1beta1',
            'kind': 'KnativeServing',
            'metadata': {'name': 'knative-serving', 'namespace': 'knative-serving'},
            'spec': {'config': {'network': {'auto-tls': 'Enabled',
                                            'http-protocol': 'Redirected'}}}})
in_cluster('upbound-runtime-config', 'my-ctp-upbound-runtime-config',
           {'apiVersion': 'pkg.upbound.io/v1beta1',
            'kind': 'UpboundRuntimeConfig',
            'metadata': {'name': 'default'},
            'spec': {'capabilities': ['ProviderVPA']}})

# Envoy Gateway.
chart('envoy-gateway-release', 'my-ctp-envoy-gateway', 'gateway-helm',
      'oci://docker.io/envoyproxy', {'namespace': 'envoy-gateway-system'})
in_cluster('envoy-proxy-config', 'my-ctp-envoy-proxy-config',
           {'apiVersion': 'gateway.envoyproxy.io/v1alpha1',
            'kind': 'EnvoyProxy',
            'metadata': {'name': 'eg-proxy', 'namespace': 'envoy-gateway-system'},
            'spec': {'provider': {'type': 'Kubernetes',
                                  'kubernetes': {'envoyService': {'type': 'LoadBalancer'}}}}})
in_cluster('gateway-class', 'my-ctp-gateway-class',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'GatewayClass',
            'metadata': {'name': 'eg'},
            'spec': {'controllerName': 'gateway.envoyproxy.io/gatewayclass-controller',
                     'parametersRef': {'group': 'gateway.envoyproxy.io',
                                       'kind': 'EnvoyProxy',
                                       'name': 'eg-proxy',
                                       'namespace': 'envoy-gateway-system'}}})

# k8gb: one reserved address, on the load balancers of both CoreDNS Services.
in_gcp('k8gb-address', ADDRESS,
       {'addressType': 'EXTERNAL', 'region': 'europe-west4', 'networkTier': 'PREMIUM'})
chart('k8gb-release', 'my-ctp-k8gb', 'k8gb', 'https://www.k8gb.io',
      {'namespace': 'k8gb',
       'values': {
           'k8gb': {'deployCrds': True,
                    'deployRbac': True,
                    'clusterGeoTag': 'eu-one',
                    'extGslbClustersGeoTags': '',
                    'dnsZones': [{'loadBalancedZone': 'gslb.apps.example.org',
                                  'parentZone': 'example.org'}],
                    'edgeDNSServers': ['1.1.1.1']},
           'extdns': {'enabled': False},
           'coredns': {'serviceType': 'LoadBalancer',
                       'servers': [{'zones': [{'zone': '.', 'use_tcp': False}],
                                    'port': 5353,
                                    'servicePort': 53,
                                    'plugins': [{'name': 'prometheus',
                                                 'parameters': '0.0.0.0:9153'}]}],
                       'service': {'annotations': {'cloud.google.com/l4-rbs': 'enabled'},
                                   'loadBalancerIP': '203.0.113.10'}}}},
      external_name='k8gb', rollbackLimit=3)
# Without the label app.kubernetes.io/name: k8gb takes the first Service that has it for its own.
in_cluster('k8gb-coredns-tcp', 'my-ctp-k8gb-coredns-tcp',
           {'apiVersion': 'v1',
            'kind': 'Service',
            'metadata': {'name': 'k8gb-coredns-tcp',
                         'namespace': 'k8gb',
                         'annotations': {'cloud.google.com/l4-rbs': 'enabled'}},
            'spec': {'type': 'LoadBalancer',
                     'loadBalancerIP': '203.0.113.10',
                     'selector': {'app.kubernetes.io/instance': 'k8gb',
                                  'app.kubernetes.io/name': 'coredns'},
                     'ports': [{'name': 'tcp-53',
                                'protocol': 'TCP',
                                'port': 53,
                                'targetPort': 5353}]}},
           readiness={'policy': 'DeriveFromCelQuery',
                      'celQuery': 'has(object.status.loadBalancer.ingress) && '
                                  'object.status.loadBalancer.ingress.exists(i, has(i.ip) && '
                                  'i.ip == "203.0.113.10")'})
in_cluster('k8gb-coredns-observe', 'my-ctp-k8gb-coredns',
           {'apiVersion': 'v1',
            'kind': 'Service',
            'metadata': {'name': 'k8gb-coredns', 'namespace': 'k8gb'}},
           managementPolicies=['Observe'])

# Argo CD.
chart('argocd-release', 'my-ctp-argocd', 'argo-cd', 'https://argoproj.github.io/argo-helm',
      {'namespace': 'argocd',
       'values': {'configs': {'params': {'server.insecure': True}}}},
      external_name='argocd')
in_cluster('argocd-gateway', 'my-ctp-argocd-gateway',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'Gateway',
            'metadata': {'name': 'argocd', 'namespace': 'argocd'},
            'spec': {'gatewayClassName': 'eg',
                     'listeners': [{'name': 'https',
                                    'protocol': 'HTTPS',
                                    'port': 443,
                                    'hostname': 'argocd.example.org',
                                    'allowedRoutes': {'namespaces': {'from': 'Same'}},
                                    'tls': {'mode': 'Terminate',
                                            'certificateRefs': [
                                                {'name': 'argocd-server-tls'}]}}]}})
in_cluster('argocd-httproute', 'my-ctp-argocd-httproute',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'HTTPRoute',
            'metadata': {'name': 'argocd-server', 'namespace': 'argocd'},
            'spec': {'parentRefs': [{'name': 'argocd', 'sectionName': 'https'}],
                     'hostnames': ['argocd.example.org'],
                     'rules': [{'backendRefs': [{'name': 'argocd-server', 'port': 80}]}]}})
in_cluster('argocd-issuer', 'my-ctp-argocd-issuer',
           {'apiVersion': 'cert-manager.io/v1',
            'kind': 'ClusterIssuer',
            'metadata': {'name': 'argocd-selfsigned'},
            'spec': {'selfSigned': {}}})
in_cluster('argocd-cert', 'my-ctp-argocd-cert',
           {'apiVersion': 'cert-manager.io/v1',
            'kind': 'Certificate',
            'metadata': {'name': 'argocd-server-cert', 'namespace': 'argocd'},
            'spec': {'secretName': 'argocd-server-tls',
                     'dnsNames': ['argocd.example.org'],
                     'issuerRef': {'name': 'argocd-selfsigned', 'kind': 'ClusterIssuer'}}})
in_cluster('argocd-app', 'my-ctp-argocd-app',
           {'apiVersion': 'argoproj.io/v1alpha1',
            'kind': 'Application',
            'metadata': {'name': 'root', 'namespace': 'argocd'},
            'spec': {'project': 'default',
                     'source': {'repoURL': 'https://git.example.org/apps',
                                'path': '.',
                                'targetRevision': 'HEAD'},
                     'destination': {'server': 'https://kubernetes.default.svc',
                                     'namespace': 'default'},
                     'syncPolicy': {'automated': {'prune': True, 'selfHeal': True}}}})

# The order of deletion. Nothing in the cluster outlives it, and it doesn't outlive the network.
K8GB = release_ref('my-ctp-k8gb')
COREDNS_TCP = object_ref('my-ctp-k8gb-coredns-tcp')

usage('usage-gke-network', NETWORK, GKE,
      'GKE cluster must be fully deleted before the network is removed')
usage('usage-release-gke', GKE, release_ref('my-ctp-uxp'),
      'UXP Helm Release must finish uninstalling before the GKE cluster is deleted')
usage('usage-envoy-gateway-gke', GKE, release_ref('my-ctp-envoy-gateway'),
      'Envoy Gateway Release must finish uninstalling before the GKE cluster is deleted')
usage('usage-envoy-proxy-config-gke', GKE, object_ref('my-ctp-envoy-proxy-config'),
      'Envoy Gateway envoy-proxy-config Object must be removed before the GKE cluster is deleted')
usage('usage-gateway-class-gke', GKE, object_ref('my-ctp-gateway-class'),
      'Envoy Gateway gateway-class Object must be removed before the GKE cluster is deleted')
usage('usage-k8gb-gke', GKE, K8GB,
      'k8gb Release must finish uninstalling before the GKE cluster is deleted')
usage('usage-k8gb-coredns-gke', GKE, object_ref('my-ctp-k8gb-coredns'),
      'k8gb CoreDNS observe Object must be removed before the GKE cluster is deleted')
usage('usage-k8gb-coredns-tcp-gke', GKE, COREDNS_TCP,
      'k8gb CoreDNS TCP Service Object must be removed before the GKE cluster is deleted')
usage('usage-argocd-gke', GKE, release_ref('my-ctp-argocd'),
      'ArgoCD Release must finish uninstalling before the GKE cluster is deleted')
usage('usage-argocd-issuer-gke', GKE, object_ref('my-ctp-argocd-issuer'),
      'ArgoCD argocd-issuer Object must be removed before the GKE cluster is deleted')
usage('usage-argocd-cert-gke', GKE, object_ref('my-ctp-argocd-cert'),
      'ArgoCD argocd-cert Object must be removed before the GKE cluster is deleted')
usage('usage-argocd-gateway-gke', GKE, object_ref('my-ctp-argocd-gateway'),
      'ArgoCD argocd-gateway Object must be removed before the GKE cluster is deleted')
usage('usage-argocd-httproute-gke', GKE, object_ref('my-ctp-argocd-httproute'),
      'ArgoCD argocd-httproute Object must be removed before the GKE cluster is deleted')
usage('usage-argocd-app-gke', GKE, object_ref('my-ctp-argocd-app'),
      'ArgoCD argocd-app Object must be removed before the GKE cluster is deleted')
# The address outlives the two load balancers that have it.
usage('usage-k8gb-address-release', ADDRESS, K8GB,
      'CoreDNS reserved Address must be released only after the k8gb Release (and its LB) is gone')
usage('usage-k8gb-address-coredns-tcp', ADDRESS, COREDNS_TCP,
      'CoreDNS reserved Address must be released only after the TCP CoreDNS Service (and its LB) '
      'is gone')

assert len(RESOURCES) == 51, len(RESOURCES)

# --- What is observed ---

DEPLOYED = {'atProvider': {'state': 'deployed'}}
READY_CONDITION = {'type': 'Ready', 'status': 'True'}
NOT_READY = {'type': 'Ready', 'status': 'False'}
SYNCED_CONDITION = {'type': 'Synced', 'status': 'True'}

# What GCP answers for a project with a domain in its id. The status returns what is observed,
# not what the function would make of the project.
OBSERVED_EMAIL = 'my-ctp-backup@platform-prod.example.org.iam.gserviceaccount.com'

# The status the function reads from observed resources, by composition-resource-name.
READ = {
    'gke': {'gke': {'clusterName': 'my-xr-0123456789ab',
                    'nodePool': {'instanceType': 'n2-standard-8'}}},
    'k8gb-address': {'atProvider': {'address': '203.0.113.10'}},
    **{key: DEPLOYED for key, res in RESOURCES.items() if res['kind'] == 'Release'},
    'backup-identity': {'atProvider': {'email': OBSERVED_EMAIL}},
    'knative-serving-cr': {'atProvider': {'manifest': {'status': {
        'conditions': [READY_CONDITION]}}}},
    'k8gb-coredns-observe': {'atProvider': {'manifest': {'status': {
        'loadBalancer': {'ingress': [{'ip': '203.0.113.20'}]}}}}},
    'backup-schedule': {'atProvider': {'manifest': {'status': {
        'lastBackupTime': '2026-05-04T04:00:00Z'}}}},
}


def observed(key, conditions=(), status=None):
    """The resource as Crossplane reads it back. Without name and namespace it would be
    ignored."""
    res = RESOURCES[key]
    status = deepcopy(READ.get(key, {}) if status is None else status)
    if conditions:
        status['conditions'] = [deepcopy(c) for c in conditions]
    return {'apiVersion': res['apiVersion'],
            'kind': res['kind'],
            'metadata': {'name': res['metadata']['name'],
                         'namespace': NAMESPACE,
                         'annotations': {RESOURCE_NAME: key}},
            'status': status}


def settled(changed=None, ready=READY_CONDITION, status=None):
    """Everything is there, synced and ready, except for what the resource `changed` says."""
    return [observed(key, (ready, SYNCED_CONDITION), status) if key == changed else
            observed(key, (READY_CONDITION, SYNCED_CONDITION)) for key in RESOURCES]


# --- What is expected ---

UXP_ARGS = 'forProvider.values.upbound.manager.args'
CAPABILITIES = 'forProvider.manifest.spec.capabilities'
VPA_ARG, KNATIVE_ARG = '--enable-provider-vpa', '--enable-knative-runtime'

# The releases that the function marks as ready once they are deployed: all but the VPA's.
MARKED_READY = ('uxp-release', 'certmanager-release', 'envoy-gateway-release', 'argocd-release',
                'knative-operator-release', 'k8gb-release')


def expected(key, *changes, ready=False):
    """The whole resource. `changes` sets parts of its spec: ('a.b', value), ..."""
    res = deepcopy(RESOURCES[key])
    annotations = res['metadata']['annotations']
    if ready:
        annotations[READY] = 'True'
    for dotted, value in changes:
        *parents, last = dotted.split('.')
        node = res['spec']
        for parent in parents:
            node = node[parent]
        node[last] = value
    return {'apiVersion': res['apiVersion'],
            'kind': res['kind'],
            'metadata': metadata(res['metadata']['name'], NAMESPACE, annotations),
            'spec': exact(res['spec'])}


def expected_uxp(*args, ready=True):
    return expected('uxp-release', *([(UXP_ARGS, list(args))] if args else []), ready=ready)


def composes(keys, ready, status):
    """The XR composes exactly these resources, is Ready or not, and has this status, whole."""
    refs = [(RESOURCES[key]['apiVersion'], RESOURCES[key]['kind'],
             RESOURCES[key]['metadata']['name']) for key in keys]
    return {'apiVersion': 'gcp.platform.upbound.io/v1alpha1',
            'kind': 'ControlPlane',
            'metadata': {'name': 'my-xr', 'namespace': NAMESPACE},
            'spec': {'crossplane': {'resourceRefs': resource_refs(refs)}},
            'status': {"(conditions[?type == 'Ready'] | [0].status)": ready,
                       'controlplane': exact(status)}}


def without(*keys):
    missing = set(keys) - set(RESOURCES)
    assert not missing, missing
    return [key for key in RESOURCES if key not in keys]


def waiting(ready, total):
    return [{'type': 'Ready',
             'status': 'False',
             'reason': 'Creating',
             'message': f'Waiting for resources: {ready}/{total} ready'}]


NS_NAME = 'gslb-ns-eu-one-gslb-apps.example.org'
NO_DELEGATION = {'enabled': 'yes', 'nsName': NS_NAME}
DELEGATION = {**NO_DELEGATION,
              'glueAddresses': ['203.0.113.10'],
              'delegationRecord': f'gslb.apps.example.org. NS {NS_NAME}.\n'
                                  f'{NS_NAME}. A 203.0.113.10'}
COREDNS_ENDPOINT = {'coreDNSEndpoint': '203.0.113.20'}

FIRST_STATUS = {
    'created': '',
    'uxp': {'version': '2.3.0-up.2', 'ready': False},
    'backup': {'enabled': 'yes',
               'bucketRef': 'my-ctp-backups',
               'serviceAccountEmail': BACKUP_EMAIL},
    'resources': {'total': 0, 'synced': 0, 'ready': 0, 'syncedAndReady': 0},
    'nodes': {'machineType': 'n2-standard-8'},
    'license': {'secretRef': {'name': 'uxp-license-my-ctp', 'namespace': 'licenses'}},
    'providerVerticalPodAutoscaling': {'enabled': 'yes'},
    'knative': {'enabled': 'yes'},
    'k8gb': NO_DELEGATION,
    'conditions': waiting(0, 0),
}
SETTLED_STATUS = {
    **FIRST_STATUS,
    'uxp': {'version': '2.3.0-up.2', 'ready': True},
    'backup': {'enabled': 'yes',
               'bucketRef': 'my-ctp-backups',
               'serviceAccountEmail': OBSERVED_EMAIL,
               'lastBackupTime': '2026-05-04T04:00:00Z'},
    'resources': {'total': 51, 'synced': 51, 'ready': 51, 'syncedAndReady': 51},
    'nodes': {'machineType': 'n2-standard-8', 'currentMachineType': 'n2-standard-8'},
    'k8gb': {**DELEGATION, **COREDNS_ENDPOINT},
    'conditions': [{'type': 'Ready',
                    'status': 'True',
                    'reason': 'Available',
                    'message': 'Control plane is ready'}],
}
# Settled, but for one resource.
ONE_NOT_READY = {**SETTLED_STATUS,
                 'resources': {'total': 51, 'synced': 51, 'ready': 50, 'syncedAndReady': 50},
                 'conditions': waiting(50, 51)}


def case(name, observed_resources, assert_resources):
    return {'name': name,
            'spec': {'compositionPath': 'apis/ctp/composition.yaml',
                     'xrdPath': 'apis/ctp/definition.yaml',
                     'validate': True,
                     'timeoutSeconds': 60,
                     'xr': {'apiVersion': 'gcp.platform.upbound.io/v1alpha1',
                            'kind': 'ControlPlane',
                            'metadata': {'name': 'my-xr', 'namespace': NAMESPACE},
                            'spec': {'parameters': deepcopy(PARAMETERS)}},
                     'observedResources': observed_resources,
                     'assertResources': assert_resources}}


# What waits for a release, the license or the address.
BEHIND_UXP = ('backup-identity', 'backup-wi-binding', 'backup-bucket-role', 'backup-sa',
              'controller-restart', 'backup-restore')
BEHIND_ENVOY_GATEWAY = ('envoy-proxy-config', 'gateway-class', 'argocd-gateway',
                        'argocd-httproute')
BEHIND_KNATIVE_OPERATOR = ('knative-serving-ns', 'knative-serving-cr')
BEHIND_CERT_MANAGER = ('argocd-issuer', 'argocd-cert', *BEHIND_KNATIVE_OPERATOR)
BEHIND_ARGOCD = ('argocd-app',)
BEHIND_LICENSE = ('vpa-release', 'knative-operator-release', *BEHIND_KNATIVE_OPERATOR)
BEHIND_ADDRESS = ('k8gb-release', 'k8gb-coredns-tcp')
AT_FIRST = without(*BEHIND_UXP, *BEHIND_ENVOY_GATEWAY, *BEHIND_CERT_MANAGER, *BEHIND_ARGOCD,
                   *BEHIND_LICENSE, *BEHIND_ADDRESS, 'upbound-runtime-config')

# What opens the gates. The rest isn't observed, so that the names below are the function's.
GATES = ('uxp-release', 'certmanager-release', 'envoy-gateway-release', 'argocd-release',
         'vpa-release', 'knative-operator-release', 'k8gb-address')


def release_failed(name, key, behind, *assert_resources):
    """Settled, then the release `key` fails: it is no longer marked as ready, and what waits
    for it drops out of the render, which deletes it."""
    return case(name, settled(key, NOT_READY, {'atProvider': {'state': 'failed'}}), [
        composes(without(*behind), 'False', {
            **ONE_NOT_READY,
            'uxp': {'version': '2.3.0-up.2', 'ready': key != 'uxp-release'}}),
        *assert_resources])


BOTH_FEATURES = (CAPABILITIES, ['ProviderVPA', 'FunctionKnativeRuntime'])

CASES = [
    # Nothing is observed. Every name here is the function's.
    case('full-first-render', [],
         [composes(AT_FIRST, 'False', FIRST_STATUS), *(expected(key) for key in AT_FIRST)]),

    # Every resource, whole. Knative Serving isn't there yet, so UXP doesn't use it.
    case('full-gates-open',
         [*(observed(key) for key in GATES), observed('uxp-license', (READY_CONDITION,))],
         [composes(RESOURCES, 'False',
                   {**FIRST_STATUS,
                    'uxp': {'version': '2.3.0-up.2', 'ready': True},
                    'resources': {'total': 8, 'synced': 0, 'ready': 1, 'syncedAndReady': 0},
                    'k8gb': DELEGATION,
                    'conditions': waiting(0, 8)}),
          expected_uxp(VPA_ARG),
          *(expected(key, ready=key in MARKED_READY and key in GATES)
            for key in without('uxp-release'))]),

    # All is there: every resource whole once more, and the status.
    case('full-settled', settled(),
         [composes(RESOURCES, 'True', SETTLED_STATUS),
          expected_uxp(VPA_ARG, KNATIVE_ARG),
          expected('upbound-runtime-config', BOTH_FEATURES),
          *(expected(key, ready=key in MARKED_READY)
            for key in without('uxp-release', 'upbound-runtime-config'))]),

    # What closes a gate. UXP's arguments and capabilities go one by one with the features.
    release_failed('full-uxp-failed', 'uxp-release', BEHIND_UXP,
                   expected_uxp(VPA_ARG, KNATIVE_ARG, ready=False)),
    release_failed('full-envoy-gateway-failed', 'envoy-gateway-release', BEHIND_ENVOY_GATEWAY,
                   expected('envoy-gateway-release')),
    release_failed('full-cert-manager-failed', 'certmanager-release', BEHIND_CERT_MANAGER,
                   expected('certmanager-release'),
                   expected_uxp(VPA_ARG),
                   expected('upbound-runtime-config')),
    release_failed('full-argocd-failed', 'argocd-release', BEHIND_ARGOCD,
                   expected('argocd-release')),
    release_failed('full-knative-operator-failed', 'knative-operator-release',
                   BEHIND_KNATIVE_OPERATOR,
                   expected('knative-operator-release'),
                   expected_uxp(VPA_ARG),
                   expected('upbound-runtime-config')),
    # UXP loses the arguments of the licensed features, but its configuration keeps them.
    case('full-license-not-ready', settled('uxp-license', NOT_READY),
         [composes(without(*BEHIND_LICENSE), 'False', ONE_NOT_READY),
          expected_uxp(),
          expected('upbound-runtime-config', BOTH_FEATURES)]),
    # The parent zone loses its delegation too.
    case('full-address-missing', settled('k8gb-address', status={}),
         [composes(without(*BEHIND_ADDRESS), 'True',
                   {**SETTLED_STATUS, 'k8gb': {**NO_DELEGATION, **COREDNS_ENDPOINT}})]),
]
