// Package kube talks to the Kubernetes API server on behalf of the signed-in
// user. Every call carries the user's bearer token; the dashboard has no
// credentials of its own.
package kube

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
)

// GPUNodes is the resource of the GPUNode custom resources.
var GPUNodes = schema.GroupVersionResource{Group: "kybernate.io", Version: "v1alpha1", Resource: "gpunodes"}

// Models is the resource of the Model custom resources.
var Models = schema.GroupVersionResource{Group: "kybernate.io", Version: "v1alpha1", Resource: "models"}

// GPUWorkloads is the resource of the GPUWorkload custom resources.
var GPUWorkloads = schema.GroupVersionResource{Group: "kybernate.io", Version: "v1alpha1", Resource: "gpuworkloads"}

// ErrInvalidState is returned for a workload state other than Running,
// Suspended, Disk or Exported.
var ErrInvalidState = errors.New("the state must be Running, Suspended, Disk or Exported")

// Errors returned by the client. Other errors come from the API server.
var (
	ErrUnauthorized = errors.New("the API server does not accept the token")
	ErrForbidden    = errors.New("the user is not allowed to do this")
	ErrNotFound     = errors.New("not found")
	ErrNotInstalled = errors.New("the GPUNode resource is not installed, install Kybernate first")
	ErrUnknownGPU   = errors.New("the GPU does not belong to the node")
	// ErrManaged is returned for a change of an object that a GitOps tool
	// manages; the change would be overwritten.
	ErrManaged = errors.New("managed by GitOps")
	// ErrInvalid is returned for an action or a change that makes no sense,
	// for example a negative number of replicas.
	ErrInvalid = errors.New("invalid request")
	// ErrConflict is returned when the object changed meanwhile.
	ErrConflict = errors.New("changed meanwhile, try again")
)

// Client creates API clients for user tokens.
type Client struct {
	base      *rest.Config
	userAgent string
	// ImpersonatorTokenFile is the token of the dashboard's own
	// ServiceAccount, used only for tokens from ImpersonationToken.
	ImpersonatorTokenFile string

	// Overridable in tests.
	dynamicFor func(token string) (dynamic.Interface, error)
	typedFor   func(token string) (kubernetes.Interface, error)
}

// New returns a client for the API server described by base. Only the address
// and the TLS settings of base are used; its credentials are dropped.
func New(base *rest.Config, userAgent string) *Client {
	c := &Client{base: rest.AnonymousClientConfig(base), userAgent: userAgent}
	c.dynamicFor = func(token string) (dynamic.Interface, error) { return dynamic.NewForConfig(c.config(token)) }
	c.typedFor = func(token string) (kubernetes.Interface, error) { return kubernetes.NewForConfig(c.config(token)) }
	return c
}

func (c *Client) config(token string) *rest.Config {
	cfg := rest.CopyConfig(c.base)
	cfg.UserAgent = c.userAgent
	if id, ok := parseImpersonation(token); ok && c.ImpersonatorTokenFile != "" {
		cfg.BearerTokenFile = c.ImpersonatorTokenFile
		cfg.Impersonate = rest.ImpersonationConfig{UserName: id.User, Groups: id.Groups}
		return cfg
	}
	cfg.BearerToken = token
	return cfg
}

// impersonationPrefix marks a token that stands for a user named by an
// authenticating proxy. It never leaves the dashboard, and it carries a key
// made at start, so that nobody can forge one by signing in with a token
// that looks like it.
const impersonationPrefix = "kybernate-impersonate:"

var impersonationKey = func() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}()

// IsImpersonationToken reports whether a token claims to stand for an
// impersonated user. Tokens from users never may.
func IsImpersonationToken(token string) bool { return strings.HasPrefix(token, impersonationPrefix) }

type impersonation struct {
	User   string   `json:"u"`
	Groups []string `json:"g,omitempty"`
}

// ImpersonationToken stands for a user and their groups, named by an
// authenticating proxy. Calls with it run as the dashboard's ServiceAccount
// impersonating that user.
func ImpersonationToken(user string, groups []string) string {
	raw, _ := json.Marshal(impersonation{User: user, Groups: groups})
	return impersonationPrefix + impersonationKey + ":" + string(raw)
}

func parseImpersonation(token string) (impersonation, bool) {
	rest, ok := strings.CutPrefix(token, impersonationPrefix+impersonationKey+":")
	if !ok {
		return impersonation{}, false
	}
	var id impersonation
	if json.Unmarshal([]byte(rest), &id) != nil || id.User == "" {
		return impersonation{}, false
	}
	return id, true
}

