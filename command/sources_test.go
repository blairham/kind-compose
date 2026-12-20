// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcplugin "github.com/blairham/kind-compose/pkg/plugin"
	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// The test binary is also a fake source plugin: go-plugin launches it with
// the source handshake set, and TestMain serves fakeSource instead of running
// tests. It appends a line to $FAKE_SOURCE_LOG for every Render it answers.
func TestMain(m *testing.M) {
	if kcplugin.LaunchedAsSource() {
		kcplugin.ServeSource(fakeSource{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeSource struct {
	sourcev1.UnimplementedSourcePluginServer
}

// Render gives each instance one service, <instance>-1, whose image names the
// fragment version it was given, and checks it was given that version's layer.
func (fakeSource) Render(_ context.Context, r *sourcev1.RenderRequest) (*sourcev1.RenderResponse, error) {
	if f, err := os.OpenFile(os.Getenv("FAKE_SOURCE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, "Render") //nolint:errcheck // test log
		f.Close()                 //nolint:errcheck,gosec // test log
	}
	versions := map[string]string{}
	for _, fr := range r.GetFragments() {
		layer, err := os.ReadFile(fr.GetLayer())
		if err != nil {
			return nil, fmt.Errorf("layer %s: %w", fr.GetLayer(), err)
		}
		versions[fr.GetAddress()] = fr.GetVersion() + "/" + string(layer)
	}
	var b strings.Builder
	b.WriteString("services:\n")
	for _, in := range r.GetInstances() {
		fmt.Fprintf(&b, "  %s-1:\n    image: \"fake:%s\"\n", in.GetName(), versions[in.GetAddress()])
	}
	return &sourcev1.RenderResponse{Compose: []byte(b.String())}, nil
}

func TestConfigRendersFragmentsThroughTheSourcePlugin(t *testing.T) {
	p := newRegistryProject(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	log := filepath.Join(t.TempDir(), "source.log")
	t.Setenv("FAKE_SOURCE_LOG", log)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(self) //nolint:gosec // the test binary itself
	if err != nil {
		t.Fatal(err)
	}
	p.publishSourceBinary(t, "0.1.0", bin)
	p.publishFragment(t, "kafka", "2.0.0", "^0.1")
	p.useFragments(t)
	if err = os.WriteFile(filepath.Join(p.dir, "compose.yaml"),
		[]byte("services:\n  web:\n    image: web\n    depends_on: [events-1]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Before init nothing is pinned, and loading never pins a fragment.
	if _, errOut := registryCLI(t, 1, "config"); !strings.Contains(errOut, "run kind-compose init") {
		t.Fatalf("config before init: %s", errOut)
	}
	registryCLI(t, 0, "init")
	out, _ := registryCLI(t, 0, "config")
	if !strings.Contains(out, "events-1:") || !strings.Contains(out, "fake:2.0.0/kafka 2.0.0") ||
		!strings.Contains(out, "web:") {
		t.Fatalf("config does not show the rendered fragment beside the project's service:\n%s", out)
	}
	registryCLI(t, 0, "config")
	if b, _ := os.ReadFile(log); strings.Count(string(b), "Render") != 1 {
		t.Fatalf("an unchanged project rendered again; the plugin answered %d times", strings.Count(string(b), "Render"))
	}
	t.Setenv(renderVerifyEnv, "1")
	registryCLI(t, 0, "config")
	if b, _ := os.ReadFile(log); strings.Count(string(b), "Render") != 2 {
		t.Fatal("verify mode did not render again")
	}
}
