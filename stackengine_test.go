// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package kindcompose_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/conformance"
	"github.com/blairham/stack-spec/engine"
	"github.com/blairham/stack-spec/stack"

	kindcompose "github.com/blairham/kind-compose"
)

// The real-cluster suite runs when this names a kubeconfig for a scratch
// cluster the test may change: CI's kind cluster. Locally it is skipped, so
// no test reaches a real cluster or reads the user's kubeconfig.
const conformanceEnv = "KIND_COMPOSE_CONFORMANCE_KUBECONFIG"

type fileSession struct {
	kubeconfig []byte
}

func (fileSession) Cluster() engine.Cluster {
	return engine.Cluster{Provider: "kind", Name: "conformance", ID: "conformance"}
}

func (s fileSession) Kubeconfig(context.Context) ([]byte, error) { return s.kubeconfig, nil }

// TestConformance runs stack-spec's engine suite on a real cluster.
func TestConformance(t *testing.T) {
	path := os.Getenv(conformanceEnv)
	if path == "" {
		t.Skipf("%s names no kubeconfig for a scratch cluster", conformanceEnv)
	}
	kc, err := os.ReadFile(path) //nolint:gosec // CI's scratch cluster
	if err != nil {
		t.Fatal(err)
	}
	conformance.Engine(t, conformance.EngineHarness{
		Driver:  kindcompose.Driver(),
		Session: func(context.Context) (engine.Session, error) { return fileSession{kubeconfig: kc}, nil },
		Service: conformance.Service{
			Image:   "busybox:1.37",
			Command: []string{"httpd", "-f", "-p", "8080"},
			Port:    8080,
			Exec:    []string{"true"},
		},
	})
}

// TestEntryConformance checks the backends entry: its options decode
// strictly from backends.yaml.
func TestEntryConformance(t *testing.T) {
	conformance.Entry(t, backends.KindEngine, kindcompose.Entry())
}

func decode(t *testing.T, doc string) *stack.Stack {
	t.Helper()
	s, err := stack.Decode("stack.yaml", []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func check(t *testing.T, doc string) error {
	t.Helper()
	eng, err := kindcompose.Driver().Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	return eng.Check(t.Context(), decode(t, doc), nil)
}

// A kubernetes block is refused before anything runs, with stack-spec's
// typed error naming the service: never ignored.
func TestCheckRefusesAKubernetesBlock(t *testing.T) {
	err := check(t, "services:\n  web:\n    image: nginx\n    kubernetes: {}\n")
	var be *engine.BlockError
	if !errors.As(err, &be) || be.Kind != stack.Kubernetes || be.Service != "web" {
		t.Fatalf("Check = %v, want a *engine.BlockError for web's kubernetes block", err)
	}
}

// What kind-compose cannot honor on a session is a typed refusal too: a
// build and a host port (capabilities it lacks), a bind mount and a secret
// as a file (its own check), each named.
func TestCheckRefusesWhatComposeCannotHonor(t *testing.T) {
	err := check(t, `services:
  web:
    image: nginx
    build: {context: .}
    ports: [{container: 80, host: 8080}]
    volumes: [{type: bind, source: ./site, target: /usr/share/nginx/html}]
    secrets: {TLS: {ref: tls, file: /etc/tls/key}}
`)
	var ce *engine.CheckError
	if !errors.As(err, &ce) {
		t.Fatalf("Check = %v, want a *engine.CheckError", err)
	}
	missing := map[engine.Feature]bool{}
	for _, p := range ce.Problems {
		var capErr *engine.CapabilityError
		if errors.As(p, &capErr) {
			missing[capErr.Feature] = true
		}
	}
	if !missing[engine.FeatureBuild] || !missing[engine.FeatureHostPorts] {
		t.Errorf("capability problems = %v, want build and host-ports", ce.Problems)
	}
	for _, want := range []string{"bind mount of", "secret TLS is mounted as a file"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Check = %v, want it to say %q", err, want)
		}
	}
}

// A compose block is claimed and checked strictly: a known key passes, an
// unknown one or a bad restart is refused.
func TestCheckDecodesComposeBlocks(t *testing.T) {
	ok := "services:\n  web:\n    image: nginx\n    compose: {restart: always, user: \"1000\", stopGracePeriod: 30s}\n"
	if err := check(t, ok); err != nil {
		t.Errorf("Check of a valid compose block = %v", err)
	}
	for _, bad := range []string{"{restart: sometimes}", "{stopGracePeriod: soon}", "{privileged: true}"} {
		doc := "services:\n  web:\n    image: nginx\n    compose: " + bad + "\n"
		if err := check(t, doc); err == nil {
			t.Errorf("Check of compose: %s passed", bad)
		}
	}
}

func TestCapabilitiesClaimComposeOnly(t *testing.T) {
	eng, err := kindcompose.Driver().Open(&kindcompose.EngineOptions{VolumeSize: "2Gi"})
	if err != nil {
		t.Fatal(err)
	}
	c := eng.Capabilities()
	if !c.Claims(stack.Compose) || c.Claims(stack.Kubernetes) {
		t.Errorf("blocks = %v, want compose alone", c.Blocks)
	}
	if c.Has(engine.FeatureBuild) || c.Has(engine.FeatureHostPorts) || !c.Has(engine.FeatureReadiness) {
		t.Errorf("features = %v", c.Features)
	}
	if _, err := kindcompose.Driver().Open("volumeSize: 2Gi"); err == nil {
		t.Error("Open took options of the wrong type")
	}
}

// dockerSession is a session of kind docker, which kind-compose never runs on.
type dockerSession struct{}

func (dockerSession) Cluster() engine.Cluster { return engine.Cluster{Provider: "docker"} }
func (dockerSession) Kubeconfig(context.Context) ([]byte, error) {
	return nil, engine.ErrNotKubernetes
}
func (dockerSession) Kind() engine.SessionKind { return engine.SessionDocker }

// A docker session is refused by Check, with stack-spec's SessionKindError.
func TestCheckRefusesADockerSession(t *testing.T) {
	eng, err := kindcompose.Driver().Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	err = eng.Check(t.Context(), decode(t, "services:\n  web:\n    image: nginx\n"), dockerSession{})
	var se *engine.SessionKindError
	if !errors.As(err, &se) || se.Engine != kindcompose.EngineName {
		t.Fatalf("Check on a docker session = %v, want a *engine.SessionKindError", err)
	}
}
