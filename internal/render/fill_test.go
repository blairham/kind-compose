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

// On a claim target the pod fills its own claims: busybox is copied into an
// emptyDir, then the service's image, as root, copies its directories into
// the claims mounted at /kc-fill/<n>. On kind (no claims) nothing is added:
// the node does it.
func TestClaimsAreFilledByThePod(t *testing.T) {
	p := load(t, `
services:
  web:
    image: nginxinc/nginx-unprivileged:1.27-alpine
    volumes:
      - cache:/var/cache/nginx
      - type: volume
        source: plain
        target: /nocopy
        volume: {nocopy: true}
      - conf:/etc/nginx
volumes:
  cache: {}
  plain: {}
  conf: {}
`)
	kind, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	if ic := service(t, kind, "web").Pods[0].Spec.InitContainers; len(ic) != 0 {
		t.Fatalf("kind: init containers %v; the node fills its volumes", ic)
	}

	o := opts()
	o.ClaimVolumes = true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	spec := service(t, out, "web").Pods[0].Spec
	if len(spec.InitContainers) != 2 {
		t.Fatalf("init containers = %d, want 2", len(spec.InitContainers))
	}
	tools, fill := spec.InitContainers[0], spec.InitContainers[1]
	if tools.Image != render.FillImage || fill.Image != "nginxinc/nginx-unprivileged:1.27-alpine" {
		t.Fatalf("images: %s, %s", tools.Image, fill.Image)
	}
	if sc := fill.SecurityContext; sc == nil || sc.RunAsUser == nil || *sc.RunAsUser != 0 {
		t.Fatalf("the fill must run as root to keep owners: %+v", sc)
	}
	args := fill.Command[5:]
	want := []string{"/var/cache/nginx", "/kc-fill/0", "/etc/nginx", "/kc-fill/1"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("fill arguments = %v, want %v (nocopy left out)", args, want)
	}
	mounted := map[string]string{}
	for _, m := range fill.VolumeMounts {
		mounted[m.MountPath] = m.Name
	}
	main := map[string]string{}
	for _, m := range spec.Containers[0].VolumeMounts {
		main[m.MountPath] = m.Name
	}
	if mounted["/kc-fill/0"] == "" || mounted["/kc-fill/0"] != main["/var/cache/nginx"] ||
		mounted["/kc-fill/1"] != main["/etc/nginx"] {
		t.Fatalf("the fill does not mount the service's own claims: fill %v, service %v", mounted, main)
	}
	if _, at := mounted["/var/cache/nginx"]; at {
		t.Fatal("a claim mounted over the image's own path would hide what is to be copied")
	}
}
