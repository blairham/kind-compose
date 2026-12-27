// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package target is where a project runs: a kind cluster kind-compose owns,
// or (later) an existing cluster reached through an explicit kube context.
//
// Everything that differs between the two lives behind Target: how the
// cluster comes up, how images reach it, where named volumes live, and how
// published ports reach this machine. The engine above it is the same for
// both.
package target

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"k8s.io/client-go/rest"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
)

// ErrNotRunning means the target's cluster does not exist or is stopped.
var ErrNotRunning = errors.New("not running")

// Cluster is a connection to a running cluster.
type Cluster struct {
	Config *rest.Config
	// Host is the cluster a virtual cluster runs in, with the namespace
	// that holds it; nil when this is not a virtual cluster.
	Host *Cluster
	// VCluster names the virtual cluster when this is one.
	VCluster   string
	Namespace  string
	Kubeconfig string
	Context    string
}

// Requirements are what the project needs from the cluster's nodes.
type Requirements struct {
	// Create overrides the target's create setting for this run
	// (config.CreateIfMissing or config.CreateNever); "" keeps it.
	Create string
	// Binds are host paths bind-mounted into services.
	Binds []string
	// DryRun reports what Up would do to the cluster without doing it. Up
	// then returns ErrNotRunning when there is no running cluster to reach
	// yet (it would be created, started or recreated first).
	DryRun bool
}

// DownRequest is what `down` asks of a target.
type DownRequest struct {
	// VolumeNames are the project's own named volumes (resolved names,
	// external ones excluded), removed when Volumes is set.
	VolumeNames []string
	// Images are the images `down --rmi` removes. A kind cluster that stays
	// up (a shared one) drops them from its node too, or every project that
	// builds would leave a copy there forever.
	Images []string
	// Volumes removes named volumes as well (`down -v`).
	Volumes bool
	// DryRun reports what Down would do without doing it.
	DryRun bool
}

// LoadRequest is what LoadImages is asked to make available.
type LoadRequest struct {
	Images []Image
	// Fills are named volumes to fill from an image while they are empty, as
	// Docker does (render.Fill); the first for a volume wins. A target whose
	// volumes are claims leaves them to the cluster.
	Fills []Fill
	// DryRun reports what would be loaded or pushed without doing it.
	DryRun bool
}

// Image is one service's image, as docker knows it and as the cluster pulls
// it.
type Image struct {
	Source string // docker's name
	Ref    string // what the pods pull
	Built  bool   // built here, by a build: section
}

// Port is a published port with the NodePort Kubernetes assigned it.
type Port struct {
	render.PublishedPort
	NodePort int32
}

// Binding is a published port as reachable from this machine.
type Binding struct {
	Service  string
	Protocol string
	HostIP   string
	HostPort string
	Target   uint32
}

// Target is one place a project can run.
// ProviderDescriber is a target whose provider describes what it installed
// beside the project: kind-compose describe adds it as "provider".
type ProviderDescriber interface {
	ProviderDescription(ctx context.Context) (json.RawMessage, error)
}

// Outputter is a target whose provider offers values the compose files may
// interpolate (docs/design-target-providers.md, *Outputs*). They depend on
// the provider's file alone, so no cluster is needed.
type Outputter interface {
	Outputs(ctx context.Context) (prefix string, outputs map[string]string, err error)
}

// ServiceProvider is a target whose provider offers services a project's
// fragments may use in place of a fragment (docs/design-fragments.md,
// *Instances a target provides*). Like outputs, they need no cluster.
type ServiceProvider interface {
	Provided(ctx context.Context) (map[string]*targetv1.ProvidedService, error)
}

type Target interface {
	// Describe names the target for messages, e.g. "kind cluster kind-compose-app".
	Describe() string
	// Up creates or starts the cluster and connects to it.
	Up(ctx context.Context, w io.Writer, req Requirements) (*Cluster, error)
	// Connect connects to the running cluster, or returns ErrNotRunning.
	Connect(ctx context.Context) (*Cluster, error)
	// Namespace is where the project's objects live.
	Namespace() string
	// Platform is the os/arch images are built for ("linux/amd64"), or ""
	// for docker's default. Only valid after Up.
	Platform(ctx context.Context) (string, error)
	// RenderOptions fills the target-specific half of render.Options.
	RenderOptions(o *render.Options)
	// LoadImages makes the project's images available to the cluster.
	LoadImages(ctx context.Context, w io.Writer, req LoadRequest) error
	// NamespaceHoldsVolumes: named volumes live in the namespace (as
	// claims), so down keeps the namespace unless it removes volumes too.
	NamespaceHoldsVolumes() bool
	// Publish makes ports reachable from this machine, replacing any
	// previously published set.
	Publish(ctx context.Context, ports []Port) error
	// Bindings reports what is published.
	Bindings(ctx context.Context) ([]Binding, error)
	// Down releases what the project holds on the target: an owned cluster
	// is stopped (deleted with Volumes); a shared one keeps running.
	Down(ctx context.Context, w io.Writer, req DownRequest) error
}

// New returns the target for a kind-compose.yml target entry. providers
// resolves a provider: target's plugin; nil refuses provider targets.
func New(project, name string, t config.Target, providers Providers) (Target, error) {
	if t.Provider != "" {
		return NewProvider(project, name, t, providers)
	}
	if t.Kind != nil {
		k, err := NewKind(project, t.Kind)
		if err != nil || t.Kind.Isolation != config.IsolationVCluster {
			return k, err
		}
		return NewVCluster(k)
	}
	return NewRemote(project, t)
}

// StateDir is where kind-compose keeps per-project state:
// $XDG_DATA_HOME/kind-compose, else ~/.local/share/kind-compose.
func StateDir() (string, error) {
	if d := os.Getenv("KIND_COMPOSE_STATE_DIR"); d != "" {
		return d, nil
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "kind-compose"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "kind-compose"), nil
}

// Fill is a named volume to fill from Image's directory at Path while it is
// empty (render.Fill).
type Fill struct {
	Volume string
	Image  string // as the pods pull it
	Path   string
}
