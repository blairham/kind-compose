// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"encoding/json"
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
	resp := &sourcev1.RenderResponse{}
	b.WriteString("services:\n")
	for _, in := range r.GetInstances() {
		svc := "services." + in.GetName() + "-1"
		fmt.Fprintf(&b, "  %s-1:\n    image: \"fake:%s\"\n    environment:\n", in.GetName(), versions[in.GetAddress()])
		fmt.Fprintf(&b, "      PRESET: %q\n", r.GetPreset().GetName())
		size := &sourcev1.Provenance{Path: svc + ".environment.SIZE", Settings: []*sourcev1.Setting{
			{Layer: "defaults", ValueJson: []byte(`"1"`)},
		}}
		value := "1"
		var with map[string]json.RawMessage
		if set := r.GetCli().GetWithJson()[in.GetName()]; set != nil {
			if err := json.Unmarshal(set, &with); err != nil {
				return nil, err
			}
		}
		if set, ok := with["size"]; ok {
			size.Settings = append(size.Settings, &sourcev1.Setting{Layer: "cli", ValueJson: set})
			value = string(set)
		}
		fmt.Fprintf(&b, "      SIZE: %q\n", value)
		resp.Provenance = append(resp.Provenance, size)
		if resp.Outputs == nil {
			resp.Outputs = map[string]string{}
		}
		resp.Outputs[in.GetName()+".bootstrap"] = in.GetName() + "-1:9092"
	}
	resp.Compose = []byte(b.String())
	return resp, nil
}

// Inspect describes every fragment alike.
func (fakeSource) Inspect(_ context.Context, r *sourcev1.InspectRequest) (*sourcev1.InspectResponse, error) {
	return &sourcev1.InspectResponse{
		Inputs: []*sourcev1.Input{
			{Name: "size", Type: "int", DefaultJson: []byte("1"), Description: "brokers at " + r.GetFragment().GetVersion()},
		},
		Features: []*sourcev1.Feature{{Name: "sasl", On: true, Description: "authenticate clients"}},
		Outputs:  []*sourcev1.Output{{Name: "bootstrap", Description: "the broker address"}},
	}, nil
}

func TestFragmentsCommands(t *testing.T) {
	p := newRegistryProject(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("FAKE_SOURCE_LOG", filepath.Join(t.TempDir(), "source.log"))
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
	cfg := filepath.Join(p.dir, "kind-compose.yml")
	b, err := os.ReadFile(cfg) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cfg, append(b, "presets:\n  small: {}\n  big: {}\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(
		filepath.Join(p.dir, "compose.yaml"),
		[]byte("services:\n  web:\n    image: web\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	registryCLI(t, 0, "init")

	out, _ := registryCLI(t, 0, "fragments", "list")
	if !strings.Contains(out, "events") || !strings.Contains(out, "ghcr.io/blairham/kind-compose/fragment/kafka") ||
		!strings.Contains(out, "2.0.0") {
		t.Fatalf("fragments list:\n%s", out)
	}

	for _, name := range []string{"events", "kind-compose/fragment/kafka"} {
		out, _ = registryCLI(t, 0, "fragments", "show", name)
		if !strings.Contains(out, "brokers at 2.0.0") || !strings.Contains(out, "sasl") ||
			!strings.Contains(out, "bootstrap") {
			t.Fatalf("fragments show %s:\n%s", name, out)
		}
	}
	if _, errOut := registryCLI(
		t,
		1,
		"fragments",
		"show",
		"kind-compose/fragment/nope",
	); !strings.Contains(
		errOut,
		"not in kind-compose.lock",
	) {
		t.Fatalf("show of an unpinned fragment: %s", errOut)
	}

	// --set reaches the plugin as the cli layer: the render and why both show it.
	out, _ = registryCLI(t, 0, "config", "--set", "events.size=3")
	if !strings.Contains(out, "SIZE: \"3\"") {
		t.Fatalf("config --set did not reach the render:\n%s", out)
	}
	out, _ = registryCLI(t, 0, "fragments", "why", "--set", "events.size=3", "services.events-1")
	if !strings.Contains(out, "services.events-1.environment.SIZE") || !strings.Contains(out, "cli") ||
		!strings.Contains(out, "3   (wins)") {
		t.Fatalf("fragments why:\n%s", out)
	}
	if _, errOut := registryCLI(t, 1, "fragments", "why", "services.nope"); !strings.Contains(errOut, "no layer set") {
		t.Fatalf("why of an unset path: %s", errOut)
	}
	if _, errOut := registryCLI(
		t,
		1,
		"config",
		"--set",
		"nope.size=3",
	); !strings.Contains(
		errOut,
		`no fragment instance "nope"`,
	) {
		t.Fatalf("--set for an unknown instance: %s", errOut)
	}
	if _, errOut := registryCLI(t, 1, "config", "--preset", "huge"); !strings.Contains(errOut, "no such preset") {
		t.Fatalf("an unknown --preset: %s", errOut)
	}

	out, _ = registryCLI(t, 0, "fragments", "diff", "small", "big")
	if !strings.Contains(out, `-      PRESET: "small"`) || !strings.Contains(out, `+      PRESET: "big"`) {
		t.Fatalf("fragments diff:\n%s", out)
	}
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
		[]byte("services:\n  web:\n    image: web\n    depends_on: [events-1]\n"+
			"    environment:\n      KAFKA: ${FRAGMENT_EVENTS_BOOTSTRAP}\n"), 0o600); err != nil {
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
	// The fragment's output reaches the project's own service, from the
	// cache as from the plugin.
	for range 2 {
		if out, _ = registryCLI(t, 0, "config"); !strings.Contains(out, "KAFKA: events-1:9092") {
			t.Fatalf("the project's ${FRAGMENT_EVENTS_BOOTSTRAP} did not get the fragment's output:\n%s", out)
		}
	}
	if b, _ := os.ReadFile(log); strings.Count(string(b), "Render") != 1 {
		t.Fatalf("an unchanged project rendered again; the plugin answered %d times", strings.Count(string(b), "Render"))
	}
	t.Setenv(renderVerifyEnv, "1")
	registryCLI(t, 0, "config")
	if b, _ := os.ReadFile(log); strings.Count(string(b), "Render") != 2 {
		t.Fatal("verify mode did not render again")
	}
}
