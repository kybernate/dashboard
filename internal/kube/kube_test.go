package kube

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	clienttesting "k8s.io/client-go/testing"
)

// apiServer answers SelfSubjectReviews and SelfSubjectAccessReviews for the
// token "good". The user may list GPUNodes but not update them.
func apiServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure, Reason: metav1.StatusReasonUnauthorized, Code: http.StatusUnauthorized,
			})
			return
		}
		switch r.URL.Path {
		case "/apis/authentication.k8s.io/v1/selfsubjectreviews":
			_ = json.NewEncoder(w).Encode(authenticationv1.SelfSubjectReview{
				TypeMeta: metav1.TypeMeta{Kind: "SelfSubjectReview", APIVersion: "authentication.k8s.io/v1"},
				Status: authenticationv1.SelfSubjectReviewStatus{UserInfo: authenticationv1.UserInfo{
					Username: "system:serviceaccount:ops:viewer", Groups: []string{"system:authenticated"},
				}},
			})
		case "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			// client-go may send protobuf or JSON.
			raw, _ := io.ReadAll(r.Body)
			obj, _, err := scheme.Codecs.UniversalDeserializer().Decode(raw, nil, nil)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			review := *obj.(*authorizationv1.SelfSubjectAccessReview)
			review.Status.Allowed = review.Spec.ResourceAttributes.Verb == "list"
			review.TypeMeta = metav1.TypeMeta{Kind: "SelfSubjectAccessReview", APIVersion: "authorization.k8s.io/v1"}
			_ = json.NewEncoder(w).Encode(review)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWhoAmIAndAccess(t *testing.T) {
	srv := apiServer(t)
	// Credentials in the base configuration must not be used.
	c := New(&rest.Config{Host: srv.URL, BearerToken: "dashboard-own-token"}, "test")

	user, err := c.WhoAmI(context.Background(), "good")
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != "system:serviceaccount:ops:viewer" {
		t.Fatalf("user = %+v", user)
	}
	access, err := c.Access(context.Background(), "good")
	if err != nil {
		t.Fatal(err)
	}
	if !access.List || access.Reserve {
		t.Fatalf("access = %+v", access)
	}
	if _, err := c.WhoAmI(context.Background(), "bad"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad token: err = %v", err)
	}
}

func gpuNode(name string, reserved []string, uuids ...string) *unstructured.Unstructured {
	gpus := make([]any, 0, len(uuids))
	for i, id := range uuids {
		gpus = append(gpus, map[string]any{"index": int64(i), "uuid": id, "name": "NVIDIA RTX A6000", "state": "Free",
			"allocatedTo": []any{map[string]any{"namespace": "ml", "name": "trainer"}}})
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kybernate.io/v1alpha1",
		"kind":       "GPUNode",
		"metadata":   map[string]any{"name": name},
		"status":     map[string]any{"gpuCount": int64(len(uuids)), "gpus": gpus, "driverVersion": "999.99.99"},
	}}
	if len(reserved) > 0 {
		list := make([]any, 0, len(reserved))
		for _, r := range reserved {
			list = append(list, r)
		}
		obj.Object["spec"] = map[string]any{"reservedGPUs": list}
	}
	return obj
}

func fakeClient(objects ...runtime.Object) *Client {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{GPUNodes: "GPUNodeList", GPUWorkloads: "GPUWorkloadList", Models: "ModelList"}, objects...)
	c := New(&rest.Config{Host: "https://unused"}, "test")
	c.dynamicFor = func(string) (dynamic.Interface, error) { return dyn, nil }
	return c
}