// WhoAmI returns the user the token belongs to. It fails with ErrUnauthorized
// for a token the API server does not accept.
func (c *Client) WhoAmI(ctx context.Context, token string) (User, error) {
	cs, err := c.typedFor(token)
	if err != nil {
		return User{}, err
	}
	review, err := cs.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authenticationv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return User{}, mapError(err)
	}
	info := review.Status.UserInfo
	return User{Username: info.Username, Groups: info.Groups}, nil
}

// Access checks whether the user may list GPUNodes and change reservations.
func (c *Client) Access(ctx context.Context, token string) (Access, error) {
	cs, err := c.typedFor(token)
	if err != nil {
		return Access{}, err
	}
	allowed := func(verb string, resources ...string) (bool, error) {
		resource := GPUNodes.Resource
		if len(resources) > 0 {
			resource = resources[0]
		}
		review, err := cs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
			Spec: authorizationv1.SelfSubjectAccessReviewSpec{
				ResourceAttributes: &authorizationv1.ResourceAttributes{Group: GPUNodes.Group, Resource: resource, Verb: verb},
			},
		}, metav1.CreateOptions{})
		if err != nil {
			return false, mapError(err)
		}
		return review.Status.Allowed, nil
	}
	var access Access
	if access.List, err = allowed("list"); err != nil {
		return Access{}, err
	}
	if access.Reserve, err = allowed("update"); err != nil {
		return Access{}, err
	}
	if access.Suspend, err = allowed("patch", GPUWorkloads.Resource); err != nil {
		return Access{}, err
	}
	if access.Models, err = allowed("patch", Models.Resource); err != nil {
		return Access{}, err
	}
	return access, nil
}

// ListGPUNodes returns all GPUNodes, sorted by name.
func (c *Client) ListGPUNodes(ctx context.Context, token string) ([]GPUNode, error) {
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return nil, err
	}
	list, err := dyn.Resource(GPUNodes).List(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrNotInstalled
		}
		return nil, mapError(err)
	}
	out := make([]GPUNode, 0, len(list.Items))
	for i := range list.Items {
		node, err := decode(&list.Items[i])
		if err != nil {
			return nil, err
		}
		out = append(out, node)
	}
	slices.SortFunc(out, func(a, b GPUNode) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// WatchGPUNodes watches all GPUNodes. The caller stops the watch.
func (c *Client) WatchGPUNodes(ctx context.Context, token string) (watch.Interface, error) {
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return nil, err
	}
	w, err := dyn.Resource(GPUNodes).Watch(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrNotInstalled
		}
		return nil, mapError(err)
	}
	return w, nil
}

// ListGPUWorkloads returns all GPUWorkloads the user may see, sorted by
// namespace and name. Without the CRD, or without access, the list is empty.
func (c *Client) ListGPUWorkloads(ctx context.Context, token string) ([]GPUWorkload, error) {
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return nil, err
	}
	list, err := dyn.Resource(GPUWorkloads).List(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
			return []GPUWorkload{}, nil
		}
		return nil, mapError(err)
	}
	out := make([]GPUWorkload, 0, len(list.Items))
	for i := range list.Items {
		raw, err := json.Marshal(list.Items[i].Object)
		if err != nil {
			return nil, err
		}
		var v struct {
			Spec   GPUWorkloadSpec   `json:"spec"`
			Status GPUWorkloadStatus `json:"status"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("decoding GPUWorkload %s: %w", list.Items[i].GetName(), err)
		}
		out = append(out, GPUWorkload{Namespace: list.Items[i].GetNamespace(), Name: list.Items[i].GetName(), Spec: v.Spec, Status: v.Status})
	}
	slices.SortFunc(out, func(a, b GPUWorkload) int {
		if c := strings.Compare(a.Namespace, b.Namespace); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// WatchGPUWorkloads watches all GPUWorkloads.
func (c *Client) WatchGPUWorkloads(ctx context.Context, token string) (watch.Interface, error) {
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return nil, err
	}
	w, err := dyn.Resource(GPUWorkloads).Watch(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, mapError(err)
	}
	return w, nil
}

// SetWorkloadState suspends a workload into host memory, writes it to disk,
// exports it to the registry or resumes it, through spec.state.
func (c *Client) SetWorkloadState(ctx context.Context, token, namespace, name, state string) error {
	if state != "Running" && state != "Suspended" && state != "Disk" && state != "Exported" {
		return ErrInvalidState
	}
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return err
	}
	patch := []byte(`{"spec":{"state":"` + state + `"}}`)
	if _, err := dyn.Resource(GPUWorkloads).Namespace(namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return mapError(err)
	}
	return nil
}

// SetReservation reserves a GPU of a node for Kybernate or releases it, by
// changing spec.reservedGPUs of the node's GPUNode. A GPU that a regular pod
// holds can be reserved as well; the node agent then reports it as
// PendingReservation until the pod has released it.
func (c *Client) SetReservation(ctx context.Context, token, nodeName, uuid string, reserved bool) (GPUNode, error) {
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return GPUNode{}, err
	}
	res := dyn.Resource(GPUNodes)
	var result GPUNode
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj, err := res.Get(ctx, nodeName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		node, err := decode(obj)
		if err != nil {
			return err
		}
		if node.ManagedBy != "" {
			return fmt.Errorf("%w: the reservations of %s are managed by %s", ErrManaged, nodeName, node.ManagedBy)
		}
		if !slices.ContainsFunc(node.Status.GPUs, func(g GPU) bool { return g.UUID == uuid }) {
			return ErrUnknownGPU
		}
		list := slices.DeleteFunc(slices.Clone(node.Spec.ReservedGPUs), func(id string) bool { return id == uuid })
		if reserved {
			list = append(list, uuid)
		}
		if len(list) == 0 {
			unstructured.RemoveNestedField(obj.Object, "spec", "reservedGPUs")
		} else if err := unstructured.SetNestedStringSlice(obj.Object, list, "spec", "reservedGPUs"); err != nil {
			return err
		}
		updated, err := res.Update(ctx, obj, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
		result, err = decode(updated)
		return err
	})
	if err != nil {
		return GPUNode{}, mapError(err)
	}
	return result, nil
}

func decode(obj *unstructured.Unstructured) (GPUNode, error) {
	raw, err := json.Marshal(obj.Object)
	if err != nil {
		return GPUNode{}, err
	}
	var v struct {
		Spec   GPUNodeSpec   `json:"spec"`
		Status GPUNodeStatus `json:"status"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return GPUNode{}, fmt.Errorf("decoding GPUNode %s: %w", obj.GetName(), err)
	}
	return GPUNode{Name: obj.GetName(), ManagedBy: managedBy(obj), Spec: v.Spec, Status: v.Status}, nil
}

