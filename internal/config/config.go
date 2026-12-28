// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package config reads kind-compose.yml: which compose files make up the
// project, and the clusters (targets) it can be deployed to.
//
// The compose files themselves stay plain docker-compose files, usable by
// `docker compose` unchanged. kind-compose.yml only says where they go.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

// FileNames are the names kind-compose looks for, in order, in the working
// directory and then each parent.
var FileNames = []string{"kind-compose.yml", "kind-compose.yaml"}

// ComposeFileNames are the compose files used when kind-compose.yml is absent
// or names none, matching docker compose's own lookup order.
var ComposeFileNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

// DefaultTarget is the target used when the file defines none: a kind cluster
// owned by the project.
const DefaultTarget = "local"

// File is kind-compose.yml.
type File struct {
	Targets map[string]Target `json:"targets,omitempty"`
	// Mirrors maps "<registry>/<namespace>" to where plugins are read from
	// instead: another registry, http://host:port, or oci-layout:///dir.
	Mirrors map[string]string `json:"mirrors,omitempty"`
	// Requires names the plugins the project needs, pinned in
	// kind-compose.lock beside this file.
	Requires Requires `json:"requires,omitempty"`
	// Fragments are the fragment instances the project uses, by instance
	// name; a source plugin renders them (fragments.go).
	Fragments map[string]Fragment `json:"fragments,omitempty"`
	// Use are the stack fragments the project uses, and Registries the
	// namespaces their sources name: stack-fragments' keys, read by the
	// fragment resolver plugin (uses.go). Deprecated fragments: is the
	// older form.
	Use        rawUses       `json:"use,omitempty"`
	Registries rawRegistries `json:"registries,omitempty"`
	// Presets are named selections of fragments, features and inputs.
	Presets map[string]Preset `json:"presets,omitempty"`
	// Local is kind-compose.local.yml, when there is one.
	Local *Local `json:"-"`
	// Patches edit the rendered model, in order.
	Patches []Patch `json:"patches,omitempty"`
	// Manifests are Kubernetes object files and directories (a directory
	// with a kustomization is built) the project owns besides what its
	// compose files render: up applies them into its namespace, down
	// deletes them. Made absolute against kind-compose.yml's directory.
	Manifests StringList `json:"manifests,omitempty"`
	// Trust replaces the default signer policy for plugins.
	Trust   []Trust    `json:"trust,omitempty"`
	Name    string     `json:"name,omitempty"`
	Default string     `json:"default,omitempty"`
	Path    string     `json:"-"`
	Dir     string     `json:"-"`
	Compose StringList `json:"compose,omitempty"`
}

// Target is one place the project can run. Exactly one of Kind or Context is
// set.
type Target struct {
	// Kind deploys to a kind cluster kind-compose creates and owns.
	Kind *KindTarget `json:"kind,omitempty"`

	// Context deploys to an existing cluster through this kube context. It is
	// always explicit: kind-compose never falls back to the current context.
	Context    string `json:"context,omitempty"`
	Kubeconfig string `json:"kubeconfig,omitempty"`
	// Provider names the provider that gives this target its cluster and the
	// services beside the project: kind-aws is the one kind-compose runs.
	// ProviderConfig is the provider's own file, made absolute.
	Provider       string `json:"provider,omitempty"`
	ProviderConfig string `json:"config,omitempty"`
	// Isolation is IsolationVCluster to run the project in its own vcluster
	// on a provider's kind cluster. A kind: target sets it in kind:.
	Isolation string `json:"isolation,omitempty"`
	// Namespace defaults to the project name.
	Namespace string `json:"namespace,omitempty"`
	// Registry is where images built for a remote cluster are pushed, e.g.
	// ghcr.io/me or <account>.dkr.ecr.<region>.amazonaws.com. Required only
	// when the project builds an image.
	Registry string `json:"registry,omitempty"`
	// VolumeSize is the size of each named volume's PersistentVolumeClaim on
	// a remote cluster; default 1Gi.
	VolumeSize string `json:"volumeSize,omitempty"`
	// StorageClass for those claims; default the cluster's default class.
	StorageClass string `json:"storageClass,omitempty"`
	// Publish is how published ports are reached; default: forwarded to
	// this machine.
	Publish *Publish `json:"publish,omitempty"`
}

// Publish ways.
const (
	// PublishForward forwards published ports to this machine.
	PublishForward = "forward"
	// PublishLoadBalancer serves them from one Service of type
	// LoadBalancer, through the cluster's load balancer controller.
	PublishLoadBalancer = "loadBalancer"
)

// Publish is how a remote target makes published ports reachable.
type Publish struct {
	// Annotations for the LoadBalancer Service: the controller's settings
	// (for AWS: scheme, target type, Elastic IP allocations, ...).
	Annotations map[string]string `json:"annotations,omitempty"`
	// Type is PublishForward (the default) or PublishLoadBalancer.
	Type string `json:"type,omitempty"`
	// Name is the LoadBalancer Service's name; default <project>-published.
	Name string `json:"name,omitempty"`
	// LoadBalancerClass picks the controller, e.g. service.k8s.aws/nlb.
	LoadBalancerClass string `json:"loadBalancerClass,omitempty"`
}