func TestListGPUNodes(t *testing.T) {
	c := fakeClient(gpuNode("node-b", nil, "GPU-b0"), gpuNode("node-a", []string{"GPU-a1"}, "GPU-a0", "GPU-a1"))
	nodes, err := c.ListGPUNodes(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Name != "node-a" || nodes[1].Name != "node-b" {
		t.Fatalf("nodes = %+v", nodes)
	}
	a := nodes[0]
	if !slices.Equal(a.Spec.ReservedGPUs, []string{"GPU-a1"}) || len(a.Status.GPUs) != 2 || a.Status.DriverVersion != "999.99.99" {
		t.Fatalf("node-a = %+v", a)
	}
	if got := a.Status.GPUs[1].AllocatedTo; len(got) != 1 || got[0].Name != "trainer" {
		t.Fatalf("allocatedTo = %+v", got)
	}
}

func TestSetReservation(t *testing.T) {
	c := fakeClient(gpuNode("node-a", []string{"GPU-a1"}, "GPU-a0", "GPU-a1"))
	ctx := context.Background()

	node, err := c.SetReservation(ctx, "token", "node-a", "GPU-a0", true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(node.Spec.ReservedGPUs, []string{"GPU-a1", "GPU-a0"}) {
		t.Fatalf("after reserving: %v", node.Spec.ReservedGPUs)
	}
	// Reserving twice keeps one entry.
	if node, err = c.SetReservation(ctx, "token", "node-a", "GPU-a0", true); err != nil || len(node.Spec.ReservedGPUs) != 2 {
		t.Fatalf("reserving twice: %v %v", node.Spec.ReservedGPUs, err)
	}
	if _, err = c.SetReservation(ctx, "token", "node-a", "GPU-a0", false); err != nil {
		t.Fatal(err)
	}
	if node, err = c.SetReservation(ctx, "token", "node-a", "GPU-a1", false); err != nil {
		t.Fatal(err)
	}
	if len(node.Spec.ReservedGPUs) != 0 {
		t.Fatalf("after releasing all: %v", node.Spec.ReservedGPUs)
	}

	if _, err := c.SetReservation(ctx, "token", "node-a", "GPU-x", true); !errors.Is(err, ErrUnknownGPU) {
		t.Fatalf("unknown GPU: err = %v", err)
	}
	if _, err := c.SetReservation(ctx, "token", "node-x", "GPU-a0", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown node: err = %v", err)
	}
}

func gpuWorkload(ns, name, state, phase string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kybernate.io/v1alpha1",
		"kind":       "GPUWorkload",
		"metadata":   map[string]any{"name": name, "namespace": ns},
		"spec":       map[string]any{"state": state},
		"status": map[string]any{"phase": phase, "nodeName": "gpu-01", "isolation": "strict",
			"containers": []any{map[string]any{"name": "main", "gpuCount": int64(1), "leasedGPUs": []any{"GPU-a"}}}},
	}}
}

func TestWorkloads(t *testing.T) {
	c := fakeClient(gpuWorkload("ml", "b", "Running", "Running"), gpuWorkload("ai", "a", "Suspended", "Suspended"))
	ctx := context.Background()
	list, err := c.ListGPUWorkloads(ctx, "token")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Namespace != "ai" || list[1].Name != "b" {
		t.Fatalf("list = %+v", list)
	}
	if w := list[1]; w.Status.Phase != "Running" || w.Status.Containers[0].LeasedGPUs[0] != "GPU-a" {
		t.Fatalf("workload = %+v", w)
	}
	if err := c.SetWorkloadState(ctx, "token", "ml", "b", "Suspended"); err != nil {
		t.Fatal(err)
	}
	list, _ = c.ListGPUWorkloads(ctx, "token")
	if list[1].Spec.State != "Suspended" {
		t.Fatalf("state after patch = %q", list[1].Spec.State)
	}
	if err := c.SetWorkloadState(ctx, "token", "ml", "b", "Disk"); err != nil {
		t.Fatalf("Disk: %v", err)
	}
	if err := c.SetWorkloadState(ctx, "token", "ml", "b", "Exported"); err != nil {
		t.Fatalf("Exported: %v", err)
	}
	list, _ = c.ListGPUWorkloads(ctx, "token")
	if list[1].Spec.State != "Exported" {
		t.Fatalf("state after export = %q", list[1].Spec.State)
	}
	if err := c.SetWorkloadState(ctx, "token", "ml", "b", "Paused"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("invalid state: %v", err)
	}
}

func TestModels(t *testing.T) {
	model := func(ns, name string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "kybernate.io/v1alpha1", "kind": "Model",
			"metadata": map[string]any{"namespace": ns, "name": name},
			"spec": map[string]any{"nodeName": "gpu-01", "maxStandby": int64(2), "servedNames": []any{"Qwen/Qwen3-8B"},
				"access": map[string]any{"apiKeys": []any{map[string]any{"name": "chat", "sha256": strings.Repeat("ab", 32)}}}},
			"status": map[string]any{"phase": "Ready", "replicas": int64(1), "standbys": int64(1),
				"nodes": []any{map[string]any{"name": "gpu-01", "phase": "Ready", "image": "b-1", "replicas": int64(1),
					"plan": map[string]any{"standby": int64(1), "reason": "standby added"}}},
				"lastActivation": map[string]any{"time": "2026-11-30T09:00:00Z", "node": "gpu-01", "source": "Standby", "seconds": "5.5", "evicted": []any{"ml/other"}}},
		}}
	}
	c := fakeClient(model("ml", "b"), model("ai", "a"))
	list, err := c.ListModels(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Namespace != "ai" || list[1].Name != "b" {
		t.Fatalf("list = %+v", list)
	}
	if m := list[1]; m.Spec.NodeName != "gpu-01" || len(m.Status.Nodes) != 1 || m.Status.Nodes[0].Plan.Standby != 1 ||
		m.Status.LastActivation.Node != "gpu-01" || m.Status.LastActivation.Source != "Standby" || m.Status.LastActivation.Evicted[0] != "ml/other" {
		t.Fatalf("model = %+v", m)
	}
	if keys := list[1].Spec.Access.APIKeys; len(keys) != 1 || keys[0].Name != "chat" {
		t.Fatalf("api keys = %+v", keys)
	}
	// The hashes of the keys never reach the browser.
	b, _ := json.Marshal(list[1])
	if strings.Contains(string(b), "abab") || strings.Contains(string(b), "sha256") {
		t.Fatalf("the model carries the hash of a key: %s", b)
	}
}

