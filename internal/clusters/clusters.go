// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package clusters is where kind-compose's clusters come from: the
// cluster-providers drivers it ships with, registered with stack-spec's
// backends package beside kind-compose's engine entry and its own block, so
// backends.yaml and the backend flags are checked against one set of names
// and option schemas.
package clusters

import (
	"context"
	"os"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/cluster-providers/eks"
	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/k3s"
	"github.com/blairham/cluster-providers/kind"
	kindaws "github.com/blairham/kind-aws/provider"
	"github.com/blairham/stack-spec/backends"
)

// Owner is the owner mark on every cluster kind-compose creates through a
// provider: Delete is refused for any other.
const Owner = "kind-compose"

// Engine is kind-compose's name as a stack-spec engine.
const Engine = "kind-compose"

// BlockName is kind-compose's own block in a backend (blocks.kind-compose).
const BlockName = "kind-compose"

// EngineOptions are the engine's options in backends.yaml (a backend's
// engine options) and on the command line.
type EngineOptions struct {
	// VolumeSize is the size of each named volume's claim; empty means 1Gi.
	VolumeSize string `yaml:"volumeSize" long:"volume-size" value-name:"SIZE" description:"size of each named volume's claim"`
	// StorageClass is the claims' StorageClass; empty means the cluster's
	// default.
	StorageClass string `yaml:"storageClass" long:"storage-class" value-name:"NAME" description:"StorageClass of the volumes' claims"`
}

// EngineEntry describes the engine to stack-spec's backends package.
func EngineEntry() backends.Entry {
	return backends.Entry{Name: Engine, Options: func() any { return &EngineOptions{} }}
}

// Block is what the CLI needs of a backend that neither the provider nor
// the engine says: which cluster, and how a project on it is reached.
type Block struct {
	Publish   *Publish `yaml:"publish"`
	Cluster   string   `yaml:"cluster"`
	Create    string   `yaml:"create"`
	Namespace string   `yaml:"namespace"`
	Registry  string   `yaml:"registry"`
	// Own says the cluster is the project's own, as a kind-compose.yml kind
	// target that is not shared: up recreates it to mount a bind outside
	// what it mounts (named volumes carried across), adopts one an earlier
	// release made for this project, and down -v deletes it. Only a cluster
	// kind-compose made is ever deleted.
	Own bool `yaml:"own"`
	// ServicesFile is a kind-aws file whose data services the project gets
	// in its namespace on whatever cluster the provider gives: a
	// kind-compose.yml kind-aws target whose file adopts a cluster by its
	// context. Only FromTarget sets it; backends.yaml cannot.
	ServicesFile string `yaml:"-"`
}

// Publish is a backend's publish block, as kind-compose.yml's.
type Publish struct {
	Annotations       map[string]string `yaml:"annotations"`
	Type              string            `yaml:"type"`
	Name              string            `yaml:"name"`
	LoadBalancerClass string            `yaml:"loadBalancerClass"`
}

// Drivers returns the cluster providers kind-compose ships with: kind,
// existing, k3s, eks and kind-aws.
func Drivers() (*cluster.Registry, error) {
	r := cluster.NewRegistry()
	for _, d := range []cluster.Driver{kind.Driver(), existing.Driver(), k3s.Driver(), eks.Driver(loadAWS), kindaws.Driver()} {
		if err := r.Register(d); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// loadAWS is the AWS SDK's own configuration loader: the CLI, unlike the
// library, may read the environment and the shared files.
func loadAWS(ctx context.Context, region, profile string) (aws.Config, error) {
	opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(region)}
	if profile != "" {
		opts = append(opts, awsconfig.WithSharedConfigProfile(profile))
	}
	return awsconfig.LoadDefaultConfig(ctx, opts...)
}

// Registry returns the stack-spec backends registry for drivers: every
// cluster provider, kind-compose's engine, and its block. The vcluster
// layer takes no options here.
func Registry(drivers *cluster.Registry) (*backends.Registry, error) {
	b := backends.NewRegistry()
	if err := drivers.AddTo(b); err != nil {
		return nil, err
	}
	if err := b.AddEngine(EngineEntry()); err != nil {
		return nil, err
	}
	if err := b.AddBlock(backends.BlockDecoder{Name: BlockName, New: func() any { return &Block{} }}); err != nil {
		return nil, err
	}
	return b, nil
}

// Flags are the backend flags the CLI takes. kind-compose fills
// stack-spec's flags by hand rather than through its go-flags groups: a
// provider's option flags would clash with the general ones (kind-aws's
// --config with kind-compose's own), so provider options come from
// backends.yaml only.
type Flags struct {
	Backend    string
	Cluster    string
	VCluster   bool
	NoVCluster bool
}

// Given reports whether any backend flag was given.
func (f Flags) Given() bool { return f.Backend != "" || f.Cluster != "" || f.VCluster || f.NoVCluster }

// UserFile is the user's backends.yaml: kind-compose/backends.yaml in the
// user's config directory.
func UserFile() (dir, name string, err error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(base, "kind-compose"), backends.FileName(), nil
}

// ProjectFile reports whether dir holds a backends.yaml.
func ProjectFile(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, backends.FileName()))
	return err == nil
}

// Resolve resolves the backend for a project in dir: its backends.yaml,
// the user's, the flags, and record, how the environment was made when it
// exists.
func Resolve(
	ctx context.Context,
	reg *backends.Registry,
	dir string,
	f Flags,
	record *backends.Record,
) (*backends.Resolved, error) {
	project, err := load(ctx, dir, backends.FileName())
	if err != nil {
		return nil, err
	}
	var user *backends.File
	if udir, uname, uerr := UserFile(); uerr == nil {
		if user, err = load(ctx, udir, uname); err != nil {
			return nil, err
		}
	}
	res, err := backends.Resolve(backends.Input{
		Flags:   &backends.Flags{Backend: f.Backend, Cluster: f.Cluster, VCluster: f.VCluster, NoVCluster: f.NoVCluster},
		Project: project,
		User:    user,
		Record:  record,
	}, reg)
	if err != nil {
		return nil, err
	}
	if res.Engine.Value != "" && res.Engine.Value != Engine {
		return nil, &EngineError{Engine: res.Engine.Value, Layer: res.Engine.Layer}
	}
	return res, nil
}

// load reads dir/name; a missing file is an empty one.
func load(ctx context.Context, dir, name string) (*backends.File, error) {
	return backends.Load(ctx, os.DirFS(dir), name)
}

// EngineError is a backend naming another engine: kind-compose's commands
// run kind-compose only.
type EngineError struct {
	Engine string
	Layer  backends.Layer
}

func (e *EngineError) Error() string {
	return "the backend's engine is " + e.Engine + " (from the " + string(e.Layer) +
		"), and kind-compose's commands run only the " + Engine + " engine"
}