// LoadBalanced reports whether the target publishes through a load balancer.
func (t Target) LoadBalanced() bool {
	return t.Publish != nil && t.Publish.Type == PublishLoadBalancer
}

// DefaultVolumeSize is a remote named volume's size when none is given.
const DefaultVolumeSize = "1Gi"

// KindTarget configures the kind cluster.
type KindTarget struct {
	// Name of the kind cluster; defaults to kind-compose-<project>.
	Name string `json:"name,omitempty"`
	// NodeImage pins the kindest/node image (the Kubernetes version).
	NodeImage string `json:"nodeImage,omitempty"`
	// Create says whether up may create the cluster when it does not
	// exist: CreateIfMissing (the default) or CreateNever.
	Create string `json:"create,omitempty"`
	// Shared marks a cluster other projects and tools use too, such as
	// kind-k8s. kind-compose may create it but never stops or deletes it;
	// each project keeps to its own namespace. Requires Name.
	Shared bool `json:"shared,omitempty"`
	// Isolation is how a project on a shared cluster is kept apart from the
	// cluster's other users: IsolationNamespace (the default), or
	// IsolationVCluster, its own virtual cluster in that namespace.
	Isolation string `json:"isolation,omitempty"`
}

// Isolation values.
const (
	IsolationNamespace = "namespace"
	IsolationVCluster  = "vcluster"
)

// Values of KindTarget.Create.
const (
	CreateIfMissing = "if-missing"
	CreateNever     = "never"
)

// ValidCreate reports whether v is a KindTarget.Create value.
func ValidCreate(v string) bool { return v == CreateIfMissing || v == CreateNever }

// StringList accepts either a single string or a list of strings.
type StringList []string

// UnmarshalJSON implements json.Unmarshaler.
func (s *StringList) UnmarshalJSON(b []byte) error {
	var one string
	if err := yaml.Unmarshal(b, &one); err == nil {
		*s = StringList{one}
		return nil
	}
	var many []string
	if err := yaml.Unmarshal(b, &many); err != nil {
		return errors.New("must be a string or a list of strings")
	}
	*s = many
	return nil
}

