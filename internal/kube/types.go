package kube

// The dashboard reads GPUNode resources of the API group kybernate.io as
// unstructured objects and decodes only the fields it shows. It does not
// import the Go types of the kybernate module, so it keeps working with
// older and newer node agents: unknown fields are ignored, missing ones stay
// empty.

// GPUNode describes the GPUs of one Kubernetes node.
type GPUNode struct {
	Name   string        `json:"name"`
	Spec   GPUNodeSpec   `json:"spec"`
	Status GPUNodeStatus `json:"status"`
}

// GPUNodeSpec holds the reservations of a node.
type GPUNodeSpec struct {
	ReservedGPUs []string `json:"reservedGPUs,omitempty"`
}

// GPUNodeStatus is the inventory the node agent publishes.
type GPUNodeStatus struct {
	DriverVersion     string      `json:"driverVersion,omitempty"`
	CUDADriverVersion string      `json:"cudaDriverVersion,omitempty"`
	GPUCount          int32       `json:"gpuCount,omitempty"`
	ReservedCount     int32       `json:"reservedCount,omitempty"`
	PendingCount      int32       `json:"pendingCount,omitempty"`
	LeasedCount       int32       `json:"leasedCount,omitempty"`
	GPUs              []GPU       `json:"gpus,omitempty"`
	LastInventoryTime string      `json:"lastInventoryTime,omitempty"`
	Tiers             *TierUsage  `json:"tiers,omitempty"`
	Images            []DiskImage `json:"images,omitempty"`
	Conditions        []Condition `json:"conditions,omitempty"`
}

// TierUsage is the host memory of suspended workloads and the disk use of
// images on a node, with the node's budgets (0 means no limit).
type TierUsage struct {
	RAMUsedBytes    int64 `json:"ramUsedBytes"`
	RAMBudgetBytes  int64 `json:"ramBudgetBytes,omitempty"`
	DiskUsedBytes   int64 `json:"diskUsedBytes"`
	DiskBudgetBytes int64 `json:"diskBudgetBytes,omitempty"`
	// The host memory of the node and the file system of the images, which
	// newer node agents report; 0 when unknown.
	RAMTotalBytes      int64 `json:"ramTotalBytes,omitempty"`
	RAMAvailableBytes  int64 `json:"ramAvailableBytes,omitempty"`
	DiskCapacityBytes  int64 `json:"diskCapacityBytes,omitempty"`
	DiskAvailableBytes int64 `json:"diskAvailableBytes,omitempty"`
}

// DiskImage is the image of a container on a node's disk.
type DiskImage struct {
	Namespace string `json:"namespace"`
	Pod       string `json:"pod"`
	Container string `json:"container"`
	SizeBytes int64  `json:"sizeBytes"`
	GPUCount  int32  `json:"gpuCount"`
	Kept      bool   `json:"kept,omitempty"`
	// CachedBytes is the part of the image in the page cache.
	CachedBytes int64 `json:"cachedBytes,omitempty"`
	// Owner is the controller of the pod the image was written from, for
	// example a Model.
	Owner        *ImageOwner `json:"owner,omitempty"`
	CreationTime string      `json:"creationTime,omitempty"`
}

// ImageOwner names the controller of the pod an image was written from.
type ImageOwner struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// GPU is one GPU of a node.
type GPU struct {
	Index             int32          `json:"index"`
	UUID              string         `json:"uuid"`
	Name              string         `json:"name"`
	PCIBusID          string         `json:"pciBusID,omitempty"`
	PCIDeviceID       string         `json:"pciDeviceID,omitempty"`
	Architecture      string         `json:"architecture,omitempty"`
	ComputeCapability string         `json:"computeCapability,omitempty"`
	MemoryTotalBytes  int64          `json:"memoryTotalBytes,omitempty"`
	MemoryUsedBytes   int64          `json:"memoryUsedBytes,omitempty"`
	MIGEnabled        bool           `json:"migEnabled,omitempty"`
	Links             []GPULink      `json:"links,omitempty"`
	ProcessCount      int32          `json:"processCount,omitempty"`
	AllocatedTo       []PodReference `json:"allocatedTo,omitempty"`
	State             string         `json:"state,omitempty"`
	LeasedTo          *PodReference  `json:"leasedTo,omitempty"`
}

// GPULink is the connection from one GPU to another GPU of the same node.
type GPULink struct {
	PeerUUID string `json:"peerUUID"`
	Type     string `json:"type"`
	NVLinks  int32  `json:"nvlinks,omitempty"`
	P2P      bool   `json:"p2p,omitempty"`
}

// PodReference names a container a GPU is allocated to.
type PodReference struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Container string `json:"container,omitempty"`
}

// Condition is a status condition of the node agent.
type Condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitempty"`
	Message            string `json:"message,omitempty"`
	LastTransitionTime string `json:"lastTransitionTime,omitempty"`
}

// User is the identity behind a token, as the API server sees it.
type User struct {
	Username string   `json:"username"`
	Groups   []string `json:"groups,omitempty"`
}

// Access tells what the user may do with GPUNode and GPUWorkload resources.
type Access struct {
	List    bool `json:"list"`
	Reserve bool `json:"reserve"`
	// Suspend tells whether the user may suspend and resume workloads.
	Suspend bool `json:"suspend"`
}

