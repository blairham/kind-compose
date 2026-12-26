// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"fmt"
	"io"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/render"
)

// Session is a cluster someone else opened and hands kind-compose as a
// rest.Config: a stack-spec engine session, from a cluster provider. Like a
// context target it never creates, stops or deletes the cluster, and its
// volumes are claims run by controllers, since the cluster may be a real
// one whose nodes come and go. Unlike one it keeps nothing on this machine
// and runs no docker: nothing is built (stack-spec refuses a build before
// Up), and no port is published on a host (the engine offers none), so
// services are reached by their names inside the cluster.
type Session struct {
	config       *rest.Config
	name         string
	namespace    string
	volumeSize   string
	storageClass string
}

// SessionOptions are the settings a Session takes from its engine.
type SessionOptions struct {
	// Name names the cluster in messages.
	Name string
	// Namespace is where the project's objects live.
	Namespace string
	// VolumeSize is each claim's size; empty is config.DefaultVolumeSize.
	VolumeSize string
	// StorageClass is the claims' class; empty is the cluster's default.
	StorageClass string
}

// NewSession is a target on the cluster cfg reaches.
func NewSession(cfg *rest.Config, o SessionOptions) *Session {
	size := o.VolumeSize
	if size == "" {
		size = config.DefaultVolumeSize
	}
	return &Session{config: cfg, name: o.Name, namespace: o.Namespace, volumeSize: size, storageClass: o.StorageClass}
}

// Describe implements Target.
func (s *Session) Describe() string { return "cluster " + s.name }

// Namespace implements Target.
func (s *Session) Namespace() string { return s.namespace }

// NamespaceHoldsVolumes implements Target: volumes are claims.
func (s *Session) NamespaceHoldsVolumes() bool { return true }

// Up implements Target: the cluster is already up.
func (s *Session) Up(ctx context.Context, _ io.Writer, _ Requirements) (*Cluster, error) {
	return s.Connect(ctx)
}

// Connect implements Target.
func (s *Session) Connect(ctx context.Context) (*Cluster, error) {
	cs, err := kubernetes.NewForConfig(s.config)
	if err != nil {
		return nil, err
	}
	if _, err := cs.Discovery().ServerVersion(); err != nil {
		return nil, fmt.Errorf("reaching cluster %s: %w", s.name, err)
	}
	return &Cluster{Config: s.config, Namespace: s.namespace}, ctx.Err()
}

// Platform implements Target: nothing is built.
func (s *Session) Platform(context.Context) (string, error) { return "", nil }

// RenderOptions implements Target.
func (s *Session) RenderOptions(o *render.Options) {
	o.BindMounts = false
	o.ClaimVolumes = true
	o.ClaimSize = s.volumeSize
	o.StorageClass = s.storageClass
	o.NoNodePorts = true
	o.Controllers = true
}

// LoadImages implements Target: the cluster pulls every image from where
// its name says, and refuses one built here, which it has no way to reach.
func (s *Session) LoadImages(_ context.Context, _ io.Writer, req LoadRequest) error {
	for _, im := range req.Images {
		if im.Built {
			return fmt.Errorf(
				"cluster %s cannot run %s: an image built on this machine has no registry to reach it by",
				s.name,
				im.Source,
			)
		}
	}
	return nil
}

// ErrSessionPorts means a project publishes a host port on a session,
// which has no host to publish it on.
var ErrSessionPorts = errors.New("a session publishes no host ports")

// Publish implements Target: nothing can be published.
func (s *Session) Publish(_ context.Context, ports []Port) error {
	if len(ports) > 0 {
		return ErrSessionPorts
	}
	return nil
}

// Bindings implements Target: nothing is published.
func (s *Session) Bindings(context.Context) ([]Binding, error) { return nil, nil }

// Down implements Target: the cluster is the session's, and kind-compose
// holds nothing else.
func (s *Session) Down(context.Context, io.Writer, DownRequest) error { return nil }
