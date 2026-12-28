// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
)

// optionsOf maps each command to its options struct. Help is hand-written, as
// Nomad's is, so this table is what keeps it honest: TestHelpListsEveryOption
// fails when an option is missing from the help, and
// TestEveryOptionsTypeIsChecked fails when a new options type is missing here.
var optionsOf = map[string]any{
	"up":      UpOptions{},
	"down":    DownOptions{},
	"ps":      PsOptions{},
	"logs":    LogsOptions{},
	"exec":    ExecOptions{},
	"run":     RunOptions{},
	"build":   BuildOptions{},
	"pull":    PullOptions{},
	"stop":    StopOptions{},
	"restart": RestartOptions{},
	"rm":      RmOptions{},
	"port":    PortOptions{},
	"config":  ConfigOptions{},
	"ls":      LsOptions{},

	"kubeconfig": KubeconfigOptions{},

	"port-forward-daemon": ForwardDaemonOptions{},
}

func command(t *testing.T, name string) cli.Command {
	t.Helper()
	f, ok := Commands(Meta{UI: cli.NewMockUi()})[name]
	if !ok {
		t.Fatalf("no command %q", name)
	}
	c, err := f()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestHelpListsEveryOption(t *testing.T) {
	check := func(name, help string, typ reflect.Type) {
		for i := range typ.NumField() {
			f := typ.Field(i)
			if long := f.Tag.Get("long"); long != "" && !strings.Contains(help, "-"+long) {
				t.Errorf("%s: option -%s is not in its help", name, long)
			}
			if short := f.Tag.Get("short"); short != "" && !strings.Contains(help, "-"+short+",") {
				t.Errorf("%s: short option -%s is not in its help", name, short)
			}
		}
	}
	for name, opts := range optionsOf {
		check(name, command(t, name).Help(), reflect.TypeOf(opts))
	}
	check("general", generalOptionsUsage(), reflect.TypeOf(GeneralOptions{}))
}

func TestEveryOptionsTypeIsChecked(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, o := range optionsOf {
		listed[reflect.TypeOf(o).Name()] = true
	}
	found := 0
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || !strings.HasSuffix(ts.Name.Name, "Options") || ts.Name.Name == "GeneralOptions" ||
				ts.Name.Name == "parseOptions" {
				return true
			}
			found++
			if !listed[ts.Name.Name] {
				t.Errorf("%s (%s) is not in optionsOf, so nothing checks its help", ts.Name.Name, f)
			}
			return true
		})
	}
	// The guard must be able to fire: it has to have seen the types it guards.
	if found < len(optionsOf) {
		t.Fatalf("found %d options types in the source, fewer than the %d listed: the scan is broken", found, len(optionsOf))
	}
}

func TestEveryCommandDescribesItself(t *testing.T) {
	for name := range Commands(Meta{UI: cli.NewMockUi()}) {
		c := command(t, name)
		if c.Synopsis() == "" {
			t.Errorf("%s has no synopsis", name)
		}
		if !strings.Contains(c.Help(), "Usage: kind-compose "+name) {
			t.Errorf("%s: help has no usage line", name)
		}
		if strings.Contains(c.Help(), "{{general}}") {
			t.Errorf("%s: help went out without helpText", name)
		}
	}
}

func TestNormaliseFlags(t *testing.T) {
	cases := []struct {
		want string
		in   []string
		stop bool
	}{
		{in: []string{"-detach", "-d", "--build", "web"}, stop: false, want: "--detach -d --build web"},
		{in: []string{"-file", "a.yml", "-f", "b.yml"}, stop: false, want: "--file a.yml -f b.yml"},
		{in: []string{"-p=app"}, stop: false, want: "-p=app"},
		{in: []string{"-T", "web", "ls", "-la"}, stop: true, want: "-T web ls -la"},
		{in: []string{"-index", "2", "web", "sh", "-c", "x"}, stop: true, want: "--index 2 web sh -c x"},
		{in: []string{"web", "--", "-x"}, stop: false, want: "web -- -x"},
	}
	for _, c := range cases {
		if got := strings.Join(normaliseFlags(c.in, c.stop), " "); got != c.want {
			t.Errorf("normaliseFlags(%v, %v) = %q, want %q", c.in, c.stop, got, c.want)
		}
	}
}

