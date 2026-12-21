// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"reflect"
	"testing"

	"github.com/blairham/kind-compose/internal/render"
)

// Docker fills an empty named volume from the image (copy-up); nocopy, a
// subpath and an external volume opt out, and anonymous volumes, binds and
// tmpfs are not named volumes at all.
func TestFillsAreTheVolumesDockerFills(t *testing.T) {
	p := load(t, `
services:
  kafka:
    image: confluentinc/cp-kafka:7.7.1
    volumes:
      - data:/var/lib/kafka/data
      - renamed:/renamed
      - type: volume
        source: plain
        target: /nocopy
        volume: {nocopy: true}
      - type: volume
        source: plain
        target: /sub
        volume: {subpath: a}
      - outside:/outside
      - /anonymous
      - ./bind:/bind
    tmpfs: [/tmp]
volumes:
  data: {}
  renamed: {name: other-name}
  plain: {}
  outside: {external: true}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	want := []render.Fill{
		{Volume: "demo_data", Path: "/var/lib/kafka/data"},
		{Volume: "other-name", Path: "/renamed"},
	}
	if got := service(t, out, "kafka").Fills; !reflect.DeepEqual(got, want) {
		t.Fatalf("fills = %+v, want %+v", got, want)
	}
}
