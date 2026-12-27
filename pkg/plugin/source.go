// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package plugin is what a kind-compose source plugin imports: the source
// protocol family, the go-plugin glue for the SourcePlugin gRPC service
// (package sourcev1, generated from proto/kindcompose/source/v1), ServeSource
// for the plugin's side and OpenSource for kind-compose's. Launching, the
// handshake, protocol negotiation and shutdown are plugin-registry's shared
// host (github.com/blairham/plugin-registry/launch). The contract is
// docs/design-fragments.md.
package plugin

import (
	"context"
	"io"

	"github.com/blairham/plugin-registry/family"
	"github.com/blairham/plugin-registry/launch"
	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// A source plugin renders a project's fragments into compose services. Its
// cookie value is its own, so no other kind of plugin can be started as one.

// SourceProtocolVersion is the source contract's version.
const SourceProtocolVersion = 1

// SourceFamily is the source protocol family, as kind-compose registers it
// with the plugin registry: plugins published at kind-compose/source/<name>,
// protocol SourceProtocolVersion. It is to retire once fragments resolve
// through a shared resolver, so it takes no new versions.
var SourceFamily = family.Family{
	Name:      "kind-compose-source",
	Type:      "kind-compose/source",
	Protocols: []int{SourceProtocolVersion},
	Cookie:    family.Cookie{Key: "KIND_COMPOSE_PLUGIN", Value: "kind-compose-source-plugin"},
}

// SourceHandshake is the go-plugin handshake every source plugin answers:
// SourceFamily's cookie, at SourceProtocolVersion.
var SourceHandshake = goplugin.HandshakeConfig{
	ProtocolVersion:  SourceProtocolVersion,
	MagicCookieKey:   SourceFamily.Cookie.Key,
	MagicCookieValue: SourceFamily.Cookie.Value,
}

// SourceDispenseKey is the plugin kind a source plugin serves.
const SourceDispenseKey = "source"

// SourcePlugin adapts a SourcePluginServer to hashicorp/go-plugin.
type SourcePlugin struct {
	goplugin.NetRPCUnsupportedPlugin // gRPC only
	Impl                             sourcev1.SourcePluginServer
}

// GRPCServer registers the plugin's implementation.
func (p *SourcePlugin) GRPCServer(_ *goplugin.GRPCBroker, s *grpc.Server) error {
	sourcev1.RegisterSourcePluginServer(s, p.Impl)
	return nil
}

// GRPCClient returns the generated client.
func (p *SourcePlugin) GRPCClient(_ context.Context, _ *goplugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return sourcev1.NewSourcePluginClient(c), nil
}

// LaunchedAsSource reports whether kind-compose launched this process as a
// source plugin.
func LaunchedAsSource() bool { return launch.Launched(SourceFamily) }

// ServeSource serves impl to kind-compose and returns when kind-compose is
// done with it.
func ServeSource(impl sourcev1.SourcePluginServer) {
	launch.Serve(SourceFamily, SourceProtocolVersion, SourceDispenseKey, &SourcePlugin{Impl: impl}, nil)
}

// Source is a running source plugin process.
type Source struct {
	sourcev1.SourcePluginClient
	p *launch.Plugin
}

// Close stops the plugin process.
func (s *Source) Close() { s.p.Kill() }

// quiet drops go-plugin's own log: a source plugin's stderr still reaches
// OpenSource's.
var quiet = hclog.New(&hclog.LoggerOptions{Output: io.Discard, Level: hclog.Off})

// OpenSource starts the source plugin binary at path with env added to this
// process's environment; its own log lines go to stderr. It is go-plugin
// managed, so goplugin.CleanupClients stops it when kind-compose is
// interrupted before its Close runs (#104).
func OpenSource(ctx context.Context, path string, env []string, stderr io.Writer) (*Source, error) {
	m := launch.New(launch.Options{Host: "kind-compose", Stderr: stderr, Logger: quiet})
	p, err := m.Launch(ctx, launch.Spec{
		Family: SourceFamily, Path: path, Env: env, Dispense: SourceDispenseKey, Plugin: &SourcePlugin{},
	})
	if err != nil {
		return nil, err
	}
	c, err := launch.As[sourcev1.SourcePluginClient](p)
	if err != nil {
		p.Kill()
		return nil, err
	}
	return &Source{SourcePluginClient: c, p: p}, nil
}