func TestGPUNodeTiersAndImages(t *testing.T) {
	n := gpuNode("node-a", nil, "GPU-a0")
	st := n.Object["status"].(map[string]any)
	st["tiers"] = map[string]any{"ramUsedBytes": int64(10), "ramBudgetBytes": int64(50), "ramTotalBytes": int64(100), "ramAvailableBytes": int64(60),
		"diskUsedBytes": int64(20), "diskCapacityBytes": int64(1000), "diskAvailableBytes": int64(700)}
	st["images"] = []any{map[string]any{"namespace": "ml", "pod": "llm-1", "container": "server", "sizeBytes": int64(20), "gpuCount": int64(2),
		"kept": true, "cachedBytes": int64(5), "owner": map[string]any{"apiVersion": "kybernate.io/v1alpha1", "kind": "Model", "name": "llm"},
		"creationTime": "2026-01-01T00:00:00Z"}}
	nodes, err := fakeClient(n).ListGPUNodes(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	tiers := nodes[0].Status.Tiers
	if tiers == nil || tiers.RAMTotalBytes != 100 || tiers.RAMAvailableBytes != 60 || tiers.DiskCapacityBytes != 1000 || tiers.DiskAvailableBytes != 700 {
		t.Fatalf("tiers = %+v", tiers)
	}
	img := nodes[0].Status.Images
	if len(img) != 1 || img[0].CachedBytes != 5 || img[0].Owner == nil || img[0].Owner.Name != "llm" || img[0].CreationTime == "" {
		t.Fatalf("images = %+v", img)
	}
}

func model(ns, name string, labels map[string]any) *unstructured.Unstructured {
	meta := map[string]any{"namespace": ns, "name": name, "resourceVersion": "1"}
	if labels != nil {
		meta["labels"] = labels
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kybernate.io/v1alpha1", "kind": "Model", "metadata": meta,
		"spec": map[string]any{"maxReplicas": int64(2), "placement": map[string]any{"images": "OnDemand", "nodeNames": []any{"gpu-01"}}},
	}}
}

