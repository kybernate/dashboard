# Acceptance of phase 3: minimal dashboard

The tests run on any cluster with Kybernate installed, see [Kybernate acceptance](https://github.com/kybernate/kybernate/blob/main/docs/acceptance/README.md), and with the dashboard installed from its chart, as in [Installing the dashboard](install.md). They need a token for a ServiceAccount with the role `kybernate-editor` and one with `kybernate-viewer`. Run the browser tests in a current browser, on a desktop screen and at phone width.

| Test | Procedure | Expected |
| --- | --- | --- |
| Pod without credentials | `kubectl -n <namespace> get pod -l app.kubernetes.io/name=dashboard -o yaml` | no ServiceAccount token volume, only the CA from `kube-root-ca.crt` |
| Invalid token | sign in with a wrong token | rejected with a clear message, no cookie |
| Read-only user | sign in as `kybernate-viewer` | inventory visible, switches disabled; a reservation sent to the API directly is rejected with the message of the API server |
| Editor | sign in as `kybernate-editor` | GPUs can be reserved and released |
| Changes without the request header | `PUT` a reservation without `X-Kybernate-Request: 1` | 403 |
| Security headers | load the page | Content Security Policy without inline code, `X-Frame-Options: DENY`, no CSP violations in the browser console |
| Reserve a held GPU | start a pod requesting `nvidia.com/gpu`, reserve its GPU | the GPU shows *Pending* and joins the pool when the pod ends |
| Release a GPU | switch a reserved GPU off | the GPU shows *Free* |
| Live updates | change `spec.reservedGPUs` of a `GPUNode` with `kubectl` | the dashboard shows the change within a second, without reloading, and the header shows *Live* |
| Problems | serve a socket `nvidia-gpu-<id>.sock` in `/var/lib/kubelet/device-plugins` on a GPU node and restart its node agent | the header counts the node as needing attention, the node shows a hint how to fix it; both disappear when the socket is gone |
| Leases | start a pod with the RuntimeClass `kybernate` requesting `kybernate.io/gpu` | its GPU card shows the lease and the workload, the side panel lists the workload as running |
| Suspend and resume | press *Suspend*, then *Resume* on the workload | the phase changes within seconds without reloading; while suspended the GPU card no longer shows the lease, afterwards it shows it again with the GPU memory in use |
| To disk and back | on a node with Kybernate's disk tier, press *To disk*, then *Resume* | the workload passes *Writing to disk* to *On disk*, shown in the cold colour; the node's side panel lists its image under *Memory and disk*. *Resume* reads it back and it runs again |
| Memory and disk | select a node with Kybernate's disk tier | *Memory and disk* shows bars of the host memory and of the disk of the images with the budget as a mark and the free space; an image built by a model names the model as its owner |
| Read-only workloads | sign in as `kybernate-viewer` | workloads are listed without buttons |
| Language | open the dashboard in a browser set to German, then press the language button | German UI, then English |
| Sign out | press *Sign out* | the cookie is deleted, the sign-in page shows |
| Phone width | open the dashboard at 390 pixels width | no horizontal scrolling, every control reachable |

## Phase 8: model view and actions

```bash
hack/acceptance/phase8.sh <namespace>/<model>
```

The model must exist and have an image on at least one node, for example a model of Kybernate's `hack/acceptance/phase8.sh`. The script creates the ServiceAccounts `kybernate-acc-viewer` and `kybernate-acc-editor` with the roles `kybernate-viewer` and `kybernate-editor` in the model's namespace, signs in with their tokens through the dashboard's API and deletes them at the end. Set `KUBECTL` and `DASHBOARD` (namespace/service) if needed.

| Test | What is checked |
| --- | --- |
| T01 | Both sign in; the session reports `access.models` false for the viewer and true for the editor. |
| T02 | `GET /api/models` lists the model with the readiness of its nodes. |
| T03 | The viewer cannot wake the model (403), the editor can (202), and the gateway records it in `status.lastAction`. Unknown actions get 400, actions without the request header 403. |
| T04 | The viewer cannot change the model (403), the editor can (200); the pod template cannot be changed (400). |
| T05 | With the label `argocd.argoproj.io/instance`, the model shows as managed by Argo CD, changes get 409, actions are still accepted. |
| T06 | The first event of `/api/gpunodes/events` lists the model. |

In the browser, check the model view at a desktop width and at 390 pixels, in English and German: the list with temperature and counts, the nodes with the next start and the fastest node marked, the pods with *End*, the settings (disabled for a viewer and for a GitOps model, with the reason), the weekly demand and the start times per node.

### Sign-in through OIDC and a proxy

These need an identity provider that the API server trusts, see [Sign in through OIDC](install.md#4-sign-in-through-oidc-optional), and are checked by hand:

| Test | Procedure | Expected |
| --- | --- | --- |
| OIDC sign-in | turn on `auth.oidc`, press *Sign in with your organisation* | the provider signs the user in and sends them back; the header shows the user with the prefix of the API server, for example `oidc:alice@example.com`, and the rights follow the roles bound to the user or their groups |
| OIDC renewal | sign in with a provider that issues short-lived ID tokens and refresh tokens, wait until the ID token has expired | the dashboard keeps working without a new sign-in |
| OIDC refused | cancel at the provider | the sign-in page says that the provider refused the sign-in, the log of the dashboard shows the error |
| Proxy | turn on `auth.proxy` with `trustedCIDRs`, send `X-Forwarded-User` and `X-Forwarded-Groups` from an address in it | `/api/session` names that user with those groups, without `system:masters`; actions follow their roles |
| Proxy headers from elsewhere | send the same headers from an address outside `trustedCIDRs`, for example through `kubectl port-forward` | 403 |
| Chart without trust | install with `auth.proxy.enabled` but neither `trustedCIDRs` nor `secretName` | the chart refuses to render |

## Phase 9: registry and migration

Checked by hand in the browser, with Kybernate's registry enabled and after Kybernate's `hack/acceptance/phase9.sh` ran on the cluster:

| Area | Expected |
| --- | --- |
| Side panel of a node | the profile with its hash and the nodes that share it, or that none does; the recent transfers with direction, size, duration and phase |
| Images | `in the registry` for pushed images, `from the registry` for fetched ones |
| Model view | per node `built here` or `from the registry` under the image; the next start `after a fetch` on a node whose profile has an image in the registry |
| Workloads | *Export* on workloads that are no pods of a model, on nodes with a complete profile; an exported workload shows its reference and waits for a pod, or names the pod that took it; *Resume* only while nobody took it |
