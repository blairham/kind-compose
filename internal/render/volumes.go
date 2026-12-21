// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/blairham/kind-compose/internal/compose"
)

// What a compose file object becomes.
const (
	kindConfig = "config"
	kindSecret = "secret"
)

// contentKey is the key a config or secret's content is stored under.
const contentKey = "content"

func (r *renderer) volumesFor(
	s *types.ServiceConfig,
	spec *corev1.PodSpec,
	c *corev1.Container,
	hashParts *[]string,
) error {
	m := &mounts{spec: spec, c: c}
	for _, v := range s.Volumes {
		src, ok, err := r.volumeSource(s.Name, v)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		mount := corev1.VolumeMount{MountPath: v.Target, ReadOnly: v.ReadOnly}
		if v.Volume != nil {
			mount.SubPath = v.Volume.Subpath
		}
		m.add(src, mount)
	}
	if r.o.ClaimVolumes {
		// A claim is out of kind-compose's reach until a pod mounts it.
		fillClaims(fills(r.p, s), spec, c)
	}
	memoryVolumes(s, m)
	if err := r.fileObjects(s, kindConfig, m, hashParts); err != nil {
		return err
	}
	return r.fileObjects(s, kindSecret, m, hashParts)
}

// mounts adds volumes to a pod with generated names, v0, v1, ...
type mounts struct {
	spec *corev1.PodSpec
	c    *corev1.Container
	n    int
}

func (m *mounts) add(src corev1.VolumeSource, mount corev1.VolumeMount) {
	name := fmt.Sprintf("v%d", m.n)
	m.n++
	m.spec.Volumes = append(m.spec.Volumes, corev1.Volume{Name: name, VolumeSource: src})
	mount.Name = name
	m.c.VolumeMounts = append(m.c.VolumeMounts, mount)
}

// volumeSource maps one compose volume entry; ok is false for a type that is
// skipped (and reported).
func (r *renderer) volumeSource(service string, v types.ServiceVolumeConfig) (corev1.VolumeSource, bool, error) {
	switch v.Type {
	case types.VolumeTypeBind:
		src, err := r.bind(v)
		return src, err == nil, err
	case types.VolumeTypeVolume:
		if v.Source == "" { // anonymous volume
			return corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}, true, nil
		}
		name := v.Source
		cfg, declared := r.p.Volumes[v.Source]
		if declared && cfg.Name != "" {
			name = cfg.Name
		}
		r.volumes[name] = true
		if r.o.ClaimVolumes {
			if declared && bool(cfg.External) {
				// An external volume is an existing claim of that name:
				// mounted, never rendered, so up never changes it and
				// down -v never deletes it.
				return corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: ClaimName(name),
				}}, true, nil
			}
			return r.claim(name), true, nil
		}
		return r.o.NamedVolume(name), true, nil
	case types.VolumeTypeTmpfs:
		ed := &corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory}
		if v.Tmpfs != nil && v.Tmpfs.Size > 0 {
			ed.SizeLimit = resource.NewQuantity(int64(v.Tmpfs.Size), resource.BinarySI)
		}
		return corev1.VolumeSource{EmptyDir: ed}, true, nil
	default:
		r.warnf(service, "volume type %q (%s) is not supported and is skipped", v.Type, v.Target)
		return corev1.VolumeSource{}, false, nil
	}
}

// memoryVolumes maps tmpfs: and shm_size to memory-backed emptyDirs.
func memoryVolumes(s *types.ServiceConfig, m *mounts) {
	for _, t := range s.Tmpfs {
		target, _, _ := strings.Cut(t, ":")
		m.add(corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory}},
			corev1.VolumeMount{MountPath: target})
	}
	if s.ShmSize > 0 {
		m.add(corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{
			Medium:    corev1.StorageMediumMemory,
			SizeLimit: resource.NewQuantity(int64(s.ShmSize), resource.BinarySI),
		}}, corev1.VolumeMount{MountPath: "/dev/shm"})
	}
}

// fileObjects mounts a service's configs or secrets at compose's paths:
// /<name> for a config, /run/secrets/<name> for a secret, unless the
// reference names a target.
func (r *renderer) fileObjects(s *types.ServiceConfig, kind string, m *mounts, hashParts *[]string) error {
	type ref struct {
		obj types.FileObjectConfig
		ref types.FileReferenceConfig
		ok  bool
	}
	var refs []ref
	base := "/"
	if kind == kindSecret {
		base = "/run/secrets"
		for _, rf := range s.Secrets {
			obj, ok := r.p.Secrets[rf.Source]
			refs = append(refs, ref{obj: types.FileObjectConfig(obj), ref: types.FileReferenceConfig(rf), ok: ok})
		}
	} else {
		for _, rf := range s.Configs {
			obj, ok := r.p.Configs[rf.Source]
			refs = append(refs, ref{obj: types.FileObjectConfig(obj), ref: types.FileReferenceConfig(rf), ok: ok})
		}
	}
	for _, f := range refs {
		if !f.ok {
			return fmt.Errorf("%s %q is not defined", kind, f.ref.Source)
		}
		src, hash, err := r.fileObject(s.Name, kind, f.ref.Source, f.obj, f.ref)
		if err != nil {
			return err
		}
		*hashParts = append(*hashParts, hash)
		mount := corev1.VolumeMount{
			MountPath: cleanTarget(base, target(f.ref.Target, f.ref.Source)),
			SubPath:   contentKey,
			ReadOnly:  true,
		}
		if bool(f.obj.External) {
			// An external Secret or ConfigMap has its own keys, not the
			// single key kind-compose writes: it is mounted whole, as a
			// directory of one file per key.
			mount.SubPath = ""
		}
		m.add(src, mount)
	}
	return nil
}

