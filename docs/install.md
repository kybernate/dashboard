# Installing the dashboard

The dashboard is installed with its own Helm chart, published as an OCI artifact on GitHub Container Registry like the image. Both are public.

| Artifact | Location |
| --- | --- |
| Helm chart | `oci://ghcr.io/kybernate/charts/dashboard` |
| Image | `ghcr.io/kybernate/dashboard` |

### Verify the signatures

The image and the chart are signed with [cosign](https://docs.sigstore.dev/cosign/) by the workflow that builds them, from the first release after 0.10.0 on. To check that they come from this repository:

```bash
for artifact in dashboard charts/dashboard; do
  cosign verify "ghcr.io/kybernate/$artifact:<version>" \
    --certificate-identity-regexp '^https://github\.com/kybernate/dashboard/\.github/workflows/ci\.yaml@refs/(heads/main|tags/v.+)$' \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com
done
```

## Requirements

- Kybernate is installed, see [Installing Kybernate](https://github.com/kybernate/kybernate/blob/main/docs/install/kybernate.md). The dashboard shows its `GPUNode` resources and uses its ClusterRoles `kybernate-viewer` and `kybernate-editor`.

## How it works

- **Sign-in with a bearer token:** Users sign in with a Kubernetes bearer token, as in the Kubernetes Dashboard. The dashboard forwards every request with this token to the API server, so Kubernetes RBAC decides what each user sees and changes.
- **No credentials of its own:** The dashboard has no permissions of its own. Its pod gets no ServiceAccount token, only the CA of the API server from the ConfigMap `kube-root-ca.crt`, which Kubernetes creates in every namespace.
- **Token storage:** The token is kept in an HttpOnly cookie with `SameSite=Strict`, so scripts in the page cannot read it. Requests that change something also need a header that other origins cannot send.
- **Session end:** The session ends when the browser is closed, when the user signs out or when the token expires.

| Role | Can |
| --- | --- |
| `kybernate-viewer`, or the built-in `view` | see the GPU inventory, the reservations and the workloads |
| `kybernate-editor`, or the built-in `edit` | also reserve GPUs for Kybernate and release them, and suspend, write to disk and resume workloads |

## 1. Install

With the Helm CLI, for example on kubeadm:

```bash
helm install dashboard oci://ghcr.io/kybernate/charts/dashboard \
  --namespace kybernate-system --set clusterName=<name>
```

With the Helm controller of K3s or RKE2:

```bash
cat <<'EOF' | kubectl apply -f -
apiVersion: helm.cattle.io/v1
kind: HelmChart
metadata:
  name: dashboard
  namespace: kube-system
spec:
  chart: oci://ghcr.io/kybernate/charts/dashboard
  targetNamespace: kybernate-system
  valuesContent: |-
    clusterName: <name>
EOF
```

## 2. Open the dashboard

Through a port forward:

```bash
kubectl -n kybernate-system port-forward service/dashboard 8080:80
```

Then open <http://localhost:8080>.

To reach it without a port forward, enable the Ingress. **Use TLS**, because the browser sends the user's token with every request:

```yaml
ingress:
  enabled: true
  className: traefik    # bundled with K3s and RKE2; on kubeadm, your ingress controller
  host: gpu.example.com
  tlsSecretName: gpu-example-com-tls
```

## 3. Get a token

A ServiceAccount that may reserve GPUs, with a token valid for 8 hours:

```bash
kubectl -n kybernate-system create serviceaccount gpu-admin
kubectl create clusterrolebinding gpu-admin \
  --clusterrole=kybernate-editor --serviceaccount=kybernate-system:gpu-admin
kubectl -n kybernate-system create token gpu-admin --duration=8h
```

For read-only access, bind `kybernate-viewer` instead. Any other token the API server accepts works as well, for example the token of a user from a static token file.

## 4. Sign in through OIDC (optional)

The dashboard can sign users in with the identity provider of your organisation, for example Keycloak, Dex, Entra ID or Google. It then hands the user's ID token to the API server, which must trust the same issuer:

1. **Register the dashboard as a client** at the provider, with the redirect URL `https://<dashboard>/api/oidc/callback` and the scopes `openid profile email groups offline_access` (`offline_access` gives refresh tokens, so users stay signed in).
2. **Let the API server trust the provider.** With K3s, on every server node in `/etc/rancher/k3s/config.yaml`, then restart K3s one server after the other. With RKE2 the same in `/etc/rancher/rke2/config.yaml`, then restart `rke2-server`:

   ```yaml
   kube-apiserver-arg:
     - oidc-issuer-url=https://login.example.com
     - oidc-client-id=kybernate-dashboard
     - oidc-username-claim=email
     - oidc-groups-claim=groups
     - oidc-username-prefix=oidc:
     - oidc-groups-prefix=oidc:
     # - oidc-ca-file=/etc/rancher/k3s/oidc-ca.crt   # for a provider with a private CA
   ```

   With kubeadm, add the same flags on every control plane node to `/etc/kubernetes/manifests/kube-apiserver.yaml`, as `--oidc-issuer-url=…` and so on; the kubelet restarts the API server by itself. A CA file must lie under `/etc/kubernetes/pki`, which is mounted into the API server. Add the flags to `apiServer.extraArgs` in the ConfigMap `kubeadm-config` of `kube-system` as well, so that `kubeadm upgrade` keeps them; a new cluster sets them there in its `ClusterConfiguration`.

   Instead of the flags, a structured `AuthenticationConfiguration` works as well.
3. **Grant roles** to the users or groups of the provider, with the prefix:

   ```bash
   kubectl create clusterrolebinding oidc-gpu-editors --clusterrole=kybernate-editor --group=oidc:gpu-editors
   ```

4. **Turn it on in the chart:**

   ```bash
   kubectl -n kybernate-system create secret generic dashboard-oidc --from-literal=client-secret=<secret>
   ```

   ```yaml
   auth:
     token: true                     # keep the token sign-in as well, or turn it off
     oidc:
       enabled: true
       issuerURL: https://login.example.com
       clientID: kybernate-dashboard
       clientSecretName: dashboard-oidc
       redirectURL: https://dashboard.example.com/api/oidc/callback
       # caConfigMap: oidc-ca        # ConfigMap with ca.crt for a private CA
   ```

The sign-in page then shows *Sign in with your organisation*. The tokens of a session live encrypted in HttpOnly cookies; the key comes from the Secret `<release>-dashboard-session`, which the chart creates once and keeps. A session lasts up to 12 hours from the sign-in on. Within them, the dashboard renews expired ID tokens with the refresh token; after them, users sign in again. A browser is signed in with one method at a time: signing in with a token ends the OIDC session, and the other way round. The sign-in page names only the kind of a failure, the log of the dashboard has the details.

## 5. Behind an authenticating proxy (optional)

If a proxy such as oauth2-proxy signs users in before they reach the dashboard, the dashboard can take the user from its headers and act for them through Kubernetes impersonation:

```yaml
auth:
  token: false
  proxy:
    enabled: true
    userHeader: X-Forwarded-User      # oauth2-proxy: --pass-user-headers
    groupsHeader: X-Forwarded-Groups
    secretName: dashboard-proxy        # the proxy sends the key secret in X-Kybernate-Proxy-Secret
    trustedCIDRs: []                   # optional in addition: the addresses the proxy sends from
    networkPolicy:
      enabled: true                    # only the proxy reaches the dashboard
      from:
        - namespaceSelector:
            matchLabels: {kubernetes.io/metadata.name: auth}
          podSelector:
            matchLabels: {app.kubernetes.io/name: oauth2-proxy}
```

The chart then gives the dashboard a ServiceAccount that may impersonate every user and group. **Whoever can send the headers to the dashboard can act as anyone.** The dashboard therefore needs the shared secret from the proxy with every request, and the chart refuses to install without it. A pod network in `trustedCIDRs` is no protection on its own: every other pod of the cluster sends from it as well. Only a proxy in the dashboard's own pod may do without the secret, with nothing but loopback addresses (`127.0.0.1`) in `trustedCIDRs`. Turn on the NetworkPolicy, or make sure otherwise that only the proxy reaches the dashboard, and do not expose the dashboard's Service directly. The dashboard never acts for users or groups of Kubernetes itself, those starting with `system:`.

## Using the dashboard

| Area | Content |
| --- | --- |
| **Header** | GPUs and VRAM in the Kybernate pool, pending reservations, GPUs held by pods, number of GPU nodes, and the number of nodes that need attention. **Live** shows that changes arrive at once. |
| **Nodes** | Every GPU node with its GPUs, its interconnect and a bar per GPU: navy in the pool, orange pending, grey held by a pod. A red dot marks a node that needs attention. |
| **Topology and matrix** | How the GPUs are connected: NVLink, PCIe switch, CPU host bridge or across CPU sockets. The matrix follows `nvidia-smi topo -m`. |
| **GPU cards** | Model, VRAM, the pod holding the GPU or the Kybernate workload that leased it, and the switch to reserve it. A GPU held by a pod can be reserved as well; it joins the pool once the pod has ended. |
| **Problems** | Above the topology, with a hint how to fix them: the node agent has not reported or its inventory is older than 3 minutes, the inventory failed, another device plugin such as NVIDIA's serves `nvidia.com/gpu` on the node, the CDI specification lacks GPUs, or a GPU has MIG enabled. They come from the conditions of the `GPUNode`. |
| **Models** | The tab *Models* lists every model of Kybernate's gateway with its temperature, replicas, standbys and queue, also at zero replicas. Its details show per node the image and how the next replica would start there and how fast, the fastest node marked; the pods; the settings; the demand over the week and the start times per node; and the pod template. Editors wake a model, end a replica or all idle ones, build the image on a node and change `minReplicas`, `maxReplicas`, `minStandby`, `maxStandby` and the nodes. Saving writes only the changed settings and is refused if someone else changed them meanwhile. Nodes of the placement that are no GPU nodes at the moment stay listed. Models and GPU nodes managed by Argo CD or Flux, or marked with the annotation `kybernate.io/read-only: "true"`, are read-only; actions stay possible. |
| **Side panel** | Driver, CUDA version, age of the inventory, state of the node agent, the device plugin and CDI, the pods holding GPUs of the node, the host memory of suspended workloads and the images on disk with the node's budgets, if the node runs the disk tier: as bars of the node's host memory and of the file system of the images, Kybernate's part, other use and free space, with the budget as a mark, and every image with its size, its share in the page cache, its owner such as a model and its age, and every Kybernate workload: its phase, node, GPUs, isolation, image and the duration of its last transitions. Red means hot, on its GPUs; orange means warm, in host memory; blue means cold, on the node's disk. Editors suspend a workload, write it to disk and resume it with its buttons, and export it when the node shares its profile: a new pod with `kybernate.io/migrate-from` then continues it, and the card names that pod. An export nobody took can be resumed. |
| **Profile and registry** | With a registry, the side panel shows the node's profile (hash, kernel, driver, GPU chips, CPUs) and the other nodes with the same profile, which share images with it, and the recent pushes and fetches. The images say whether they are in the registry or were fetched from it, and the model view shows per node whether its image was built there or fetched. |

The dashboard watches the `GPUNode` resources with the user's token and shows every change within a second, through server-sent events. If a proxy does not let the event stream through, it falls back to refreshing every 5 seconds. Behind an Ingress, the stream needs proxy buffering to be off; the dashboard sends `X-Accel-Buffering: no` for NGINX.

The dashboard speaks English and German. It follows the language of the browser; the button in the header switches it.

## Update

```bash
helm upgrade dashboard oci://ghcr.io/kybernate/charts/dashboard --namespace kybernate-system
```

With the Helm controller of K3s or RKE2, delete the installation job to pick up a new release: `kubectl -n kube-system delete job helm-install-dashboard`.

## Uninstall

```bash
helm uninstall dashboard --namespace kybernate-system
```

With the Helm controller of K3s or RKE2: `kubectl -n kube-system delete helmchart dashboard`. Reservations stay, they belong to the `GPUNode` resources.
