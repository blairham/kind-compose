// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const outputsCompose = `services:
  api:
    image: busybox
    environment:
      DB: ${KIND_AWS_RDS_ORDERS_ENDPOINT}
      PORT: ${KIND_AWS_RDS_ORDERS_PORT}
`

func loadWith(t *testing.T, compose, dotenv string, outputs map[string]string) (map[string]string, error) {
	t.Helper()
	dir := t.TempDir()
	f := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(f, []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	if dotenv != "" {
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotenv), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := Load(t.Context(), Options{
		Files: []string{
			f,
		},
		WorkingDir: dir,
		Name:       "t",
		Outputs:    []OutputSet{{From: "the provider", Prefix: "KIND_AWS_", Values: outputs}},
	})
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for k, v := range p.Services["api"].Environment {
		if v != nil {
			env[k] = *v
		}
	}
	return env, nil
}

var testOutputs = map[string]string{
	"KIND_AWS_RDS_ORDERS_ENDPOINT": "orders.abc.us-east-1.rds.amazonaws.com",
	"KIND_AWS_RDS_ORDERS_PORT":     "3306",
}

// Outputs are interpolated, and rank below .env and the shell.
func TestOutputsAreInterpolatedBelowDotEnvAndTheShell(t *testing.T) {
	env, err := loadWith(t, outputsCompose, "", testOutputs)
	if err != nil {
		t.Fatal(err)
	}
	if env["DB"] != testOutputs["KIND_AWS_RDS_ORDERS_ENDPOINT"] || env["PORT"] != "3306" {
		t.Errorf("env %v, want the outputs", env)
	}
	env, err = loadWith(t, outputsCompose, "KIND_AWS_RDS_ORDERS_PORT=3307\n", testOutputs)
	if err != nil || env["PORT"] != "3307" {
		t.Errorf(".env: PORT = %q (%v), want .env's 3307", env["PORT"], err)
	}
	t.Setenv("KIND_AWS_RDS_ORDERS_ENDPOINT", "db.local")
	env, err = loadWith(t, outputsCompose, "", testOutputs)
	if err != nil || env["DB"] != "db.local" {
		t.Errorf("shell: DB = %q (%v), want the shell's db.local", env["DB"], err)
	}
}

// A prefixed name the provider does not offer fails, naming the closest one,
// where compose would substitute an empty string.
func TestAMisspelledOutputFails(t *testing.T) {
	typo := strings.Replace(outputsCompose, "ORDERS_ENDPOINT", "ORDER_ENDPOINT", 1)
	_, err := loadWith(t, typo, "", testOutputs)
	if err == nil || !strings.Contains(err.Error(), "${KIND_AWS_RDS_ORDER_ENDPOINT} is not an output") ||
		!strings.Contains(err.Error(), "did you mean ${KIND_AWS_RDS_ORDERS_ENDPOINT}") {
		t.Fatalf("err = %v, want the typo named with the closest output", err)
	}
	// Set in the shell, it is the user's own variable, not a missing output.
	t.Setenv("KIND_AWS_RDS_ORDER_ENDPOINT", "x")
	if _, err := loadWith(t, typo, "", testOutputs); err != nil {
		t.Errorf("a prefixed name the shell sets: %v", err)
	}
}

// Without a provider nothing changes: an unset variable is compose's empty
// string, prefix or not.
func TestWithoutOutputsUnsetIsEmpty(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(f, []byte(outputsCompose), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := Load(t.Context(), Options{Files: []string{f}, WorkingDir: dir, Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if v := p.Services["api"].Environment["DB"]; v == nil || *v != "" {
		t.Errorf("DB = %v, want empty", v)
	}
}

// A provider's outputs and the fragments' load together, and a name with
// either prefix that its source does not offer fails, naming that source.
func TestTwoOutputSets(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "docker-compose.yml")
	compose := "services:\n  api:\n    image: api\n    environment:\n" +
		"      DB: ${KIND_AWS_DB}\n      KAFKA: ${FRAGMENT_EVENTS_BOOTSTRAP}\n      BAD: ${FRAGMENT_EVENTS_BOOTSTRAPS}\n"
	if err := os.WriteFile(f, []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	sets := []OutputSet{
		{From: "the fragments", Prefix: "FRAGMENT_", Values: map[string]string{"FRAGMENT_EVENTS_BOOTSTRAP": "events-1:9092"}},
		{From: "the provider", Prefix: "KIND_AWS_", Values: map[string]string{"KIND_AWS_DB": "db:5432"}},
	}
	_, err := Load(t.Context(), Options{Files: []string{f}, WorkingDir: dir, Name: "t", Outputs: sets})
	if err == nil || !strings.Contains(err.Error(),
		"${FRAGMENT_EVENTS_BOOTSTRAPS} is not an output of the fragments; did you mean ${FRAGMENT_EVENTS_BOOTSTRAP}?") {
		t.Fatalf("a misspelled fragment output: %v", err)
	}
	if err = os.WriteFile(f, []byte(strings.Replace(compose, "BOOTSTRAPS", "BOOTSTRAP", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := Load(t.Context(), Options{Files: []string{f}, WorkingDir: dir, Name: "t", Outputs: sets})
	if err != nil {
		t.Fatal(err)
	}
	env := p.Services["api"].Environment
	if *env["DB"] != "db:5432" || *env["KAFKA"] != "events-1:9092" {
		t.Fatalf("env DB=%s KAFKA=%s; want both sources' values", *env["DB"], *env["KAFKA"])
	}
}

// ProjectName is the name Load gives, from the directory or from name:,
// even while a ${...} names an output that has no value yet.
func TestProjectNameIsLoads(t *testing.T) {
	for _, tc := range []struct{ name, compose, given, want string }{
		{"directory", "services:\n  api:\n    image: busybox\n    environment:\n      K: ${FRAGMENT_EVENTS_BOOTSTRAP}\n", "", "my-app"},
		{"name:", "name: Orders_API\nservices:\n  api: {image: busybox}\n", "", "orders_api"},
		{"given", "name: orders\nservices:\n  api: {image: busybox}\n", "billing", "billing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "My-App")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			f := filepath.Join(dir, "compose.yaml")
			if err := os.WriteFile(f, []byte(tc.compose), 0o600); err != nil {
				t.Fatal(err)
			}
			o := Options{Files: []string{f}, WorkingDir: dir, Name: tc.given}
			got, err := ProjectName(t.Context(), o)
			if err != nil || got != tc.want {
				t.Fatalf("ProjectName = %q, %v; want %q", got, err, tc.want)
			}
			o.Outputs = []OutputSet{{From: "the fragments", Prefix: "FRAGMENT_", Values: map[string]string{
				"FRAGMENT_EVENTS_BOOTSTRAP": "events-1:9092",
			}}}
			p, err := Load(t.Context(), o)
			if err != nil || p.Name != got {
				t.Fatalf("Load's name = %v, %v; ProjectName said %q", p, err, got)
			}
		})
	}
}
