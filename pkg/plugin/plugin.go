// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package plugin is what a kind-compose target provider imports: the
// handshake, the go-plugin glue for the TargetProvider gRPC service
// (package targetv1, generated from proto/kindcompose/target/v1), Serve for
// the provider's side and Open for kind-compose's. The contract is
// docs/design-target-providers.md.
//
// A provider binary is also its tool's own CLI. It serves the contract only
// when kind-compose launched it, which Launched reports:
//
//	func main() {
//		if plugin.Launched() {
//			plugin.Serve(&provider{})
//			return
//		}
//		os.Exit(cli.Run(os.Args[1:]))
//	}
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

	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
)

// ProtocolVersion is the contract's version. It changes only for a change an
// older host or provider cannot read.
const ProtocolVersion = 1

// Handshake is the go-plugin handshake every target provider answers.
var Handshake = goplugin.HandshakeConfig{
	ProtocolVersion:  ProtocolVersion,
	MagicCookieKey:   "KIND_COMPOSE_PLUGIN",
	MagicCookieValue: "kind-compose-target-provider",
}

// DispenseKey is the plugin kind a target provider serves.
const DispenseKey = "target"

// TargetPlugin adapts a TargetProviderServer to hashicorp/go-plugin.
type TargetPlugin struct {
	goplugin.NetRPCUnsupportedPlugin // gRPC only
	Impl                             targetv1.TargetProviderServer
}

// GRPCServer registers the provider's implementation.
func (p *TargetPlugin) GRPCServer(_ *goplugin.GRPCBroker, s *grpc.Server) error {
	targetv1.RegisterTargetProviderServer(s, p.Impl)
	return nil
}

// GRPCClient returns the generated client.
func (p *TargetPlugin) GRPCClient(_ context.Context, _ *goplugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return targetv1.NewTargetProviderClient(c), nil
}

// Launched reports whether kind-compose launched this process as a plugin.
func Launched() bool {
	return os.Getenv(Handshake.MagicCookieKey) == Handshake.MagicCookieValue
}

// Serve serves impl to kind-compose and returns when kind-compose is done
// with it.
func Serve(impl targetv1.TargetProviderServer) {
	goplugin.Serve(&goplugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         map[string]goplugin.Plugin{DispenseKey: &TargetPlugin{Impl: impl}},
		GRPCServer:      goplugin.DefaultGRPCServer,
		// go-plugin logs its own handshake at debug to stderr, which the host
		// copies into the user's output.
		Logger: hclog.NewNullLogger(),
	})
}

// Provider is a running provider process.
type Provider struct {
	targetv1.TargetProviderClient
	client *goplugin.Client
}

// Close stops the provider process.
func (p *Provider) Close() { p.client.Kill() }

// Open starts the provider binary at path with env added to this process's
// environment; its own log lines go to stderr.
func Open(ctx context.Context, path string, env []string, stderr io.Writer) (*Provider, error) {
	cmd := exec.CommandContext(ctx, path) //nolint:gosec // a verified, pinned plugin
	cmd.Env = append(os.Environ(), env...)
	client := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig:  Handshake,
		Plugins:          map[string]goplugin.Plugin{DispenseKey: &TargetPlugin{}},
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
		return nil, fmt.Errorf("starting provider %s: %w", path, err)
	}
	raw, err := rpc.Dispense(DispenseKey)
	if err != nil {
		client.Kill()
		return nil, fmt.Errorf("provider %s: %w", path, err)
	}
	c, ok := raw.(targetv1.TargetProviderClient)
	if !ok {
		client.Kill()
		return nil, errors.New("provider " + path + " does not serve the target provider contract")
	}
	return &Provider{TargetProviderClient: c, client: client}, nil
}

// Stream reads a streaming call to its end: every progress line goes to
// progress, and the EnsureResult, if one came, is returned.
func Stream(s grpc.ServerStreamingClient[targetv1.Event], progress func(string)) (*targetv1.EnsureResult, error) {
	var result *targetv1.EnsureResult
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		switch e := ev.GetEvent().(type) {
		case *targetv1.Event_Progress:
			progress(e.Progress.GetLine())
		case *targetv1.Event_Result:
			result = e.Result
		}
	}
}