func TestHoistGlobals(t *testing.T) {
	cases := []struct{ in, want string }{
		{"-f a.yml up -d", "up -f a.yml -d"},
		{"--project-directory /x -target prod convert", "convert --project-directory /x -target prod"},
		{"-p=app ps", "ps -p=app"},
		{"up -d", "up -d"},
		{"-help", "-help"},
		{"-version", "-version"},
	}
	for _, c := range cases {
		if got := strings.Join(hoistGlobals(strings.Fields(c.in)), " "); got != c.want {
			t.Errorf("hoistGlobals(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestAppNameFollowsArgv0(t *testing.T) {
	for argv0, want := range map[string]string{
		"/opt/homebrew/bin/kind-compose": Name,
		"/opt/homebrew/bin/kcompose":     Alias,
		"kcompose":                       Alias,
		"/tmp/go-build1/exe/main":        Name,
		"command.test":                   Name,
	} {
		if got := nameFromArgv0(argv0); got != want {
			t.Errorf("nameFromArgv0(%q) = %q, want %q", argv0, got, want)
		}
	}

	appName = Alias
	defer func() { appName = Name }()
	help := command(t, "up").Help()
	if !strings.Contains(help, "Usage: kcompose up") {
		t.Errorf("help under the alias does not name it:\n%s", help)
	}
	if strings.Contains(help, "Usage: kind-compose") {
		t.Error("help under the alias still names kind-compose as the command")
	}
	if !strings.Contains(command(t, "kubeconfig").Help(), "~/.kube/config") {
		t.Error("brand rewrote text that is not a command")
	}
	if g := generalOptionsUsage(); !strings.Contains(brand(g), "kind-compose.yml") {
		t.Error("brand must leave kind-compose.yml alone")
	}
}

type result struct {
	out  string
	err  string
	code int
}

func run(t *testing.T, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunCustom(args, strings.NewReader(""), &out, &errOut)
	return result{code: code, out: out.String(), err: errOut.String()}
}

func TestCommandsWithoutACluster(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KIND_COMPOSE_STATE_DIR", filepath.Join(dir, "state"))
	// No container runtime on PATH, as on CI's macOS runners: commands that
	// need no cluster must still work.
	t.Setenv("PATH", t.TempDir())
	compose := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(
		compose,
		[]byte("name: demo\nservices:\n  web: {image: nginx, ports: [\"8080:80\"]}\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	t.Run("top-level help groups the commands", func(t *testing.T) {
		r := run(t, "-help")
		for _, want := range []string{"Common commands", "Other commands", "up", "convert"} {
			if !strings.Contains(r.out+r.err, want) {
				t.Errorf("help lacks %q:\n%s", want, r.out+r.err)
			}
		}
	})

	t.Run("config resolves the compose file", func(t *testing.T) {
		r := run(t, "config", "-project-directory", dir, "-services")
		if r.code != 0 || strings.TrimSpace(r.out) != "web" {
			t.Fatalf("config -services: %d %q %q", r.code, r.out, r.err)
		}
	})

	t.Run("convert renders Kubernetes objects", func(t *testing.T) {
		r := run(t, "--project-directory", dir, "convert")
		if r.code != 0 || !strings.Contains(r.out, "kind: Pod") || !strings.Contains(r.out, "web-published") {
			t.Fatalf("convert: %d %q %q", r.code, r.out, r.err)
		}
	})

	t.Run("convert includes manifests: after the rendered objects", func(t *testing.T) {
		mdir := t.TempDir()
		for name, body := range map[string]string{
			"compose.yaml":     "name: demo\nservices:\n  web: {image: nginx}\n",
			"kind-compose.yml": "manifests: [k8s/role.yaml]\n",
			"k8s/role.yaml":    "{apiVersion: rbac.authorization.k8s.io/v1, kind: Role, metadata: {name: reader}}\n",
		} {
			p := filepath.Join(mdir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := run(t, "--project-directory", mdir, "convert")
		role, pod := strings.Index(r.out, "kind: Role"), strings.Index(r.out, "kind: Pod")
		if r.code != 0 || role < 0 || pod < role || !strings.Contains(r.out, "kind-compose/manifest: \"true\"") ||
			!strings.Contains(r.out, "namespace: demo") {
			t.Fatalf("convert: %d %q %q", r.code, r.out, r.err)
		}
	})

	t.Run("a bad flag points at the help", func(t *testing.T) {
		r := run(t, "ps", "-nope")
		if r.code == 0 || !strings.Contains(r.err, "kind-compose ps -help") {
			t.Fatalf("ps -nope: %d %q", r.code, r.err)
		}
	})

	t.Run("a command that cannot dry-run refuses it", func(t *testing.T) {
		for _, cmd := range []string{"build", "pull", "push", "run", "exec", "rm", "restart"} {
			r := run(t, "--dry-run", "-project-directory", dir, cmd, "web")
			if r.code == 0 || !strings.Contains(r.err, cmd+" does not support -dry-run") {
				t.Errorf("--dry-run %s: %d %q", cmd, r.code, r.err)
			}
		}
	})

	t.Run("a read-only command accepts -dry-run", func(t *testing.T) {
		r := run(t, "--dry-run", "-project-directory", dir, "config", "-services")
		if r.code != 0 || strings.TrimSpace(r.out) != "web" {
			t.Fatalf("--dry-run config -services: %d %q %q", r.code, r.out, r.err)
		}
	})

	t.Run("describe needs the project running", func(t *testing.T) {
		// Without a container runtime the kind target cannot even look; with
		// one and no cluster it says the project is not running. Either way
		// nothing reaches stdout, where a caller would parse it.
		r := run(t, "-project-directory", dir, "describe")
		if r.code != 1 || r.err == "" || r.out != "" {
			t.Fatalf("describe without a cluster: %d %q %q", r.code, r.out, r.err)
		}
	})

	// docker compose takes -f from any directory; so must we, even where the
	// directory has no compose file of its own.
	t.Run("-f needs no compose file in the directory", func(t *testing.T) {
		empty := t.TempDir()
		r := run(t, "-project-directory", empty, "-f", compose, "config", "-services")
		if r.code != 0 || strings.TrimSpace(r.out) != "web" {
			t.Fatalf("-f %s from an empty directory: %d %q %q", compose, r.code, r.out, r.err)
		}
		r = run(t, "-project-directory", empty, "config", "-services")
		if r.code == 0 || !strings.Contains(r.err, "no compose file found in "+empty) {
			t.Fatalf("no -f and no compose file: %d %q %q", r.code, r.out, r.err)
		}
	})

	t.Run("an unknown target is an error", func(t *testing.T) {
		r := run(t, "-project-directory", dir, "-target", "prod", "convert")
		if r.code == 0 || !strings.Contains(r.err, `no target named "prod"`) {
			t.Fatalf("-target prod: %d %q", r.code, r.err)
		}
	})
}

func TestCLIReferenceIsCurrent(t *testing.T) {
	path := filepath.Join("..", "docs", "cli.md")
	want := Reference()
	if os.Getenv("UPDATE_CLI_REFERENCE") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run `make docs`)", err)
	}
	if string(got) != want {
		t.Fatal("docs/cli.md is out of date: run `make docs`")
	}
}

func FuzzNormaliseFlags(f *testing.F) {
	f.Add("-detach\x00-f\x00a.yml\x00web", false)
	f.Add("-T\x00web\x00ls\x00-la", true)
	f.Add("--\x00-x", false)
	f.Fuzz(func(t *testing.T, joined string, stop bool) {
		args := strings.Split(joined, "\x00")
		out := normaliseFlags(args, stop)
		if len(out) != len(args) {
			t.Fatalf("normaliseFlags changed the argument count: %q -> %q", args, out)
		}
		for i := range args {
			// It may only add one leading dash, never change anything else.
			if out[i] != args[i] && out[i] != "-"+args[i] {
				t.Fatalf("argument %d: %q became %q", i, args[i], out[i])
			}
		}
		h := hoistGlobals(args)
		if len(h) != len(args) {
			t.Fatalf("hoistGlobals changed the argument count: %q -> %q", args, h)
		}
	})
}
