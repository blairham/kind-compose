// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"fmt"

	"github.com/blairham/cluster-providers/cluster"
	"go.yaml.in/yaml/v3"
)

// A kind-aws file that adopts a vcluster (vcluster:, #144) runs the project
// inside that vcluster: the backend's provider is the existing provider on
// the vcluster's host, and the vcluster layer, opened over it with the
// backend's vcluster options (the file's hostNamespace), finds the
// vcluster by its name, adopting it when kind-compose did not make it. The
// project runs there as on a context target (Remote), on the kubeconfig of
// the vcluster's session. The vcluster is never deleted.

// adoptsVCluster reports whether the backend runs in a vcluster a kind-aws
// file adopts.
func (b *Backend) adoptsVCluster() bool { return b.block.VCluster != "" }

func (b *Backend) vclusterRef() cluster.Ref { return cluster.Ref{Name: b.block.VCluster} }

// layer is the vcluster layer on p, the host's provider, with the
// backend's vcluster options.
func (b *Backend) layer(ctx context.Context, p cluster.Provider) (cluster.Provider, error) {
	if b.rt == nil {
		return nil, errors.New("an adopted vcluster needs the vcluster provider, and no runtime was given")
	}
	raw, err := optionsYAML(b.res.VClusterOptions.Value)
	if err != nil {
		return nil, err
	}
	name := cluster.VClusterLayer()
	d, err := b.rt.Provider(ctx, name)
	if err != nil {
		return nil, err
	}
	o, err := driverOptions(d, raw)
	if err != nil {
		return nil, err
	}
	return b.rt.Providers.OpenOn(ctx, name, p, b.ref, o, b.rt.Settings())
}

// openAdopted finds the adopted vcluster on the host (with ensure, has the
// layer ensure it, adopting it), opens its session, kept for the process,
// and writes its kubeconfig for the inner context target. Without ensure
// a missing vcluster is ErrNotRunning. p is the host's provider; nil opens
// it.
func (b *Backend) openAdopted(ctx context.Context, p cluster.Provider, ensure bool) error {
	if b.vcSession != nil {
		return nil
	}
	if p == nil {
		var err error
		if p, err = b.open(ctx, nil); err != nil {
			return err
		}
	}
	vp, err := b.layer(ctx, p)
	if err != nil {
		return err
	}
	ref := b.vclusterRef()
	if ensure {
		if _, err = vp.Ensure(ctx, cluster.Request{Ref: ref, Adopt: b.block.Adopt}); err != nil {
			return fmt.Errorf("vcluster %s: %w", ref.Name, err)
		}
	} else {
		switch _, err = vp.Lookup(ctx, ref); {
		case errors.Is(err, cluster.ErrNotFound):
			return ErrNotRunning
		case err != nil:
			return err
		}
	}
	s, err := vp.Open(ctx, ref)
	if err != nil {
		return err
	}
	if err := b.writeSessionKubeconfig(ctx, s); err != nil {
		_ = s.Close() //nolint:errcheck // the kubeconfig failed already
		return err
	}
	b.vcSession = s
	return nil
}

// optionsYAML is a vcluster options value as YAML: a plugin's options as
// data, or any other value marshaled.
func optionsYAML(o any) ([]byte, error) {
	switch v := o.(type) {
	case nil:
		return nil, nil
	case interface{ YAML() ([]byte, error) }:
		return v.YAML()
	}
	return yaml.Marshal(o)
}