// gitOpsManagers are the field managers of GitOps tools.
var gitOpsManagers = map[string]string{
	"argocd-controller":             "Argo CD",
	"argocd-application-controller": "Argo CD",
	"kustomize-controller":          "Flux",
	"helm-controller":               "Flux",
}

// managedBy names the GitOps tool that manages an object, from its labels,
// its annotations or the managers of its spec, or returns "". The
// annotation kybernate.io/read-only: "true" marks an object as managed
// elsewhere, too.
func managedBy(obj *unstructured.Unstructured) string {
	labels, annotations := obj.GetLabels(), obj.GetAnnotations()
	switch {
	case labels["argocd.argoproj.io/instance"] != "", annotations["argocd.argoproj.io/tracking-id"] != "":
		return "Argo CD"
	case labels["kustomize.toolkit.fluxcd.io/name"] != "", labels["helm.toolkit.fluxcd.io/name"] != "":
		return "Flux"
	case annotations["kybernate.io/read-only"] == "true":
		return "the annotation kybernate.io/read-only"
	}
	for _, f := range obj.GetManagedFields() {
		tool, ok := gitOpsManagers[f.Manager]
		if !ok || f.FieldsV1 == nil {
			continue
		}
		if strings.Contains(f.FieldsV1.GetRawString(), `"f:spec"`) {
			return tool
		}
	}
	return ""
}

func mapError(err error) error {
	switch {
	case errors.Is(err, ErrUnknownGPU), errors.Is(err, ErrInvalidState), errors.Is(err, ErrManaged), errors.Is(err, ErrInvalid):
		return err
	case apierrors.IsUnauthorized(err):
		return ErrUnauthorized
	case apierrors.IsForbidden(err):
		return fmt.Errorf("%w: %s", ErrForbidden, err.Error())
	case apierrors.IsNotFound(err):
		return ErrNotFound
	case apierrors.IsConflict(err):
		return ErrConflict
	case apierrors.IsInvalid(err):
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	default:
		return err
	}
}

