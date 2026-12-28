// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// Stop is `kind-compose stop`. A Kubernetes pod cannot be stopped and kept,
// so stopping deletes the containers; `start` or `up` creates them again.
// Dependents stop before what they depend on.
func (e *Engine) Stop(ctx context.Context, services []string, timeout *int64) error {
	sel, err := e.selectServices(services)
	if err != nil {
		return err
	}
	_, cs, err := e.connect(ctx)
	if errors.Is(err, target.ErrNotRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	order, err := render.Order(e.Project)
	if err != nil {
		return err
	}
	for i := len(order) - 1; i >= 0; i-- {
		if !sel[order[i]] {
			continue
		}
		pods, err := e.projectPods(ctx, cs, map[string]bool{order[i]: true}, false)
		if err != nil {
			return err
		}
		var names []string
		for _, p := range pods {
			e.progress(" ✔ Container %s  Stopped", containerName(&p))
			names = append(names, p.Name)
		}
		if e.DryRun {
			continue
		}
		if err := e.releaseController(ctx, cs, order[i]); err != nil {
			return err
		}
		if err := deletePods(ctx, cs, e.Namespace(), names, timeout); err != nil {
			return err
		}
	}
	return nil
}

// Start is `kind-compose start`: create the containers of services that have
// none, without building or recreating.
func (e *Engine) Start(ctx context.Context, services []string) error {
	return e.Up(ctx, UpOptions{Services: services, Detach: true, NoBuild: true, OnlyMissing: true, NoDeps: true})
}

// Restart is `kind-compose restart`.
func (e *Engine) Restart(ctx context.Context, services []string, timeout *int64) error {
	if err := e.Stop(ctx, services, timeout); err != nil {
		return err
	}
	return e.Start(ctx, services)
}

// Kill is `kind-compose kill`: stop without a grace period.
func (e *Engine) Kill(ctx context.Context, services []string) error {
	zero := int64(0)
	return e.Stop(ctx, services, &zero)
}

// Rm is `kind-compose rm`: remove exited containers (and, with stop, running
// ones).
func (e *Engine) Rm(ctx context.Context, services []string, stop bool) error {
	sel, err := e.selectServices(services)
	if err != nil {
		return err
	}
	_, cs, err := e.connect(ctx)
	if errors.Is(err, target.ErrNotRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	pods, err := e.projectPods(ctx, cs, sel, true)
	if err != nil {
		return err
	}
	var names []string
	for _, p := range pods {
		terminal := p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed
		if terminal || stop {
			e.progress(" ✔ Container %s  Removed", containerName(&p))
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		e.progress("No stopped containers")
	}
	if stop {
		for n := range sel {
			if err := e.releaseController(ctx, cs, n); err != nil {
				return err
			}
		}
	}
	return deletePods(ctx, cs, e.Namespace(), names, nil)
}

// DownOptions are `down`'s flags.
type DownOptions struct {
	Timeout       *int64
	RemoveImages  string
	Volumes       bool
	RemoveOrphans bool
}

// Down is `kind-compose down`: stop and remove the project's containers and
// objects, then stop the cluster. Named volumes survive unless Volumes.
func (e *Engine) Down(ctx context.Context, o DownOptions) error {
	if e.DryRun {
		return e.downDryRun(ctx, o)
	}
	_, cs, err := e.connect(ctx)
	switch {
	case errors.Is(err, target.ErrNotRunning):
	case err != nil:
		return err
	default:
		if err := e.Stop(ctx, nil, o.Timeout); err != nil {
			return err
		}
		if err := e.removeAll(ctx, cs, o.Timeout, o.Volumes); err != nil {
			return err
		}
	}
	images := e.currentImages(o.RemoveImages)
	req := target.DownRequest{Volumes: o.Volumes, VolumeNames: e.volumeNames(), Images: images}
	if err := e.Target.Down(ctx, e.Err, req); err != nil {
		return err
	}
	return e.removeImages(ctx, images)
}

// currentImages are the images down's --rmi names in the current model: "all"
// the services' images, or "local" only those without an image: name (built
// here); "" none.
func (e *Engine) currentImages(mode string) []string {
	if mode == "" {
		return nil
	}
	var out []string
	for _, n := range e.Project.ServiceNames() {
		s := e.Project.Services[n]
		if mode == "local" && s.Image != "" {
			continue
		}
		out = append(out, render.ImageName(e.Project, &s))
	}
	return out
}

// removeImages is down's --rmi: it removes each of images that exists.
func (e *Engine) removeImages(ctx context.Context, images []string) error {
	if e.Hermetic {
		return nil
	}
	for _, img := range images {
		if docker.ImageID(ctx, img) == "" {
			continue
		}
		if e.DryRun {
			e.progress(" ✔ Image %s  Removed", img)
			continue
		}
		if _, err := docker.Output(ctx, "rmi", img); err == nil {
			e.progress(" ✔ Image %s  Removed", img)
		}
	}
	return nil
}

// removeAll deletes every object of the project, orphans and one-offs included.
func (e *Engine) removeAll(ctx context.Context, cs *kubernetes.Clientset, timeout *int64, volumes bool) error {
	ns := e.Namespace()
	if err := e.releaseAllControllers(ctx, cs); err != nil {
		return err
	}
	list := metav1.ListOptions{LabelSelector: projectSelector(e.Project.Name)}
	pods, err := cs.CoreV1().Pods(ns).List(ctx, list)
	if err != nil {
		return err
	}
	var names []string
	for _, p := range pods.Items {
		names = append(names, p.Name)
	}
	if err := deletePods(ctx, cs, ns, names, timeout); err != nil {
		return err
	}
	if err := e.apply(ctx, cs, nil); err != nil {
		return err
	}
	if err := e.applyManifests(ctx, cs, nil, true); err != nil {
		return err
	}
	if volumes {
		claims := cs.CoreV1().PersistentVolumeClaims(ns)
		pvcs, err := claims.List(ctx, list)
		if err != nil {
			return err
		}
		for i := range pvcs.Items {
			e.progress(" ✔ Volume %s  Removed", pvcs.Items[i].Name)
			if derr := claims.Delete(
				ctx,
				pvcs.Items[i].Name,
				metav1.DeleteOptions{},
			); derr != nil &&
				!apierrors.IsNotFound(derr) {
				return derr
			}
		}
	} else if e.Target.NamespaceHoldsVolumes() {
		// The project's volumes are claims in its namespace: keep it, as
		// compose keeps volumes on down.
		return nil
	}
	return e.deleteNamespace(ctx, cs)
}

// deleteNamespace removes the project's namespace, as compose removes its
// network — but only one kind-compose created: a project named after a
// namespace that already existed (default, say) must not take it with it.
func (e *Engine) deleteNamespace(ctx context.Context, cs *kubernetes.Clientset) error {
	ns, err := cs.CoreV1().Namespaces().Get(ctx, e.Namespace(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if ns.Labels[render.LabelManaged] != render.ManagedBy {
		return nil
	}
	err = cs.CoreV1().Namespaces().Delete(ctx, ns.Name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// down is synchronous, as compose's is: an up straight after it must
	// not find the namespace half deleted.
	return waitNamespaceGone(ctx, cs, ns.Name, false)
}

// volumeNames are the project's own named volumes, by resolved name;
// external ones belong to somebody else, and down -v leaves them, as
// compose does.
func (e *Engine) volumeNames() []string {
	var names []string
	for key, v := range e.Project.Volumes {
		if bool(v.External) {
			continue
		}
		name := v.Name
		if name == "" {
			name = key
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Port is `kind-compose port`.
func (e *Engine) Port(ctx context.Context, service string, port uint32, protocol string) error {
	if _, ok := e.Project.Services[service]; !ok {
		return fmt.Errorf("no such service: %s", service)
	}
	bindings, err := e.Target.Bindings(ctx)
	if err != nil {
		return err
	}
	for _, b := range bindings {
		if b.Service == service && b.Target == port && b.Protocol == protocol {
			ip := b.HostIP
			if ip == "" {
				ip = anyAddress
			}
			_, err = fmt.Fprintf(e.Out, "%s:%s\n", ip, b.HostPort)
			return err
		}
	}
	return fmt.Errorf("no port %d/%s published for %s", port, protocol, service)
}

// Images is `kind-compose images`.
func (e *Engine) Images(ctx context.Context, services []string) error {
	sel, err := e.selectServices(services)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(e.Out, 0, 0, 3, ' ', 0)
	table := &output.Printer{W: tw}
	table.Println("SERVICE\tIMAGE\tID")
	names := e.Project.ServiceNames()
	sort.Strings(names)
	for _, n := range names {
		if !sel[n] {
			continue
		}
		s := e.Project.Services[n]
		img := render.ImageName(e.Project, &s)
		id := strings.TrimPrefix(docker.ImageID(ctx, img), "sha256:")
		if len(id) > 12 {
			id = id[:12]
		}
		table.Printf("%s\t%s\t%s\n", n, img, id)
	}
	if table.Err != nil {
		return table.Err
	}
	return tw.Flush()
}

// Build is `kind-compose build`.
func (e *Engine) Build(ctx context.Context, services []string, noCache, pull bool) error {
	sel, err := e.selectServices(services)
	if err != nil {
		return err
	}
	names := e.Project.ServiceNames()
	sort.Strings(names)
	for _, n := range names {
		s := e.Project.Services[n]
		if !sel[n] || s.Build == nil {
			continue
		}
		e.progress("[+] Building %s", n)
		if err := docker.Build(
			ctx,
			e.Err,
			render.ImageName(e.Project, &s),
			s.Build,
			e.Project.Secrets,
			noCache,
			pull,
			s.Platform,
		); err != nil {
			return err
		}
	}
	return nil
}

// Pull is `kind-compose pull`: pull images into the local docker, from where
// `up` loads them into the cluster. Pulling with docker means the same
// registry credentials compose would use.
func (e *Engine) Pull(ctx context.Context, services []string, ignoreBuildable bool) error {
	sel, err := e.selectServices(services)
	if err != nil {
		return err
	}
	names := e.Project.ServiceNames()
	sort.Strings(names)
	for _, n := range names {
		s := e.Project.Services[n]
		if !sel[n] || s.Image == "" || (ignoreBuildable && s.Build != nil) {
			continue
		}
		e.progress(" ✔ %s Pulling", n)
		if err := docker.Run(ctx, e.Err, "pull", "--quiet", s.Image); err != nil {
			if s.Build != nil {
				continue // compose falls back to building
			}
			return err
		}
	}
	return nil
}

// Push is `kind-compose push`.
func (e *Engine) Push(ctx context.Context, services []string) error {
	sel, err := e.selectServices(services)
	if err != nil {
		return err
	}
	for _, n := range e.Project.ServiceNames() {
		s := e.Project.Services[n]
		if !sel[n] || s.Build == nil || s.Image == "" {
			continue
		}
		if err := docker.Run(ctx, e.Err, "push", s.Image); err != nil {
			return err
		}
	}
	return nil
}

// Config is `kind-compose config`: the resolved compose model.
func (e *Engine) Config(format string, servicesOnly, volumesOnly bool) error {
	out := &output.Printer{W: e.Out}
	switch {
	case servicesOnly:
		names := e.Project.ServiceNames()
		sort.Strings(names)
		for _, n := range names {
			out.Println(n)
		}
		return out.Err
	case volumesOnly:
		names := e.Project.VolumeNames()
		sort.Strings(names)
		for _, n := range names {
			out.Println(n)
		}
		return out.Err
	}
	var b []byte
	var err error
	if format == "json" {
		b, err = e.Project.MarshalJSON()
	} else {
		b, err = e.Project.MarshalYAML()
	}
	if err != nil {
		return err
	}
	_, err = e.Out.Write(b)
	return err
}

// Convert is `kind-compose convert`: the Kubernetes objects `up` would apply.
func (e *Engine) Convert(ctx context.Context) error {
	out, err := e.Render(ctx)
	if err != nil {
		return err
	}
	for _, w := range out.Warnings {
		e.progress("WARN %s", w)
	}
	var docs []any
	for _, o := range out.Objects {
		docs = append(docs, o)
	}
	docs = append(docs, manifestDocs(out)...)
	for _, s := range out.Services {
		if s.DaemonSet != nil {
			docs = append(docs, s.DaemonSet)
			continue
		}
		if s.Controller != nil {
			// the controller makes the pods: its template is what is applied
			docs = append(docs, s.Controller)
			continue
		}
		for _, p := range s.Pods {
			docs = append(docs, p)
		}
	}
	w := &output.Printer{W: e.Out}
	for i, d := range docs {
		b, merr := yaml.Marshal(d)
		if merr != nil {
			return merr
		}
		if i > 0 {
			w.Println("---")
		}
		w.Printf("%s", b)
	}
	return w.Err
}

// Kubeconfig prints the path of the target's kubeconfig.
func (e *Engine) Kubeconfig(ctx context.Context) error {
	c, err := e.Target.Connect(ctx)
	if err != nil {
		return e.noCluster(err)
	}
	_, err = fmt.Fprintln(e.Out, c.Kubeconfig)
	return err
}

// ExportKubeconfig is `kind-compose kubeconfig --export [FILE]`: the
// project's context, with its cluster and user, merged into dest (empty:
// kubectl's own file), the current context never changed.
func (e *Engine) ExportKubeconfig(ctx context.Context, dest string) error {
	c, err := e.Target.Connect(ctx)
	if err != nil {
		return e.noCluster(err)
	}
	return e.exportKubeconfig(c, dest)
}

func (e *Engine) exportKubeconfig(c *target.Cluster, dest string) error {
	if dest == "" {
		dest = target.UserKubeconfig()
	}
	name, err := target.ExportContext(c.Kubeconfig, c.Context, dest)
	if err != nil {
		return fmt.Errorf("adding the project's context to %s: %w", dest, err)
	}
	e.progress("Added context %s to %s (current context unchanged)", name, dest)
	return nil
}

// Ls lists the projects kind-compose has state for, as an aligned table.
func Ls(ctx context.Context, out io.Writer, all bool) error {
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	base, err := target.StateDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	table := &output.Printer{W: w}
	table.Println("NAME\tSTATUS\tCLUSTER")
	for _, ent := range entries {
		b, rerr := os.ReadFile(filepath.Join(base, ent.Name(), "state.json")) //nolint:gosec // our own state folder
		if rerr != nil {
			continue // not a project directory
		}
		var st struct {
			Cluster string `json:"cluster"`
		}
		if yaml.Unmarshal(b, &st) != nil {
			continue
		}
		status := "stopped"
		if c, ierr := docker.Inspect(ctx, st.Cluster+"-control-plane"); ierr == nil && c.State == docker.StateRunning {
			status = docker.StateRunning
		} else if ierr != nil {
			status = "missing"
		}
		if !all && status != docker.StateRunning {
			continue
		}
		table.Printf("%s\t%s\t%s\n", ent.Name(), status, st.Cluster)
	}
	if table.Err != nil {
		return table.Err
	}
	return w.Flush()
}
