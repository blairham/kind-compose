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
		Files: []string{f}, WorkingDir: dir, Name: "t", Outputs: outputs, OutputPrefix: "KIND_AWS_",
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