func target(t, source string) string {
	if t == "" {
		return source
	}
	return t
}

func (r *renderer) bind(v types.ServiceVolumeConfig) (corev1.VolumeSource, error) {
	if !r.o.BindMounts {
		return corev1.VolumeSource{}, fmt.Errorf(
			"bind mount %s:%s cannot work on a remote cluster, whose nodes do not share this machine's files; use a named volume or a config",
			v.Source,
			v.Target,
		)
	}
	t := corev1.HostPathDirectoryOrCreate
	switch r.o.PathKind(v.Source) {
	case PathFile:
		t = corev1.HostPathFile
	case PathDir:
		t = corev1.HostPathDirectory
	case PathMissing:
		if v.Bind != nil && !bool(v.Bind.CreateHostPath) {
			return corev1.VolumeSource{}, fmt.Errorf("bind source %s does not exist", v.Source)
		}
	}
	r.binds[v.Source] = true
	return corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: v.Source, Type: &t}}, nil
}

// fileObject renders a compose config or secret as a ConfigMap or Secret and
// returns the volume source mounting it, plus a hash of its content.
//
// File-based ones are copied in rather than bind-mounted, so they work the
// same on a remote cluster; an edit takes effect at the next `up`, which
// recreates the pods that mount it. An external one refers to an object of
// that name that already exists in the namespace.
func (r *renderer) fileObject(
	service, kind, key string,
	obj types.FileObjectConfig,
	ref types.FileReferenceConfig,
) (corev1.VolumeSource, string, error) {
	var mode *int32
	if ref.Mode != nil {
		m := int32(*ref.Mode)
		mode = &m
	}
	name := obj.Name
	if name == "" {
		name = key
	}
	name = compose.DNSName(kind + "-" + name)
	if bool(obj.External) {
		name = compose.DNSName(obj.Name)
		if kind == kindSecret {
			return corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: name, DefaultMode: mode},
			}, "external:" + name, nil
		}
		return corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: name}, DefaultMode: mode,
		}}, "external:" + name, nil
	}

	if _, done := r.objectHash[kind+"/"+name]; !done {
		var data []byte
		switch {
		case obj.File != "":
			b, err := r.o.ReadFile(obj.File)
			if err != nil {
				return corev1.VolumeSource{}, "", fmt.Errorf("%s %s: %w", kind, key, err)
			}
			data = b
		case obj.Content != "":
			data = []byte(obj.Content)
		case obj.Environment != "":
			v, ok := r.p.Environment[obj.Environment]
			if !ok {
				r.warnf(service, "%s %s: environment variable %s is not set", kind, key, obj.Environment)
			}
			data = []byte(v)
		default:
			return corev1.VolumeSource{}, "", fmt.Errorf("%s %s has no file, content or environment", kind, key)
		}
		sum := sha256.Sum256(data)
		r.objectHash[kind+"/"+name] = hex.EncodeToString(sum[:])
		meta := r.meta(name, nil)
		if kind == kindSecret {
			r.objs = append(r.objs, &corev1.Secret{
				TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
				ObjectMeta: meta,
				Data:       map[string][]byte{contentKey: data},
			})
		} else {
			r.objs = append(r.objs, &corev1.ConfigMap{
				TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
				ObjectMeta: meta,
				BinaryData: map[string][]byte{contentKey: data},
			})
		}
	}
	hash := r.objectHash[kind+"/"+name]
	if kind == kindSecret {
		return corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: name, DefaultMode: mode}}, hash, nil
	}
	return corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
		LocalObjectReference: corev1.LocalObjectReference{Name: name}, DefaultMode: mode,
	}}, hash, nil
}

// ClaimName is the PersistentVolumeClaim a named volume becomes.
func ClaimName(volume string) string { return compose.DNSName(volume) }

// claim emits a named volume's PersistentVolumeClaim, once however many
// services mount it, and returns the source that mounts it.
func (r *renderer) claim(volume string) corev1.VolumeSource {
	name := ClaimName(volume)
	if !r.objects["PersistentVolumeClaim/"+name] {
		r.objects["PersistentVolumeClaim/"+name] = true
		pvc := &corev1.PersistentVolumeClaim{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
			ObjectMeta: r.meta(name, map[string]string{LabelVolume: name}),
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{
					corev1.ResourceStorage: claimSize(r.o.ClaimSize),
				}},
			},
		}
		if r.o.StorageClass != "" {
			pvc.Spec.StorageClassName = &r.o.StorageClass
		}
		r.objs = append(r.objs, pvc)
	}
	return corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: name}}
}

// claimSize parses a claim size, defaulting to 1Gi (config validates sizes
// before they get here).
func claimSize(s string) resource.Quantity {
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return resource.MustParse("1Gi")
	}
	return q
}