func TestModelAction(t *testing.T) {
	c := fakeClient(model("ml", "qwen", nil))
	ctx := context.Background()
	if err := c.ModelAction(ctx, "token", "ml", "qwen", "wake", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.ModelAction(ctx, "token", "ml", "qwen", "end-replica", "qwen-abcde"); err != nil {
		t.Fatal(err)
	}
	dyn, _ := c.dynamicFor("token")
	obj, err := dyn.Resource(Models).Namespace("ml").Get(ctx, "qwen", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ann := obj.GetAnnotations()
	if ann["kybernate.io/wake"] == "" || ann["kybernate.io/end-replica"] != "qwen-abcde" {
		t.Fatalf("annotations %v", ann)
	}
	if err := c.ModelAction(ctx, "token", "ml", "qwen", "explode", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown action: %v", err)
	}
	if err := c.ModelAction(ctx, "token", "ml", "qwen", "build", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("build without a node: %v", err)
	}
}

func TestChangeModel(t *testing.T) {
	c := fakeClient(model("ml", "qwen", nil), model("ml", "gitops", map[string]any{"argocd.argoproj.io/instance": "models"}))
	ctx := context.Background()
	one, three := int32(1), int32(3)
	nodes := []string{"gpu-02", "gpu-01", "gpu-02", ""}
	m, err := c.ChangeModel(ctx, "token", "ml", "qwen", ModelChange{MinReplicas: &one, MaxStandby: &three, NodeNames: &nodes})
	if err != nil {
		t.Fatal(err)
	}
	if m.Spec.MinReplicas != 1 || m.Spec.MaxStandby == nil || *m.Spec.MaxStandby != 3 || m.Spec.MaxReplicas != 2 ||
		!slices.Equal(m.Spec.Placement.NodeNames, []string{"gpu-01", "gpu-02"}) || m.Spec.Placement.Images != "OnDemand" {
		t.Fatalf("changed model %+v", m.Spec)
	}
	if _, err := c.ChangeModel(ctx, "token", "ml", "gitops", ModelChange{MinReplicas: &one}); !errors.Is(err, ErrManaged) {
		t.Fatalf("GitOps model: %v", err)
	}
	minus := int32(-1)
	if _, err := c.ChangeModel(ctx, "token", "ml", "qwen", ModelChange{MinStandby: &minus}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative: %v", err)
	}
	if _, err := c.ChangeModel(ctx, "token", "ml", "qwen", ModelChange{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty change: %v", err)
	}
}

func TestManagedBy(t *testing.T) {
	for _, tc := range []struct {
		obj  *unstructured.Unstructured
		want string
	}{
		{model("ml", "a", nil), ""},
		{model("ml", "b", map[string]any{"kustomize.toolkit.fluxcd.io/name": "apps"}), "Flux"},
		{model("ml", "c", map[string]any{"argocd.argoproj.io/instance": "x"}), "Argo CD"},
	} {
		if got := managedBy(tc.obj); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.obj.GetName(), got, tc.want)
		}
	}
	m := model("ml", "d", nil)
	m.SetManagedFields([]metav1.ManagedFieldsEntry{{Manager: "argocd-controller", FieldsV1: metav1.NewFieldsV1(`{"f:spec":{"f:maxReplicas":{}}}`)}})
	if got := managedBy(m); got != "Argo CD" {
		t.Fatalf("managed fields: %q", got)
	}
	m.SetManagedFields([]metav1.ManagedFieldsEntry{{Manager: "kubectl", FieldsV1: metav1.NewFieldsV1(`{"f:spec":{}}`)}})
	m.SetAnnotations(map[string]string{"kybernate.io/read-only": "true"})
	if got := managedBy(m); got == "" {
		t.Fatal("the read-only annotation was ignored")
	}
	n := gpuNode("node-a", nil, "GPU-a0")
	n.SetLabels(map[string]string{"helm.toolkit.fluxcd.io/name": "kybernate"})
	c := fakeClient(n)
	if _, err := c.SetReservation(context.Background(), "token", "node-a", "GPU-a0", true); !errors.Is(err, ErrManaged) {
		t.Fatalf("reserving on a GitOps node: %v", err)
	}
}

func TestMaxStandbyZeroIsNotTheDefault(t *testing.T) {
	off, unset := model("ml", "off", nil), model("ml", "unset", nil)
	_ = unstructured.SetNestedField(off.Object, int64(0), "spec", "maxStandby")
	list, err := fakeClient(off, unset).ListModels(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false} {
		b, _ := json.Marshal(list[i])
		if strings.Contains(string(b), `"maxStandby":0`) != want {
			t.Fatalf("%s: %s", list[i].Name, b)
		}
	}
	// Turning standbys off through the dashboard writes the 0.
	zero := int32(0)
	m, err := fakeClient(model("ml", "qwen", nil)).ChangeModel(context.Background(), "token", "ml", "qwen", ModelChange{MaxStandby: &zero})
	if err != nil || m.Spec.MaxStandby == nil || *m.Spec.MaxStandby != 0 {
		t.Fatalf("maxStandby 0: %+v, %v", m.Spec, err)
	}
}

func TestChangeModelComparesTheGeneration(t *testing.T) {
	obj := model("ml", "qwen", nil)
	obj.SetGeneration(4)
	c := fakeClient(obj)
	ctx := context.Background()
	list, err := c.ListModels(ctx, "token")
	if err != nil || list[0].Generation != 4 {
		t.Fatalf("generation: %+v, %v", list, err)
	}
	one, old, current := int32(1), int64(3), int64(4)
	if _, err := c.ChangeModel(ctx, "token", "ml", "qwen", ModelChange{MinReplicas: &one, Generation: &old}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a change of old settings: %v", err)
	}
	if _, err := c.ChangeModel(ctx, "token", "ml", "qwen", ModelChange{Generation: &current}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("only a generation: %v", err)
	}
	// An update of the status in between changes the resourceVersion, not
	// the settings: the change goes through.
	dyn, _ := c.dynamicFor("token")
	conflicts := 0
	dyn.(*dynamicfake.FakeDynamicClient).PrependReactor("patch", "models", func(clienttesting.Action) (bool, runtime.Object, error) {
		if conflicts++; conflicts == 1 {
			return true, nil, apierrors.NewConflict(Models.GroupResource(), "qwen", errors.New("status updated"))
		}
		return false, nil, nil
	})
	if m, err := c.ChangeModel(ctx, "token", "ml", "qwen", ModelChange{MinReplicas: &one, Generation: &current}); err != nil || m.Spec.MinReplicas != 1 || conflicts != 2 {
		t.Fatalf("after a status update: %+v, %v, %d", m.Spec, err, conflicts)
	}
}
