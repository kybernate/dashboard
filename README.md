# Kybernate Dashboard

[kybernate.io](https://kybernate.io) · [Apache 2.0](LICENSE) · by [CloudCourse GmbH](https://cloudcourse.de)

A web dashboard for [Kybernate](https://github.com/kybernate/kybernate): the GPUs of every node with their memory, their interconnect and the pods holding them, and the reservations of the Kybernate GPU pool.

- **Inventory:** every GPU node with model, VRAM, driver and an NVLink/PCIe topology view and matrix
- **Allocations and leases:** which pod holds which GPU, and which Kybernate workload has leased which pool GPU
- **Workloads:** every Kybernate workload with its temperature, hot on its GPUs, warm in host memory or cold on the node's disk, and buttons to suspend it, write it to disk and resume it
- **Memory and disk:** per node, how much of the host memory suspended workloads take and how much of the disk the images take, next to other use, free space and the node's budgets; every image with its size, page cache share, owner and age
- **Models:** a view of all models of Kybernate's gateway with their temperature, nodes, replicas, standbys and queue, also at zero replicas. Per node it shows the model's image and how the next replica would start there and how fast: from a standby, the page cache, disk or after a build. The learned demand over the week and the start times per node.
- **Registry and migration:** per node its profile and the other nodes that share it, the recent pushes to and fetches from the registry, whether a model's image was built on the node or fetched, and a button to export a stateful workload so that a new pod continues it
- **Model actions:** wake a model, end a replica or all idle ones, build the image on a node, and change the replicas, standbys and nodes of a model. The actions go to the Kubernetes API with your identity; models and GPU nodes that Argo CD or Flux manage are shown read-only.
- **Reservations:** reserve GPUs for Kybernate or return them to regular pods. A GPU held by a pod can be reserved as well and joins the pool once the pod has ended.
- **Live and clear:** every change in the cluster shows within a second. Nodes that need attention, for example because another device plugin still runs there, are marked with a hint how to fix it.
- **Your identity:** sign in with a Kubernetes bearer token. Kubernetes RBAC decides what you can see and change. The dashboard has no credentials of its own.
- **English and German**, following the language of the browser.

## Documentation

- [Website: kybernate.io](https://kybernate.io), with an interactive demo of this dashboard
- [Installing the dashboard](docs/install.md)
- [Development](docs/development.md)
- [Releasing](docs/releasing.md)
- [Acceptance of phase 3](docs/acceptance.md)

## Status

Phases 3 to 9 of the [Kybernate roadmap](https://github.com/kybernate/kybernate/blob/main/ROADMAP.md): inventory, reservation, leases, the warm tier, the disk tier, the models of the gateway on several nodes, the model view with its actions, sign-in through OIDC and an authenticating proxy, and the registry with the migration of stateful workloads.

## Authors

<a href="https://cloudcourse.de">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/cloudcourse-logo-dark.svg">
    <img src="docs/assets/cloudcourse-logo.svg" alt="CloudCourse GmbH" height="64">
  </picture>
</a>

The Kybernate Dashboard is developed by **Andre Lohmann** ([lohmann.andre@gmail.com](mailto:lohmann.andre@gmail.com)) and **[CloudCourse GmbH](https://cloudcourse.de)**.

## License

Open source under the [Apache License 2.0](LICENSE).
Copyright 2026 Andre Lohmann and CloudCourse GmbH, see [NOTICE](NOTICE).