// ListModels returns all Models the user may see, sorted by namespace and
// name. Without the CRD, or without access, the list is empty.
func (c *Client) ListModels(ctx context.Context, token string) ([]Model, error) {
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return nil, err
	}
	list, err := dyn.Resource(Models).List(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
			return []Model{}, nil
		}
		return nil, mapError(err)
	}
	out := make([]Model, 0, len(list.Items))
	for i := range list.Items {
		raw, err := json.Marshal(list.Items[i].Object)
		if err != nil {
			return nil, err
		}
		var v struct {
			Spec   ModelSpec   `json:"spec"`
			Status ModelStatus `json:"status"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("decoding Model %s: %w", list.Items[i].GetName(), err)
		}
		out = append(out, Model{Namespace: list.Items[i].GetNamespace(), Name: list.Items[i].GetName(),
			ManagedBy: managedBy(&list.Items[i]), Generation: list.Items[i].GetGeneration(), Spec: v.Spec, Status: v.Status})
	}
	slices.SortFunc(out, func(a, b Model) int {
		if c := strings.Compare(a.Namespace, b.Namespace); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// WatchModels watches all Models.
func (c *Client) WatchModels(ctx context.Context, token string) (watch.Interface, error) {
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return nil, err
	}
	w, err := dyn.Resource(Models).Watch(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, mapError(err)
	}
	return w, nil
}

// Model actions and the annotations that ask Kybernate's gateway for them.
var modelActions = map[string]string{
	"wake":        "kybernate.io/wake",
	"end-replica": "kybernate.io/end-replica",
	"end-idle":    "kybernate.io/end-idle",
	"build":       "kybernate.io/build-on",
}

// ModelAction asks the gateway for an action on a model: wake, end-replica
// (value: the pod), end-idle or build (value: the node). The gateway carries
// it out and records the result in status.lastAction. Actions are allowed
// also on models that a GitOps tool manages: they only set an annotation
// that the gateway removes again.
func (c *Client) ModelAction(ctx context.Context, token, namespace, name, action, value string) error {
	annotation, ok := modelActions[action]
	if !ok {
		return fmt.Errorf("%w: unknown action %q", ErrInvalid, action)
	}
	if (action == "end-replica" || action == "build") && strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: the action %s needs a value", ErrInvalid, action)
	}
	if value == "" {
		value = time.Now().UTC().Format(time.RFC3339)
	}
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return err
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{annotation: value}}})
	if err != nil {
		return err
	}
	if _, err := dyn.Resource(Models).Namespace(namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return mapError(err)
	}
	return nil
}

// ChangeModel changes the bounds or the nodes of a model. It refuses models
// that a GitOps tool manages.
func (c *Client) ChangeModel(ctx context.Context, token, namespace, name string, change ModelChange) (Model, error) {
	for _, v := range []*int32{change.MinReplicas, change.MaxReplicas, change.MinStandby, change.MaxStandby} {
		if v != nil && *v < 0 {
			return Model{}, fmt.Errorf("%w: numbers must not be negative", ErrInvalid)
		}
	}
	if change.MaxReplicas != nil && *change.MaxReplicas < 1 {
		return Model{}, fmt.Errorf("%w: maxReplicas must be at least 1", ErrInvalid)
	}
	dyn, err := c.dynamicFor(token)
	if err != nil {
		return Model{}, err
	}
	res := dyn.Resource(Models).Namespace(namespace)
	spec := map[string]any{}
	set := func(field string, v *int32) {
		if v != nil {
			spec[field] = *v
		}
	}
	set("minReplicas", change.MinReplicas)
	set("maxReplicas", change.MaxReplicas)
	set("minStandby", change.MinStandby)
	set("maxStandby", change.MaxStandby)
	if change.NodeNames != nil {
		names := slices.Clone(*change.NodeNames)
		slices.Sort(names)
		names = slices.Compact(slices.DeleteFunc(names, func(n string) bool { return strings.TrimSpace(n) == "" }))
		spec["placement"] = map[string]any{"nodeNames": names}
	}
	if len(spec) == 0 {
		return Model{}, fmt.Errorf("%w: nothing to change", ErrInvalid)
	}
	var updated *unstructured.Unstructured
	// A conflict in between may be an update of the status only, so read the
	// model again and compare its generation.
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj, err := res.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if by := managedBy(obj); by != "" {
			return fmt.Errorf("%w: the model %s/%s is managed by %s; change it there", ErrManaged, namespace, name, by)
		}
		if change.Generation != nil && *change.Generation != obj.GetGeneration() {
			return fmt.Errorf("%w: the settings of the model %s/%s are not the ones the change was made from", ErrConflict, namespace, name)
		}
		patch, err := json.Marshal(map[string]any{"spec": spec, "metadata": map[string]any{"resourceVersion": obj.GetResourceVersion()}})
		if err != nil {
			return err
		}
		updated, err = res.Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
		return err
	})
	if err != nil {
		return Model{}, mapError(err)
	}
	raw, err := json.Marshal(updated.Object)
	if err != nil {
		return Model{}, err
	}
	var v struct {
		Spec   ModelSpec   `json:"spec"`
		Status ModelStatus `json:"status"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return Model{}, err
	}
	return Model{Namespace: namespace, Name: name, ManagedBy: managedBy(updated), Generation: updated.GetGeneration(), Spec: v.Spec, Status: v.Status}, nil
}
