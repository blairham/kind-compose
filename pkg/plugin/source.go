// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package plugin is what a kind-compose source plugin imports: the
// handshake, the go-plugin glue for the SourcePlugin gRPC service (package
// sourcev1, generated from proto/kindcompose/source/v1), ServeSource for the
// plugin's side and OpenSource for kind-compose's. The contract is
// docs/design-fragments.md.
package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// A source plugin renders a project's fragments into compose services. Its
// cookie value is its own, so no other kind of plugin can be started as one.

// SourceProtocolVersion is the source contract's version.
const SourceProtocolVersion = 1

// SourceHandshake is the go-plugin handshake every source plugin answers.
var SourceHandshake = goplugin.HandshakeConfig{
	ProtocolVersion:  SourceProtocolVersion,
	MagicCookieKey:   "KIND_COMPOSE_PLUGIN",
	MagicCookieValue: "kind-compose-source-plugin",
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
func LaunchedAsSource() bool {
	return os.Getenv(SourceHandshake.MagicCookieKey) == SourceHandshake.MagicCookieValue
}

// ServeSource serves impl to kind-compose and returns when kind-compose is
// done with it.
func ServeSource(impl sourcev1.SourcePluginServer) {
	goplugin.Serve(&goplugin.ServeConfig{
		HandshakeConfig: SourceHandshake,
		Plugins:         map[string]goplugin.Plugin{SourceDispenseKey: &SourcePlugin{Impl: impl}},
		GRPCServer:      goplugin.DefaultGRPCServer,
		Logger:          hclog.NewNullLogger(),
	})
}

// Source is a running source plugin process.
type Source struct {
	sourcev1.SourcePluginClient
	client *goplugin.Client
}

// Close stops the plugin process.
func (s *Source) Close() { s.client.Kill() }

// OpenSource starts the source plugin binary at path with env added to this
// process's environment; its own log lines go to stderr.
func OpenSource(ctx context.Context, path string, env []string, stderr io.Writer) (*Source, error) {
	cmd := exec.CommandContext(ctx, path) //nolint:gosec // a verified, pinned plugin
	cmd.Env = append(os.Environ(), env...)
	client := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig:  SourceHandshake,
		Plugins:          map[string]goplugin.Plugin{SourceDispenseKey: &SourcePlugin{}},
		Cmd:              cmd,
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		Logger:           hclog.New(&hclog.LoggerOptions{Output: io.Discard, Level: hclog.Off}),
		Stderr:           stderr,
		// Managed, so goplugin.CleanupClients kills it when kind-compose is
		// interrupted before its Close runs (#104).
		Managed: true,
	})
	rpc, err := client.Client()
	if err != nil {
		client.Kill()
		return nil, fmt.Errorf("starting source plugin %s: %w", path, err)
	}
	raw, err := rpc.Dispense(SourceDispenseKey)
	if err != nil {
		client.Kill()
		return nil, fmt.Errorf("source plugin %s: %w", path, err)
	}
	c, ok := raw.(sourcev1.SourcePluginClient)
	if !ok {
		client.Kill()
		return nil, errors.New("plugin " + path + " does not serve the source plugin contract")
	}
	return &Source{SourcePluginClient: c, client: client}, nil
}
