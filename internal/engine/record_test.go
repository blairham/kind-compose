// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bytes"
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/internal/target"
)

// downTarget is a target whose cluster is not running; it keeps the
// DownRequest it is given.
type downTarget struct {
	target.Target
	got *target.DownRequest
}

func (downTarget) Connect(context.Context) (*target.Cluster, error) { return nil, target.ErrNotRunning }

func (d downTarget) Down(_ context.Context, _ io.Writer, req target.DownRequest) error {
	*d.got = req
	return nil
}

// kafkaModel is a fragment's render whose volume and image are named name.
func kafkaModel(name string) string {
	return "services:\n  events-1:\n    image: kafka:" + name + "\n    volumes: [" + name + ":/data]\nvolumes:\n  " + name + ": {}\n"
}

func TestDownActsOnWhatAnEarlierUpRecorded(t *testing.T) {
	dir := fragmentProject(t, "")
	render := &fakeFragments{model: kafkaModel("data-v1"), dir: t.TempDir()}
	before, err := New(t.Context(), Options{ProjectDir: dir, Fragments: render}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if err = before.recordModel(); err != nil { // what up does before it creates anything
		t.Fatal(err)
	}

	// An update between up and down renames the fragment's volume and image.
	render.model = kafkaModel("data-v2")
	after, err := New(t.Context(), Options{ProjectDir: dir, Fragments: render}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	var got target.DownRequest
	after.Target = downTarget{got: &got}

	if err = after.Down(t.Context(), DownOptions{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.VolumeNames, "shop_data-v1") || !slices.Contains(got.VolumeNames, "shop_data-v2") {
		t.Fatalf("down named %v; want the recorded volume beside the current one", got.VolumeNames)
	}
	if imgs := after.rmiImages("all", must(after.readRecord())); !slices.Contains(imgs, "kafka:data-v1") ||
		!slices.Contains(imgs, "kafka:data-v2") {
		t.Fatalf("down --rmi all names %v; want the recorded image beside the current one", imgs)
	}
	path, _ := after.recordPath()
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("plain down removed the record: %v", err)
	}

	if err = after.Down(t.Context(), DownOptions{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if !got.Volumes || !slices.Contains(got.VolumeNames, "shop_data-v1") {
		t.Fatalf("down -v named %v", got.VolumeNames)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("down -v kept the record: %v", err)
	}
}

func TestNoRecordWithoutFragments(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/compose.yaml", []byte("name: plain\nservices: {a: {image: a}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := New(t.Context(), Options{ProjectDir: dir}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.recordModel(); err != nil {
		t.Fatal(err)
	}
	path, _ := e.recordPath()
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a project without fragments wrote %s", path)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestFragmentFlagsNeedFragments(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/compose.yaml", []byte("name: plain\nservices: {a: {image: a}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := New(t.Context(), Options{ProjectDir: dir, FragmentFlags: fragments.CLI{Set: []string{"x.y=1"}}},
		&bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "uses none") {
		t.Fatalf("--set on a project without fragments: %v", err)
	}
}
