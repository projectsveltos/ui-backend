[![CI](https://github.com/projectsveltos/ui-backend/actions/workflows/main.yaml/badge.svg)](https://github.com/projectsveltos/ui-backend/actions)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/projectsveltos/ui-backend/badge)](https://scorecard.dev/viewer/?uri=github.com/projectsveltos/ui-backend)
[![CodeQL](https://github.com/projectsveltos/ui-backend/actions/workflows/codeql.yaml/badge.svg)](https://github.com/projectsveltos/ui-backend/actions/workflows/codeql.yaml)
[![Release](https://img.shields.io/github/v/release/projectsveltos/ui-backend)](https://github.com/projectsveltos/ui-backend/releases)
[![License](https://img.shields.io/badge/license-Apache-blue.svg)](LICENSE)
[![Slack](https://img.shields.io/badge/join%20slack-%23projectsveltos-brighteen)](https://join.slack.com/t/projectsveltos/shared_invite/zt-1hraownbr-W8NTs6LTimxLPB8Erj8Q6Q)
[![LinkedIn](https://custom-icon-badges.demolab.com/badge/LinkedIn-0A66C2?logo=linkedin-white&logoColor=fff)](https://www.linkedin.com/company/projectsveltos/)
[![X URL](https://img.shields.io/twitter/url/https/twitter.com/projectsveltos.svg?style=social&label=Follow%20%40projectsveltos)](https://x.com/projectsveltos)

👋 Welcome to **Projectsveltos**!

<div align="center">

| 🌐 Website | 📚 Documentation | 📅 Book a Demo | 💼 Enterprise Support | 🏢 Adopters |
|:---:|:---:|:---:|:---:|:---:|
| [Visit](https://website.projectsveltos.io) | [Get Started](https://projectsveltos.github.io/sveltos/) | [Schedule 30 min](https://cal.com/gianluca-mardente-nuclsu/30min) | [Contact Us](mailto:gianluca@projectsveltos.io) | [View List](https://github.com/projectsveltos/adopters/blob/main/ADOPTERS.md) |

</div>

<p align="center">
  <img src="https://raw.githubusercontent.com/projectsveltos/sveltos/main/docs/assets/logo.png" width="200">
  <img src="https://raw.githubusercontent.com/projectsveltos/sveltos/main/docs/assets/mascott/admiral-sveltopus-fleet-whitebg.png" width="220" alt="Admiral Sveltopus, the Sveltos mascot">
</p>


Please refere to sveltos [documentation](https://projectsveltos.github.io/sveltos/).

## What this repository is
This repo contains a service that exposes all APIs used by Sveltos frontend.

### Authorization Header

Using authorization header is the only way to contact backend as an user, when accessing it over HTTP.
To use authorization header you simply need to pass `Authorization: Bearer <token>` in every request.
To create sample user and to get its token, see [Creating sample user](#how-to-get-token) guide.

### Get ClusterAPI powered clusters

```/capiclusters```


It is possible to filter by:

. ```namespace=<string>``` => returns only ClusterAPI powered clusters in a namespace whose name contains the speficied string

. ```name=<string>``` => returns only ClusterAPI powered clusters whose name contains the speficied string

. ```labels=<key1=value1,key2=value2>``` => returns only ClusterAPI powered clusters whose label matches the specified label selector

For instance:

```
http://localhost:9000/capiclusters?limit=1&skip=0&namespace=default&labels=env:fv,cluster.x-k8s.io%2Fcluster-name:clusterapi-workload
```

returns

```json
{
  "totalClusters": 1,
  "managedClusters": [
    {
      "namespace": "default",
      "name": "clusterapi-workload",
      "clusterInfo": {
        "labels": {
          "cluster.x-k8s.io/cluster-name": "clusterapi-workload",
          "env": "fv",
          "topology.cluster.x-k8s.io/owned": ""
        },
        "version": "v1.27.0",
        "ready": true,
        "failureMessage": null
      }
    }
  ]
}
```

Each cluster also carries `healthStatus`, the health of the resources covered by health reports, when at least one profile
matching the cluster has `spec.healthMonitoring.enabled` set or at least one health report exists for the cluster (for
instance one produced by a HealthCheck created by hand). Values are `NoData` (monitoring is enabled but no report yet),
`Healthy`, `Suspended`, `Progressing` and `Degraded` (the worst status of all listed resources). The field is omitted when
nothing monitors the cluster. To see which resources are not healthy, use [/clusterHealth](#get-the-unhealthy-resources-of-a-cluster).

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of ClusterAPI powered clusters the API will return

. ```skip=<int>``` to specify from which ClusterAPI powered cluster to start (Clusters are ordered by namespace/name)

### Get SveltosClusters

```/sveltosclusters```


It is possible to filter by:

. ```namespace=<string>``` => returns only SveltosClusters in a namespace whose name contains the speficied string

. ```name=<string>``` => returns only SveltosClusters whose name contains the speficied string

. ```labels=<key1=value1,key2=value2>``` => returns only SveltosClusters whose label matches the specified label selector

For instance:

```
http://localhost:9000/sveltosclusters?limit=1&skip=0&namespace=mgmt&name=mgmt
```

returns

```json
{
  "totalClusters": 1,
  "managedClusters": [
    {
      "namespace": "mgmt",
      "name": "mgmt",
      "clusterInfo": {
        "labels": null,
        "version": "v1.29.0",
        "ready": true,
        "failureMessage": null
      }
    }
  ]
}
```

Each cluster carries `healthStatus` as described for [/capiclusters](#get-clusterapi-powered-clusters).

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of SveltosClusters the API will return

. ```skip=<int>``` to specify from which SveltosClusters to start (Clusters are ordered by namespace/name)

### Get Helm Releases deployed in a cluster

```/helmcharts?namespace=<namespace>&name=<cluster-name>&type=<cluster type>```

where cluster type can either be __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

It is also possible to filter helm charts by:

1. `release_namespace` => filter deployed helm charts by release namespace
2. `release_name` => filter deployed helm charts by release name

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of helm releases the API will return

. ```skip=<int>``` to specify from which Helm release to start (Helm Releases are ordered by lastAppliedTime)

For instance:

```
http://localhost:9000/helmcharts?namespace=default&name=clusterapi-workload&type=capi
```

returns

```json
{
  "totalHelmReleases": 4,
  "helmReleases": [
    {
      "repoURL": "https://prometheus-community.github.io/helm-charts",
      "releaseName": "prometheus",
      "namespace": "prometheus",
      "chartVersion": "23.4.0",
      "icon": "https://raw.githubusercontent.com/prometheus/prometheus.github.io/master/assets/prometheus_logo-cb55bb5c346.png",
      "lastAppliedTime": "2024-04-28T13:49:29Z",
      "profileName": "ClusterProfile/prometheus-grafana"
    },
    {
      "repoURL": "https://grafana.github.io/helm-charts",
      "releaseName": "grafana",
      "namespace": "grafana",
      "chartVersion": "6.58.9",
      "icon": "https://raw.githubusercontent.com/grafana/grafana/master/public/img/logo_transparent_400x.png",
      "lastAppliedTime": "2024-04-28T13:49:38Z",
      "profileName": "ClusterProfile/prometheus-grafana"
    },
    {
      "repoURL": "https://kyverno.github.io/kyverno/",
      "releaseName": "kyverno-latest",
      "namespace": "kyverno",
      "chartVersion": "3.1.4",
      "icon": "https://github.com/kyverno/kyverno/raw/main/img/logo.png",
      "lastAppliedTime": "2024-04-28T13:49:32Z",
      "profileName": "ClusterProfile/deploy-kyverno"
    },
    {
      "repoURL": "https://helm.nginx.com/stable/",
      "releaseName": "nginx-latest",
      "namespace": "nginx",
      "chartVersion": "1.1.3",
      "icon": "https://raw.githubusercontent.com/nginxinc/kubernetes-ingress/v3.4.3/charts/nginx-ingress/chart-icon.png",
      "lastAppliedTime": "2024-04-28T13:49:36Z",
      "profileName": "ClusterProfile/nginx"
    }
  ]
}
```
### Get Kubernetes Resources deployed in a cluster

```/resources?namespace=<namespace>&name=<cluster-name>&type=<cluster type>```

where cluster type can either be __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

It is also possible to filter helm charts by:

1. `resource_namespace` => filter deployed resources by namespace
2. `resource_name` => filter deployed resources by name
2. `resource_kind` => filter deployed resources by kind

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of Kubernetes resources the API will return

. ```skip=<int>``` to specify from which Kubernetes resources to start (Kubernetes resources are ordered by lastAppliedTime)

For instance:

```
http://localhost:9000/resources?namespace=default&name=clusterapi-workload&type=capi
```

returns

```json
{
  "totalResources": 2,
  "resources": [
    {
      "name": "nginx",
      "group": "",
      "kind": "Namespace",
      "version": "v1",
      "lastAppliedTime": "2024-04-28T13:52:26Z",
      "profileNames": [
        "ClusterProfile/deploy-resources"
      ]
    },
    {
      "name": "",
      "group": "",
      "kind": "",
      "version": "",
      "profileNames": null
    }
  ]
}
```

### Get Cluster Status

```/getClusterStatus?namespace=<namespace>&name=<cluster-name>&type=<cluster-type>```

where cluster type can either be __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

It is also possible to filter helm charts by:

1. `profile_name` => filter profiles by name
2. `profile_kind` => filter profiles by kind

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of Kubernetes resources the API will return

. ```skip=<int>``` to specify from which Kubernetes resources to start (Kubernetes resources are ordered by lastAppliedTime)

For instance:

```
http://localhost:9000/resources?namespace=default&name=clusterapi-workload&type=capi
```

returns

```json
{
  "profiles": [
    {
      "profileName": "deploy-kyverno",
      "profileType": "ClusterProfile",
      "featureID": "Helm",
      "status": "Provisioned"
    },
    {
      "profileName": "deploy-resources",
      "profileType": "ClusterProfile",
      "healthStatus": "Degraded",
      "featureID": "Resources",
      "status": "Provisioned"
    },
    {
      "profileName": "nginx",
      "profileType": "ClusterProfile",
      "featureID": "Helm",
      "status": "Provisioned"
    }
  ],
  "totalResources": 3
}
```

When the profile has `spec.healthMonitoring.enabled` set, each of its rows carries `healthStatus`: the health of the resources
the profile deployed on this cluster (`NoData`, `Healthy`, `Suspended`, `Progressing`, `Degraded`). The field is omitted otherwise.

### Get the unhealthy resources of a cluster

```/clusterHealth?namespace=<namespace>&name=<cluster-name>&type=<cluster-type>```

where cluster type can either be __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

Returns the resources of the cluster that are not Healthy, as reported by health reports: the ones of profiles with
`spec.healthMonitoring.enabled` and the ones of any other HealthCheck. Resources owned by a profile are listed first, then
the others; within each group the worst status comes first. The user needs permission to get the cluster.

It is also possible to filter by:

1. `profile_kind` => only resources reported for profiles whose kind contains the specified string (`ClusterProfile` or `Profile`)
2. `profile_namespace` => only resources reported for profiles in a namespace whose name contains the specified string
3. `profile_name` => only resources reported for profiles whose name contains the specified string
4. `resource_kind` => only resources whose kind contains the specified string
5. `resource_namespace` => only resources in a namespace whose name contains the specified string
6. `resource_name` => only resources whose name contains the specified string

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of resources the API will return

. ```skip=<int>``` to specify from which resource to start (resources are ordered by status, worst first, then by kind, namespace and name)

For instance:

```
http://localhost:9000/clusterHealth?namespace=default&name=clusterapi-workload&type=capi
```

returns

```json
{
  "state": "Degraded",
  "totalResources": 2,
  "resources": [
    {
      "group": "apps",
      "version": "v1",
      "kind": "Deployment",
      "namespace": "nginx",
      "name": "nginx",
      "status": "Degraded",
      "message": "0/1 replicas available",
      "profiles": [
        {
          "kind": "ClusterProfile",
          "name": "deploy-resources"
        }
      ]
    },
    {
      "group": "apps",
      "version": "v1",
      "kind": "DaemonSet",
      "namespace": "monitoring",
      "name": "node-exporter",
      "status": "Suspended",
      "message": "paused",
      "profiles": [],
      "healthCheckName": "my-daemonset-check"
    }
  ]
}
```

`state` is the health of the whole cluster, so an empty list is explained: `NotEnabled` (no profile has monitoring enabled and
no health report exists), `NoData` (monitoring is enabled but no report has been received yet), `Healthy`, `Suspended`,
`Progressing` or `Degraded`.
`state` is not affected by the filters or by pagination.

Each resource lists the `profiles` that own the HealthCheck that reported it. A resource reported by a HealthCheck no profile
owns (for instance one created by hand) has no profiles and carries `healthCheckName` instead. It is listed, and counts for
the cluster `state`, even when no profile has monitoring enabled. When a resource is reported by several HealthChecks it is
listed once: if a profile owns one of the reports, the status and message are the ones of the reports owned by profiles;
otherwise the worst status wins. Profiles in the response are not filtered by what the user is allowed to get: a user who can get the cluster
sees the health of every profile on it.

### Get the features of a cluster with changes not deployed yet

```/pendingFeatures?namespace=<namespace>&name=<cluster-name>&type=<cluster-type>```

where cluster type can either be __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

While a cluster is paused nothing is deployed to it. For each feature (Helm charts, resources, Kustomize) whose desired
configuration differs from what is deployed, this returns what is waiting to be deployed when the cluster is resumed.
The list is empty when the cluster is not paused. The user needs permission to get the cluster.
The list is not paginated. Entries are ordered by profile kind, profile name and feature.

For instance:

```
http://localhost:9000/pendingFeatures?namespace=default&name=clusterapi-workload&type=capi
```

returns

```json
{
  "totalPendingFeatures": 2,
  "pendingFeatures": [
    {
      "profileName": "deploy-resources",
      "profileType": "ClusterProfile",
      "featureID": "Helm",
      "reason": "ConfigurationChanged",
      "items": [
        {"kind": "HelmChart", "namespace": "cert-manager", "name": "cert-manager", "change": "Changed", "detail": "version v1.14.2 -> v1.15.0"},
        {"kind": "HelmChart", "namespace": "kyverno", "name": "kyverno", "change": "Added"}
      ],
      "itemsTruncated": false
    },
    {
      "profileName": "deploy-resources",
      "profileType": "ClusterProfile",
      "featureID": "Resources",
      "reason": "ConfigurationChanged",
      "message": "The change is not in a referenced resource. What changed is not known until it is deployed again.",
      "items": [],
      "itemsTruncated": false
    }
  ]
}
```

`reason` is one of `ConfigurationChanged`, `NotDeployed`, `PendingRemoval` and `EvaluationFailed`. `change` is one of
`Added`, `Removed` and `Changed`. For a Helm chart, `namespace` and `name` are the release namespace and name.
`message` is set when `items` does not tell the whole story (for instance `items` is empty), or when `reason` is
`EvaluationFailed`. When `itemsTruncated` is true more items changed than the ones listed.

### Get profiles

```/profiles```

It is possible to filter by:

. ```namespace=<string>``` => returns only Profiles in a namespace whose name contains the speficied string

. ```name=<string>``` => returns only ClusterProfiles/Profiles whose name contains the speficied string

. ```dryRun``` => returns only ClusterProfiles/Profiles with syncMode set to DryRun

returns all profiles grouped by tier.
Each profile contains:

- Kind: kind of the profile (ClusterProfile vs Profile)
- Namespace: namespace of the profile (empty for ClusterProfiles)
- Name: name of the profile
- Dependencies: list of profiles the profile depends on
- Dependents: list of profiles that depend on this profile

```yaml
'100':
  totalProfiles: 4
  profiles:
  - kind: ClusterProfile
    namespace: ''
    name: deploy-kyverno
    dependencies: []
    dependents:
    - kind: ClusterProfile
      name: prometheus-grafana
      apiVersion: config.projectsveltos.io/v1beta1
  - kind: ClusterProfile
    namespace: ''
    name: nginx
    dependencies: []
    dependents: []
  - kind: ClusterProfile
    namespace: ''
    name: prometheus-grafana
    dependencies:
    - kind: ClusterProfile
      name: deploy-kyverno
      apiVersion: config.projectsveltos.io/v1beta1
    dependents: []
  - kind: Profile
    namespace: coke
    name: deploy-cert-manager
    dependencies: []
    dependents: []
'200':
  totalProfiles: 1
  profiles:
  - kind: ClusterProfile
    namespace: ''
    name: external-dns
    dependencies: []
    dependents: []
```

### Get a profile instance

```/profile?namespace=<profile namespace>&name=<profile name>&profile_kind=<profile kind>```

Kind can either be:
- ClusterProfile
- Profile

ClusterProfiles are cluster wide resources. Profiles are namespaced resources. So namespace is *only* required for Profile.

Response contains:

- Kind: kind of the profile (ClusterProfile vs Profile)
- Namespace: namespace of the profile (empty for ClusterProfiles)
- Name: name of the profile
- Dependencies: list of profiles the profile depends on
- Dependents: list of profiles that depend on this profile
- Spec: profile's spec
- MatchingClusters: list of clusters matching this profile. This list contains *only* the clusters users has permission for. For each cluster, status of each feature (helm charts, raw yaml/json, kustomize)
So if both coke and pepsi clusters are matching a profile, coke admin will only see coke clusters and pepsi admin will only
see pepsi clusters. Platform admin will see both in the response.

```yaml
matchingClusters:
- cluster:
    kind: Cluster
    namespace: default
    name: clusterapi-workload
    apiVersion: cluster.x-k8s.io/v1beta1
  clusterFeatureSummaries:
  - featureID: Resources
    status: Provisioned
  - featureID: Helm
    status: FailedNonRetriable
    failureMessage: 'cannot manage chart kyverno/kyverno-latest. ClusterSummary deploy-kyverno-capi-clusterapi-workload
      managing it.'
spec:
  clusterSelector:
    matchLabels:
      env: fv
  syncMode: Continuous
  tier: 100
  stopMatchingBehavior: WithdrawPolicies
  dependsOn:
  - deploy-kyverno
  policyRefs:
  - namespace: default
    name: disallow-latest-tag
    kind: ConfigMap
    deploymentType: Remote
  - namespace: default
    name: disallow-empty-ingress
    kind: ConfigMap
    deploymentType: Remote
  helmCharts:
  - repositoryURL: https://kyverno.github.io/kyverno/
    repositoryName: kyverno
    chartName: kyverno/kyverno
    chartVersion: v3.2.6
    releaseName: kyverno-latest
    releaseNamespace: kyverno
    helmChartAction: Install
```

### Get DryRun Changes for a Profile+Cluster

```/dryRunChanges?profile_kind=<kind>&profile_name=<name>&namespace=<cluster-namespace>&name=<cluster-name>&type=<cluster-type>```

Returns the simulated changes (diff) that a DryRun profile would apply to a specific cluster, based on the ClusterReport generated by the controller.

Required query parameters:

- `profile_kind` => kind of the profile: `ClusterProfile` or `Profile`
- `profile_name` => name of the profile
- `namespace` => namespace of the target cluster
- `name` => name of the target cluster
- `type` => cluster type: __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

Optional query parameters:

- `profile_namespace` => namespace of the profile (required when `profile_kind` is `Profile`)

For instance:

```
http://localhost:9000/dryRunChanges?profile_kind=ClusterProfile&profile_name=deploy-kyverno&namespace=default&name=clusterapi-workload&type=capi
```

returns

```json
{
  "profileName": "deploy-kyverno",
  "profileKind": "ClusterProfile",
  "hasChanges": true,
  "helmReleaseChanges": [
    {
      "releaseName": "kyverno-latest",
      "releaseNamespace": "kyverno",
      "chartVersion": "v3.2.6",
      "action": "Upgrade",
      "message": "current version: v3.1.4"
    }
  ],
  "resourceChanges": [
    {
      "name": "disallow-latest-tag",
      "namespace": "default",
      "kind": "ConfigMap",
      "version": "v1",
      "action": "Create"
    }
  ]
}
```

When the controller has not yet generated a ClusterReport for the profile+cluster pair (e.g. the profile was just created), `reportMissing` is set to `true`:

```json
{
  "profileName": "deploy-kyverno",
  "profileKind": "ClusterProfile",
  "hasChanges": false,
  "reportMissing": true
}
```

### MCP-backed endpoints

The endpoints below delegate to the `mcp-server` (deployed as `mcp-server.projectsveltos` in the management cluster) to analyze deployment state using the Sveltos MCP tools. If `mcp-server` is not deployed, or cannot be reached, these endpoints return `503 Service Unavailable` instead of a result.

#### Check Sveltos Installation

```/installation```

Verifies that the Sveltos components are correctly installed. No query parameters are required.

```
http://localhost:9000/installation
```

returns

```json
{
  "is_correctly_installed": true,
  "details": []
}
```

#### Debug Profile Deployment on a Cluster

```/debugProfileCluster?namespace=<cluster-namespace>&clusterName=<cluster-name>&clusterType=<cluster-type>&profileName=<profile-name>&profileKind=<profile-kind>```

Analyzes why a specific ClusterProfile/Profile is failing to deploy on a specific cluster, and returns the causes.

Required query parameters:

- `namespace` => namespace of the target cluster
- `clusterName` => name of the target cluster
- `clusterType` => cluster type: __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters
- `profileName` => name of the profile
- `profileKind` => kind of the profile: `ClusterProfile` or `Profile`

For instance:

```
http://localhost:9000/debugProfileCluster?namespace=default&clusterName=clusterapi-workload&clusterType=capi&profileName=deploy-kyverno&profileKind=ClusterProfile
```

returns

```json
{
  "profileName": "deploy-kyverno",
  "profileKind": "ClusterProfile",
  "isSuccessful": false,
  "causes": [
    "cannot manage chart kyverno/kyverno-latest. ClusterSummary deploy-kyverno-capi-clusterapi-workload managing it."
  ]
}
```

#### Debug All Deployments on a Cluster

```/debugCluster?namespace=<cluster-namespace>&name=<cluster-name>&type=<cluster-type>```

Analyzes every profile deployed on a cluster and returns the ones currently failing.

Required query parameters:

- `namespace` => namespace of the target cluster
- `name` => name of the target cluster
- `type` => cluster type: __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

For instance:

```
http://localhost:9000/debugCluster?namespace=default&name=clusterapi-workload&type=capi
```

returns

```json
{
  "failedProfiles": [
    {
      "profileName": "deploy-kyverno",
      "profileKind": "ClusterProfile",
      "isSuccessful": false,
      "causes": [
        "cannot manage chart kyverno/kyverno-latest. ClusterSummary deploy-kyverno-capi-clusterapi-workload managing it."
      ]
    }
  ]
}
```

#### Analyze EventTrigger Pipeline

```/analyzeEventPipeline?namespace=<cluster-namespace>&name=<cluster-name>&type=<cluster-type>&event_name=<eventTrigger-name>```

Traces the full deployment pipeline for an EventTrigger against a cluster and returns any issues detected.

Required query parameters:

- `namespace` => namespace of the target cluster
- `name` => name of the target cluster
- `type` => cluster type: __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters
- `event_name` => name of the EventTrigger

For instance:

```
http://localhost:9000/analyzeEventPipeline?namespace=default&name=clusterapi-workload&type=capi&event_name=service-network-policy
```

returns

```json
[]
```

#### Analyze Classifier Pipeline

```/analyzeClassifierPipeline?namespace=<cluster-namespace>&name=<cluster-name>&type=<cluster-type>&classifier_name=<classifier-name>```

Traces the full deployment pipeline for a Classifier/ManagementClusterClassifier against a cluster and returns any issues detected.

Required query parameters:

- `namespace` => namespace of the target cluster
- `name` => name of the target cluster
- `type` => cluster type: __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters
- `classifier_name` => name of the Classifier/ManagementClusterClassifier

For instance:

```
http://localhost:9000/analyzeClassifierPipeline?namespace=default&name=clusterapi-workload&type=capi&classifier_name=default-classifier
```

returns

```json
[]
```

### Get Sveltos Stats

```/stats```

Returns counts of Sveltos resources accessible to the requesting user. No query parameters are required.

Response fields:

- `capiClusters` — total number of accessible ClusterAPI powered clusters
- `notReadyCAPIClusters` — number of CAPI clusters whose control plane is not yet initialized
- `sveltosClusters` — total number of accessible SveltosClusters
- `notReadySveltosClusters` — number of SveltosClusters that are not ready
- `pullModeClusters` — number of SveltosClusters running in pull mode (agent-based)
- `clusterProfiles` — number of accessible ClusterProfiles
- `profiles` — number of accessible Profiles
- `clusterSummaries` — number of accessible ClusterSummaries (one per profile+cluster pair)
- `eventTriggers` — number of accessible EventTriggers
- `classifiers` — number of accessible Classifiers
- `managementClusterClassifiers` — number of accessible ManagementClusterClassifiers

Each count reflects only the resources the authenticated user has permission to view.

```
http://localhost:9000/stats
```

returns

```json
{"capiClusters":1,"notReadyCAPIClusters":0,"sveltosClusters":1,"notReadySveltosClusters":0,"pullModeClusters":0,"clusterProfiles":12,"profiles":0,"clusterSummaries":11,"eventTriggers":1,"classifiers":1,"managementClusterClassifiers":1}
```

### Get list of EventTriggers

```/events```

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of Kubernetes resources the API will return

. ```skip=<int>``` to specify from which Kubernetes resources to start (Kubernetes resources are ordered by lastAppliedTime)

```json
{"totalEvents":1,"eventTriggers":[{"name":"service-network-policy","matchingClusters":1}]}%
```

### Get EventTrigger Details

```event?name=<eventTrigger name>```

Response contains:

- Name: name of the eventTrigger
- clusterSelector: eventTrigger's clusterSelector
- referenced EventSource
- MatchingClusters: list of clusters matching this profile. This list contains *only* the clusters users has permission for. For each cluster, `matchingResourcesCount` is the number of resources matching the event. To list those resources use [/eventResources](#get-the-resources-matching-an-eventtrigger-in-a-cluster)

```json
{"eventTriggerName":"service-network-policy","clusterSelector":{"matchLabels":{"env":"fv"}},"eventSource":{"kind":"EventSource","apiVersion":"lib.projectsveltos.io/v1beta1","metadata":{"name":"sveltos-service"},"spec":{"resourceSelectors":[{"group":"","version":"v1","kind":"Service","labelFilters":[{"key":"sveltos","operation":"Equal","value":"fv"}]}],"collectResources":true}},"clusterEventMatches":[{"clusterNamespace":"default","clusterName":"clusterapi-workload","clusterKind":"Cluster","labels":{"cluster.x-k8s.io/cluster-name":"clusterapi-workload","env":"fv","sveltos-agent":"present","topology.cluster.x-k8s.io/owned":""},"version":"v1.35.0","ready":true,"paused":true,"failureMessage":null,"matchingResourcesCount":1}]}
```

### Get the resources matching an EventTrigger in a cluster

```/eventResources?event_name=<eventTrigger name>&namespace=<cluster-namespace>&name=<cluster-name>&type=<cluster-type>```

where cluster type can either be __capi__ for ClusterAPI powered clusters or __sveltos__ for SveltosClusters

Returns the resources of the cluster matching the EventSource of the EventTrigger. The user needs permission to get both the EventTrigger and the cluster. Resources are ordered by group, kind, namespace and name.

It is also possible to filter by:

1. `resource_kind` => only resources whose kind contains the specified string
2. `resource_namespace` => only resources in a namespace whose name contains the specified string
3. `resource_name` => only resources whose name contains the specified string

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of resources the API will return

. ```skip=<int>``` to specify from which resource to start

`totalResources` is the number of resources matching the filters, before pagination.

```json
{"totalResources":1,"resources":[{"name":"my-service","namespace":"default","group":"","kind":"Service","version":"","profileNames":null}]}
```

### Get list of Classifiers

```/classifiers```

Returns a summary of all Classifier and ManagementClusterClassifier instances the user can access.

It is possible to filter by cluster:

. ```cluster_namespace=<string>``` => returns only classifiers currently matching a cluster in this namespace

. ```cluster_name=<string>``` => returns only classifiers currently matching a cluster with this name

. ```cluster_type=<Capi|Sveltos>``` => returns only classifiers currently matching a cluster of this type

When a cluster filter is set, the list is narrowed to instances currently matching that cluster, but each entry's `matchingClusterCount` still reflects the instance's total match count across all clusters, not just the filtered one.

This API supports pagination. Use:

. ```limit=<int>``` to specify the number of classifiers the API will return

. ```skip=<int>``` to specify from which classifier to start (classifiers are ordered by name, then type)

For instance:

```
http://localhost:9000/classifiers
```

returns

```json
{"totalClassifiers":2,"classifiers":[{"name":"default-classifier","type":"Classifier","labelCount":1,"matchingClusterCount":2},{"name":"tag-production-clusters","type":"ManagementClusterClassifier","labelCount":2,"matchingClusterCount":1}]}
```

### Get Classifier Details

```/classifier?name=<classifier name>&type=<Classifier|ManagementClusterClassifier>```

Response contains:

- Name: name of the Classifier/ManagementClusterClassifier
- Type: `Classifier` or `ManagementClusterClassifier`
- Spec fields specific to the type: resource selectors, aggregated classification and kubernetes version constraints for `Classifier`; match resources and classification Lua for `ManagementClusterClassifier`
- ClassifierLabels: the labels this instance is configured to add to matching clusters
- MatchingClusters: clusters currently matching this instance. For each cluster: the labels it currently owns there (joined from the corresponding ClassifierReport/ManagementClusterClassifierReport), and any labels this instance would like to manage but currently cannot because a different Classifier or ManagementClusterClassifier already owns them

For instance:

```
http://localhost:9000/classifier?name=default-classifier&type=Classifier
```

returns

```json
{"name":"default-classifier","type":"Classifier","classifierLabels":[{"key":"sveltos-agent","value":"present"}],"matchingClusters":[{"clusterNamespace":"default","clusterName":"clusterapi-workload","clusterType":"Capi","managedLabels":[{"key":"sveltos-agent","value":"present"}]},{"clusterNamespace":"mgmt","clusterName":"mgmt","clusterType":"Sveltos","managedLabels":[{"key":"sveltos-agent","value":"present"}]}]}
```

For a ManagementClusterClassifier:

```
http://localhost:9000/classifier?name=tag-production-clusters&type=ManagementClusterClassifier
```

returns

```json
{"name":"tag-production-clusters","type":"ManagementClusterClassifier","matchResources":[{"group":"","version":"v1","kind":"ConfigMap","namespace":"projectsveltos","selector":{"matchLabels":{"sveltos.io/env":"production"}}}],"classificationLua":"function evaluate(resources)\n  local result = {}\n  for _, cm in ipairs(resources) do\n    local ns = cm.data.clusterNamespace\n    local name = cm.data.clusterName\n    if ns ~= nil and name ~= nil then\n      table.insert(result, {namespace=ns, name=name, kind=\"Cluster\"})\n    end\n  end\n  return result\nend\n","classifierLabels":[{"key":"env","value":"fv"},{"key":"cost-centre","value":"platform"}],"matchingClusters":[{"clusterNamespace":"default","clusterName":"clusterapi-workload","clusterType":"Capi","managedLabels":[{"key":"env","value":"fv"},{"key":"cost-centre","value":"platform"}]}]}
```

### Get list of ClusterPromotions

```/promotions```

Returns a summary of all ClusterPromotion instances the user can access. A user who cannot list ClusterPromotions sees only the ones they can get.

It is possible to filter by name:

. ```name=<string>``` => returns only ClusterPromotions whose name contains the specified string (case insensitive)

ClusterPromotions are ordered by name.

For each ClusterPromotion the response contains:

- name: name of the ClusterPromotion
- deployed: what the ClusterPromotion deploys, as the number of `helmCharts`, `policyRefs` and `kustomizationRefs` in its profile spec
- currentStageName: the stage the promotion is processing
- lastPromotionTime: when the promotion last started
- stages: for each stage, in order:
  - name: name of the stage
  - trigger: how the pipeline moves past this stage (`manual` or `auto`). Empty for the last stage
  - maxFailedClusters: number of clusters of the stage allowed to fail. When the stage sets a percentage, it is already resolved
  - waitForPausedClusters: whether the stage waits for the paused clusters it selects
  - clusterProfileName: name of the ClusterProfile deployed for the stage. It exists only once the pipeline reaches the stage
  - clusterCounts: number of `matching` clusters of the stage and how many of them are `provisioned`, `provisioning`, `pending` and `failed`. Not set until the stage is reached
  - failedNonRetriable: how many of the failed clusters Sveltos does not retry any more. The other failed clusters keep being retried. Not set when no cluster failed
  - currentStatusDescription, failureMessage, lastSuccessfulAppliedTime: what the ClusterPromotion controller reports about the stage

When the ClusterPromotion controller does not report `clusterCounts`, they are worked out from the ClusterProfile of the stage and the status of its ClusterSummaries. When it does, its counts are returned. The counts cover all the clusters the stage selects, whatever the user can access. The clusters of a stage are returned by `/profile`, which shows only the clusters the user can access.

For instance:

```
http://localhost:9000/promotions
```

returns

```json
{"totalPromotions":1,"promotions":[{"name":"order-rollout","deployed":{"helmCharts":2,"policyRefs":1,"kustomizationRefs":0},"currentStageName":"qa","lastPromotionTime":"2026-12-07T19:36:10Z","stages":[{"name":"qa","trigger":"auto","maxFailedClusters":0,"waitForPausedClusters":true,"clusterProfileName":"order-rollout-qa","clusterCounts":{"matching":2,"provisioned":1,"provisioning":1,"pending":0,"failed":0},"currentStatusDescription":"Clusters are being provisioned (2026-12-07T19:37:02Z)"},{"name":"staging","trigger":"manual","maxFailedClusters":0,"waitForPausedClusters":true,"clusterProfileName":"order-rollout-staging"},{"name":"production","maxFailedClusters":0,"waitForPausedClusters":true,"clusterProfileName":"order-rollout-production"}]}]}
```

### Get ClusterPromotion Details

```/promotion?name=<ClusterPromotion name>```

Returns the same fields as one entry of `/promotions`, plus:

- profileSpec: the profile spec the ClusterPromotion deploys. It is the same for every stage. Any of its fields can be a template, resolved for each cluster, so it is returned as written
- stages: for each stage, also its `clusterSelector` and its trigger as set in the ClusterPromotion (`triggerSpec`, with the delay and, for a manual trigger, whether it is approved)

The lists of clusters are not returned. Use `/profile` with the `clusterProfileName` of a stage to get them.

The API returns `404` if the ClusterPromotion does not exist, and `403` if the user cannot get it.

For instance:

```
http://localhost:9000/promotion?name=order-rollout
```

returns

```json
{"name":"order-rollout","deployed":{"helmCharts":2,"policyRefs":1,"kustomizationRefs":0},"currentStageName":"qa","lastPromotionTime":"2026-12-07T19:36:10Z","profileSpec":{"syncMode":"Continuous","helmCharts":[{"repositoryURL":"https://stefanprodan.github.io/podinfo","repositoryName":"podinfo","chartName":"podinfo/podinfo","chartVersion":"6.7.1","releaseName":"podinfo-order","releaseNamespace":"podinfo-order","helmChartAction":"Install"},{"repositoryURL":"https://helm.github.io/examples","repositoryName":"examples","chartName":"examples/hello-world","chartVersion":"0.1.0","releaseName":"hello-order","releaseNamespace":"hello-order","helmChartAction":"Install"}],"policyRefs":[{"namespace":"default","name":"order-config","kind":"ConfigMap"}]},"stages":[{"name":"qa","trigger":"auto","maxFailedClusters":0,"waitForPausedClusters":true,"clusterProfileName":"order-rollout-qa","clusterCounts":{"matching":2,"provisioned":1,"provisioning":1,"pending":0,"failed":0},"clusterSelector":{"matchLabels":{"env":"qa"}},"triggerSpec":{"auto":{"delay":"1m0s"}}},{"name":"staging","trigger":"manual","maxFailedClusters":0,"waitForPausedClusters":true,"clusterProfileName":"order-rollout-staging","clusterSelector":{"matchLabels":{"env":"staging"}},"triggerSpec":{"manual":{}}},{"name":"production","maxFailedClusters":0,"waitForPausedClusters":true,"clusterProfileName":"order-rollout-production","clusterSelector":{"matchLabels":{"env":"production"}}}]}
```

### How to get token

First, create a service account in the desired namespace:

```
kubectl create sa <user> -n <namespace>
```

Give the service account permissions to access the Calico Enterprise Manager UI, and a Calico Enterprise cluster role:

```
kubectl create clusterrolebinding <binding_name> --clusterrole <role_name> --serviceaccount <namespace>:<service_account>
```

where:

- **binding_name** is a descriptive name for the rolebinding.
- **role_name** is one of the default cluster roles (or a custom cluster role) specifying permissions.
- **namespace** is the service account's namespace.
- **service_account** is the service account that the permissions are being associated with.

Next, create a bearer token for the service account. Using the running example of a service account named, sveltos in the _default_ namespace:

```
kubectl create token sveltos --duration=24h
```

it should print somthing like

```
eyJhbGciOiJSUzI1NiIsImtpZCI6IkVsYW8zRU9BMWw3UTZ2QUpjNGFRLXljcTU4M1NhaXBZd1ZNWXJySkVtMTAifQ.eyJhdWQiOlsiaHR0cHM6Ly9rdWJlcm5ldGVzLmRlZmF1bHQuc3ZjLmNsdXN0ZXIubG9jYWwiXSwiZXhwIjoxNzI4NzE3NjA0LCJpYXQiOjE3Mjg2MzEyMDQsImlzcyI6Imh0dHBzOi8va3ViZXJuZXRlcy5kZWZhdWx0LnN2Yy5jbHVzdGVyLmxvY2FsIiwianRpIjoiZmQ1OWU4OTctODZlNS00MDQ4LWEwZjAtMDMxYjM5MjVlYjQwIiwia3ViZXJuZXRlcy5pbyI6eyJuYW1lc3BhY2UiOiJwbGF0Zm9ybSIsInNlcnZpY2VhY2NvdW50Ijp7Im5hbWUiOiJtZ2lhbmx1YyIsInVpZCI6ImJjZWUwZDEwLWM2MTQtNDIzNi1iNmZmLTAyYWU2M2M1MjcxZiJ9fSwibmJmIjoxNzI4NjMxMjA0LCJzdWIiOiJzeXN0ZW06c2VydmljZWFjY291bnQ6cGxhdGZvcm06bWdpYW5sdWMifQ.JlEN38Whyb4mlNsWkC4RAQ82dVUJmWvmdvar7VVxEw2SUgoQthQQPsV-l28bGYpuQspFlsdaO2JRdhm6MGctlMJziweHHm3PNv_RBnFMPRQ01y7ciaRZXE7HEB3sAndvBEQKNWyo4wmmyRnEE2tR79ICQRTLmuWO17MjRIZFChXMHsCsam5OsuE6mE1fj3RSUSbvfRbQwrsTcWOrnYxzquyNVyJyOKxQ97Nm175rez5x9EflHPwueYu5FmNgz3cxMsdkHwkrMnhMqMyNN8WBqKUrju-gPJ9GB-cOcrR_38JyeQBPXYTo9J0tueIWEyaiwKvmPqAsnyHKPT5p-7hFCQ
```

## Contributing

❤️ Your contributions are always welcome! If you want to contribute, have questions, noticed any bug or want to get the latest project news, you can connect with us in the following ways:

1. Open a bug/feature enhancement on github [![contributions welcome](https://img.shields.io/badge/contributions-welcome-brightgreen.svg?style=flat)](https://github.com/projectsveltos/sveltos-manager/issues)
2. Chat with us on the Slack in the #projectsveltos channel [![Slack](https://img.shields.io/badge/join%20slack-%23projectsveltos-brighteen)](https://join.slack.com/t/projectsveltos/shared_invite/zt-1hraownbr-W8NTs6LTimxLPB8Erj8Q6Q)
3. [Contact Us](mailto:support@projectsveltos.io)

## License

Copyright 2022.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