// GPUWorkload is a pod with GPUs from the Kybernate pool.
type GPUWorkload struct {
	Namespace string            `json:"namespace"`
	Name      string            `json:"name"`
	Spec      GPUWorkloadSpec   `json:"spec"`
	Status    GPUWorkloadStatus `json:"status"`
}

// GPUWorkloadSpec holds the desired state, Running, Suspended or Disk.
type GPUWorkloadSpec struct {
	State string `json:"state,omitempty"`
}

// GPUWorkloadStatus is what the node agent reports about a workload.
type GPUWorkloadStatus struct {
	Phase              string           `json:"phase,omitempty"`
	NodeName           string           `json:"nodeName,omitempty"`
	Isolation          string           `json:"isolation,omitempty"`
	Containers         []ContainerLease `json:"containers,omitempty"`
	Message            string           `json:"message,omitempty"`
	LastTransitionTime string           `json:"lastTransitionTime,omitempty"`
	LastSuspendSeconds string           `json:"lastSuspendSeconds,omitempty"`
	LastResumeSeconds  string           `json:"lastResumeSeconds,omitempty"`
	Image              string           `json:"image,omitempty"`
	LastParkSeconds    string           `json:"lastParkSeconds,omitempty"`
	LastRestoreSeconds string           `json:"lastRestoreSeconds,omitempty"`
}

// ContainerLease describes the GPUs of one container of a workload.
type ContainerLease struct {
	Name         string   `json:"name"`
	GPUCount     int32    `json:"gpuCount"`
	VisibleGPUs  []string `json:"visibleGPUs,omitempty"`
	PhysicalGPUs []string `json:"physicalGPUs,omitempty"`
	LeasedGPUs   []string `json:"leasedGPUs,omitempty"`
}

// Model is an inference server that Kybernate's gateway starts on demand,
// with the fields the dashboard shows.
type Model struct {
	Namespace string      `json:"namespace"`
	Name      string      `json:"name"`
	Spec      ModelSpec   `json:"spec"`
	Status    ModelStatus `json:"status"`
}

// ModelSpec holds the nodes and the bounds of a model.
type ModelSpec struct {
	NodeName    string         `json:"nodeName,omitempty"`
	Placement   ModelPlacement `json:"placement,omitempty"`
	ServedNames []string       `json:"servedNames,omitempty"`
	MaxReplicas int32    `json:"maxReplicas,omitempty"`
	MinStandby  int32    `json:"minStandby,omitempty"`
	MaxStandby  int32    `json:"maxStandby,omitempty"`
}

// ModelPlacement chooses the nodes a model may run on.
type ModelPlacement struct {
	NodeNames          []string          `json:"nodeNames,omitempty"`
	NodeSelector       map[string]string `json:"nodeSelector,omitempty"`
	MaxReplicasPerNode int32             `json:"maxReplicasPerNode,omitempty"`
	Images             string            `json:"images,omitempty"`
}

// ModelStatus is what the gateway reports about a model.
type ModelStatus struct {
	Phase          string           `json:"phase,omitempty"`
	Message        string           `json:"message,omitempty"`
	GPUCount       int32            `json:"gpuCount,omitempty"`
	Nodes          []ModelNode      `json:"nodes,omitempty"`
	Replicas       int32            `json:"replicas,omitempty"`
	Standbys       int32            `json:"standbys,omitempty"`
	Queued         int32            `json:"queued,omitempty"`
	Pods           []ModelPod       `json:"pods,omitempty"`
	LastActivation *ModelActivation `json:"lastActivation,omitempty"`
	Stats          ModelStats       `json:"stats,omitempty"`
}

// ModelNode is the state of a model on one node: its image, replicas,
// standbys and the plan of the gateway for that node.
type ModelNode struct {
	Name     string    `json:"name"`
	Phase    string    `json:"phase,omitempty"`
	Message  string    `json:"message,omitempty"`
	Image    string    `json:"image,omitempty"`
	Replicas int32     `json:"replicas,omitempty"`
	Standbys int32     `json:"standbys,omitempty"`
	Plan     ModelPlan `json:"plan,omitempty"`
}

// ModelPod is a pod of a model with its role.
type ModelPod struct {
	Name     string   `json:"name"`
	Node     string   `json:"node,omitempty"`
	Role     string   `json:"role"`
	Phase    string   `json:"phase,omitempty"`
	Ready    bool     `json:"ready,omitempty"`
	Draining bool     `json:"draining,omitempty"`
	GPUs     []string `json:"gpus,omitempty"`
}

// ModelActivation is the last start of a replica on demand.
type ModelActivation struct {
	Time    string   `json:"time"`
	Node    string   `json:"node,omitempty"`
	Source  string   `json:"source"`
	Seconds string   `json:"seconds"`
	Evicted []string `json:"evicted,omitempty"`
}

// ModelStats are the demand the gateway learned.
type ModelStats struct {
	RequestRate    string `json:"requestRate,omitempty"`
	DemandRate     string `json:"demandRate,omitempty"`
	StandbySeconds string `json:"standbySeconds,omitempty"`
	ImageSeconds   string `json:"imageSeconds,omitempty"`
	StandbyBytes   int64  `json:"standbyBytes,omitempty"`
}

// ModelPlan is what the planner keeps ready for a model on a node.
type ModelPlan struct {
	Standby    int32  `json:"standby,omitempty"`
	CacheImage bool   `json:"cacheImage,omitempty"`
	Reason     string `json:"reason,omitempty"`
}