// Find walks up from dir looking for kind-compose.yml. It returns "" and no
// error when there is none.
func Find(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		for _, name := range FileNames {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

// Load reads path, or, when path is "", searches from workDir. With no file
// found it returns a default: compose files found by docker compose's lookup
// and a single local kind target.
func Load(path, workDir string) (*File, error) {
	if path == "" {
		found, err := Find(workDir)
		if err != nil {
			return nil, err
		}
		path = found
	}
	f := &File{}
	if path == "" {
		abs, err := filepath.Abs(workDir)
		if err != nil {
			return nil, err
		}
		f.Dir = abs
	} else if err := f.readFile(path); err != nil {
		return nil, err
	}
	if err := f.normalize(); err != nil {
		if f.Path != "" {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		return nil, err
	}
	return f, nil
}

// readFile parses kind-compose.yml at path, rejecting unknown keys once
// requires.kindCompose, read first, admits this kind-compose.
func (f *File) readFile(path string) error {
	b, err := os.ReadFile(path) //nolint:gosec // the kind-compose.yml the user names or we found
	if err != nil {
		return err
	}
	if verr := checkRequiredVersion(b); verr != nil {
		return fmt.Errorf("%s: %w", path, verr)
	}
	if uerr := yaml.UnmarshalStrict(b, f); uerr != nil {
		return fmt.Errorf("%s: %w", path, uerr)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	f.Path = abs
	f.Dir = filepath.Dir(abs)
	return nil
}

func (f *File) normalize() error {
	if err := f.composeFiles(); err != nil {
		return err
	}
	if err := f.manifestPaths(); err != nil {
		return err
	}
	if len(f.Targets) == 0 {
		f.Targets = map[string]Target{DefaultTarget: {Kind: &KindTarget{}}}
	}
	if err := f.normalizeTargets(); err != nil {
		return err
	}
	if err := f.checkPlugins(); err != nil {
		return err
	}
	if err := f.checkFragments(); err != nil {
		return err
	}
	if err := f.checkUses(); err != nil {
		return err
	}
	if f.Default != "" {
		if _, ok := f.Targets[f.Default]; !ok {
			return fmt.Errorf("default target %q is not defined", f.Default)
		}
	}
	return nil
}

// composeFiles defaults the compose list to docker compose's lookup and makes
// every entry absolute. Finding none is not an error here: -f may name the
// files, as with docker compose; the engine refuses a run that has none.
func (f *File) composeFiles() error {
	if len(f.Compose) == 0 {
		for _, name := range ComposeFileNames {
			if _, err := os.Stat(filepath.Join(f.Dir, name)); err == nil {
				f.Compose = StringList{name}
				break
			}
		}
	}
	for i, c := range f.Compose {
		if !filepath.IsAbs(c) {
			f.Compose[i] = filepath.Join(f.Dir, c)
		}
	}
	return nil
}

// manifestPaths makes every manifests: entry absolute against
// kind-compose.yml's directory and checks that it exists, so a typo fails
// on load rather than as an empty apply.
func (f *File) manifestPaths() error {
	for i, m := range f.Manifests {
		if m == "" {
			return errors.New("manifests: an entry is empty")
		}
		if !filepath.IsAbs(m) {
			m = filepath.Join(f.Dir, m)
		}
		if _, err := os.Stat(m); err != nil {
			return fmt.Errorf("manifests: %w", err)
		}
		f.Manifests[i] = m
	}
	return nil
}

// normalizeTargets checks each target names exactly one kind of cluster and
// makes its kubeconfig path absolute.
func (f *File) normalizeTargets() error {
	for name, t := range f.Targets {
		if t.Provider != "" {
			p, err := f.normalizeProvider(name, t)
			if err != nil {
				return err
			}
			f.Targets[name] = p
			continue
		}
		switch {
		case t.ProviderConfig != "" || t.Isolation != "":
			return fmt.Errorf("target %q: config: and isolation: are for provider: targets", name)
		case t.Kind != nil && t.Context != "":
			return fmt.Errorf("target %q: set either kind or context, not both", name)
		case t.Kind == nil && t.Context == "":
			return fmt.Errorf("target %q: set kind: {} or context: <kube context>", name)
		}
		if t.Kubeconfig != "" && !filepath.IsAbs(t.Kubeconfig) {
			t.Kubeconfig = filepath.Join(f.Dir, t.Kubeconfig)
		}
		if t.Context != "" {
			if t.VolumeSize == "" {
				t.VolumeSize = DefaultVolumeSize
			}
			if _, err := resource.ParseQuantity(t.VolumeSize); err != nil {
				return fmt.Errorf("target %q: volumeSize %q is not a quantity such as 1Gi", name, t.VolumeSize)
			}
			t.Registry = strings.TrimSuffix(t.Registry, "/")
			if err := checkPublish(name, t.Publish); err != nil {
				return err
			}
		} else if t.Publish != nil {
			return fmt.Errorf(
				"target %q: publish: is for context: targets; a kind cluster's ports are always on this machine",
				name,
			)
		}
		if t.Kind != nil {
			k, err := normalizeKind(name, *t.Kind)
			if err != nil {
				return err
			}
			t.Kind = &k
		}
		f.Targets[name] = t
	}
	return nil
}

// checkPublish validates a context target's publish: block.
func checkPublish(target string, p *Publish) error {
	if p == nil {
		return nil
	}
	switch p.Type {
	case "", PublishForward:
		if p.Name != "" || p.LoadBalancerClass != "" || len(p.Annotations) > 0 {
			return fmt.Errorf(
				"target %q: publish: name, loadBalancerClass and annotations need type: %s",
				target,
				PublishLoadBalancer,
			)
		}
	case PublishLoadBalancer:
		if p.Name != "" {
			if errs := validation.IsDNS1035Label(p.Name); len(errs) > 0 {
				return fmt.Errorf("target %q: publish.name %q: %s", target, p.Name, strings.Join(errs, "; "))
			}
		}
	default:
		return fmt.Errorf("target %q: publish.type %q: want %s or %s", target, p.Type, PublishForward, PublishLoadBalancer)
	}
	return nil
}

// normalizeKind checks a kind target and fills in its defaults.
func normalizeKind(target string, k KindTarget) (KindTarget, error) {
	if k.Shared && k.Name == "" {
		return k, fmt.Errorf("target %q: a shared kind cluster needs a name (e.g. name: k8s)", target)
	}
	switch k.Isolation {
	case "", IsolationNamespace:
	case IsolationVCluster:
		if !k.Shared {
			return k, fmt.Errorf("target %q: isolation: %s needs a shared cluster (shared: true): "+
				"a project's own cluster is isolated already", target, IsolationVCluster)
		}
	default:
		return k, fmt.Errorf("target %q: isolation must be %s or %s, not %q",
			target, IsolationNamespace, IsolationVCluster, k.Isolation)
	}
	if k.Create == "" {
		k.Create = CreateIfMissing
	}
	if !ValidCreate(k.Create) {
		return k, fmt.Errorf("target %q: create must be %s or %s, not %q", target, CreateIfMissing, CreateNever, k.Create)
	}
	return k, nil
}

// Select returns the named target, or the default one when name is "".
func (f *File) Select(name string) (string, Target, error) {
	if name == "" {
		name = f.Default
	}
	if name == "" {
		if _, ok := f.Targets[DefaultTarget]; ok {
			name = DefaultTarget
		} else if len(f.Targets) == 1 {
			for n := range f.Targets {
				name = n
			}
		} else {
			return "", Target{}, fmt.Errorf(
				"several targets are defined (%v); pick one with -target, or set default in kind-compose.yml",
				f.TargetNames(),
			)
		}
	}
	t, ok := f.Targets[name]
	if !ok {
		return "", Target{}, fmt.Errorf("no target named %q (defined: %v)", name, f.TargetNames())
	}
	return name, t, nil
}

// TargetNames returns the defined target names, sorted.
func (f *File) TargetNames() []string {
	names := make([]string, 0, len(f.Targets))
	for n := range f.Targets {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
