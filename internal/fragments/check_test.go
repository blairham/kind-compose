// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/fragments"
)

const allowed = `services:
  kafka-1:
    image: kafka:3
    ports: ["9092", {target: 9093}]
    volumes: [data:/var/lib/kafka, {type: volume, source: data, target: /x}]
    configs: [server]
  kafka-ui: {image: ui}
volumes: {data: {}}
configs: {server: {file: /cache/kafka/server.properties}}
`

func TestCheckAllowsAServiceContract(t *testing.T) {
	names, err := fragments.Check([]byte(allowed))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"kafka-1", "kafka-ui"}) {
		t.Fatalf("services = %v", names)
	}
}

func TestCheckRefusesPlacement(t *testing.T) {
	cases := []struct{ name, model, want string }{
		{"short port", "services: {a: {ports: [\"8080:80\"]}}", "publishes a host port"},
		{"host ip port", "services: {a: {ports: [\"127.0.0.1:8080:80/tcp\"]}}", "publishes a host port"},
		{"long port", "services: {a: {ports: [{target: 80, published: 8080}]}}", "publishes a host port"},
		{"bind short", "services: {a: {volumes: [\"./data:/data\"]}}", "mounts a host path"},
		{"bind absolute", "services: {a: {volumes: [\"/etc:/etc:ro\"]}}", "mounts a host path"},
		{"bind long", "services: {a: {volumes: [{type: bind, source: /x, target: /y}]}}", "mounts a host path"},
		{"placement", "services: {a: {deploy: {placement: {constraints: [x]}}}}", "deploy.placement"},
		{
			"x-kind-compose",
			"services: {a: {x-kind-compose: {serviceAccount: s}}}",
			"x-kind-compose.serviceAccount (a fragment may set only secretEnv)",
		},
		{
			"beside secretEnv",
			"services: {a: {x-kind-compose: {secretEnv: {}, tolerations: [], readinessHTTP: {}}}}",
			"x-kind-compose.readinessHTTP, x-kind-compose.tolerations",
		},
		{"not a map", "services: {a: {x-kind-compose: x}}", "service a: x-kind-compose"},
		{"host network", "services: {a: {network_mode: host}}", "network_mode: host"},
		{"device volume", "volumes: {v: {driver_opts: {type: none, o: bind, device: /srv}}}", "driver_opts.device"},
		{"top-level name", "name: other\nservices: {}", "top-level name"},
		{"top-level extension", "x-kind-compose: {namespace: n}", "top-level x-kind-compose"},
		{"not yaml", "services: [", "not YAML"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := fragments.Check([]byte(c.model))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Check = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// secretEnv places nothing, so a fragment may set it (#92): it is how a
// requirer reads the secret a provider hands it.
func TestCheckAllowsSecretEnv(t *testing.T) {
	model := "services:\n  pe:\n    image: exporter\n    x-kind-compose:\n      secretEnv:\n" +
		"        DATA_SOURCE_PASS: {composeSecret: pe-db-password}\n" +
		"        OTHER: {secret: orders, key: POSTGRES_PASSWORD}\n"
	names, err := fragments.Check([]byte(model))
	if err != nil || !slices.Equal(names, []string{"pe"}) {
		t.Fatalf("Check = %v, %v", names, err)
	}
}
