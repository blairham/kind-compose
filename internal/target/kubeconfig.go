// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"fmt"
	"os"
	"path/filepath"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// UserKubeconfig is the kubeconfig kubectl itself writes to: with
// KUBECONFIG, its first file that exists, else its last; without it,
// ~/.kube/config.
func UserKubeconfig() string {
	return clientcmd.NewDefaultPathOptions().GetDefaultFilename()
}

// ExportContext merges the context name of the kubeconfig file src (its
// current context when name is empty) into the kubeconfig at dest, with
// its cluster and user, and returns the context's name. kind-compose calls
// it only when asked to (up --export-kubeconfig, kubeconfig --export):
// otherwise it never writes a kubeconfig outside its state directory.
//
// It adds that one context and replaces only entries of the same names;
// every other context stays as it was, and so does the current context,
// which is never set, even in a file that had none: switching the user's
// current context would send their next command somewhere they did not
// choose. The file is replaced through a rename, so a concurrent reader
// never sees it half-written.
func ExportContext(src, name, dest string) (string, error) {
	srcAbs, serr := filepath.Abs(src)
	destAbs, derr := filepath.Abs(dest)
	if serr == nil && derr == nil && srcAbs == destAbs {
		return "", fmt.Errorf("the project's kubeconfig is %s already", dest)
	}
	raw, err := os.ReadFile(src) //nolint:gosec // the project's own kubeconfig
	if err != nil {
		return "", err
	}
	return exportContext(raw, name, dest)
}

func exportContext(raw []byte, name, dest string) (string, error) {
	in, err := clientcmd.Load(raw)
	if err != nil {
		return "", err
	}
	if name == "" {
		name = in.CurrentContext
	}
	kctx, ok := in.Contexts[name]
	if !ok {
		return "", fmt.Errorf("the project's kubeconfig has no context %q", name)
	}
	cur := clientcmdapi.NewConfig()
	if _, serr := os.Stat(dest); serr == nil {
		if cur, err = clientcmd.LoadFromFile(dest); err != nil {
			return "", fmt.Errorf("reading %s: %w", dest, err)
		}
	} else if !os.IsNotExist(serr) {
		return "", serr
	}
	cur.Clusters[kctx.Cluster] = in.Clusters[kctx.Cluster]
	cur.AuthInfos[kctx.AuthInfo] = in.AuthInfos[kctx.AuthInfo]
	cur.Contexts[name] = kctx
	b, err := clientcmd.Write(*cur)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(dest, b); err != nil {
		return "", err
	}
	return name, nil
}

// writeAtomic replaces path with b, mode 0600, through a temporary file in
// the same directory and a rename, so a concurrent reader never sees it
// half-written.
func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kind-compose-kubeconfig-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o600)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		if rerr := os.Remove(tmp.Name()); rerr != nil && !os.IsNotExist(rerr) {
			return fmt.Errorf("%w (and %s was left behind: %w)", err, tmp.Name(), rerr)
		}
	}
	return err
}
