// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/fragments"
)

func TestVariables(t *testing.T) {
	got, err := fragments.Variables(map[string]string{
		"events.bootstrap":     "events-1:9092",
		"orders-db.url":        "postgres://orders-db-1:5432/orders",
		"events-zk.connect_to": "events-zk-1:2181",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"FRAGMENT_EVENTS_BOOTSTRAP":     "events-1:9092",
		"FRAGMENT_ORDERS_DB_URL":        "postgres://orders-db-1:5432/orders",
		"FRAGMENT_EVENTS_ZK_CONNECT_TO": "events-zk-1:2181",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("Variables = %v, want %v", got, want)
	}

	for in, msg := range map[string]map[string]string{
		"is not <instance>.<output>": {"bootstrap": "x"},
		`are both ${FRAGMENT_A_B_C}`: {"a-b.c": "1", "a.b-c": "2"},
	} {
		if _, err = fragments.Variables(msg); err == nil || !strings.Contains(err.Error(), in) {
			t.Errorf("%v: %v, want %q", msg, err, in)
		}
	}
}
