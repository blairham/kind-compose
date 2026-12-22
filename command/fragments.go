// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/hashicorp/cli"
	"github.com/pmezard/go-difflib/difflib"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

const (
	fragmentsGroup  = "fragments"
	cmdFragmentList = "fragments list"
	cmdFragmentShow = "fragments show"
	cmdFragmentWhy  = "fragments why"
	cmdFragmentDiff = "fragments diff"
)

// fragmentCommands are the fragments group's commands.
func fragmentCommands(m func() Meta) map[string]cli.CommandFactory {
	return map[string]cli.CommandFactory{
		cmdFragmentList: func() (cli.Command, error) { return &FragmentsListCommand{Meta: m()}, nil },
		cmdFragmentShow: func() (cli.Command, error) { return &FragmentsShowCommand{Meta: m()}, nil },
		cmdFragmentWhy:  func() (cli.Command, error) { return &FragmentsWhyCommand{Meta: m()}, nil },
		cmdFragmentDiff: func() (cli.Command, error) { return &FragmentsDiffCommand{Meta: m()}, nil },
	}
}

// fragmentsFile is kind-compose.yml, refused when it uses no fragments.
func (m *Meta) fragmentsFile() (*config.File, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	f, err := config.Load(m.general.Config, wd)
	if err != nil {
		return nil, err
	}
	if len(f.Fragments) == 0 {
		return nil, errors.New("kind-compose.yml uses no fragments")
	}
	return f, nil
}

// fail prints err under the command's name and returns the exit code.
func (m *Meta) fail(name string, err error) int {
	m.UI.Error(appName + " " + name + ": " + err.Error())
	return 1
}

// FragmentsListCommand lists the project's fragment instances.
type FragmentsListCommand struct{ Meta }

// Name is the command's name.
func (c *FragmentsListCommand) Name() string { return cmdFragmentList }

// Synopsis implements cli.Command.
func (c *FragmentsListCommand) Synopsis() string {
	return "List the fragment instances, their locked versions and features"
}

// Help implements cli.Command.
func (c *FragmentsListCommand) Help() string {
	return helpText(`
Usage: kind-compose fragments list [options]

  List each instance under kind-compose.yml's fragments:, the fragment it
  runs, the version kind-compose.lock pins, and the features kind-compose.yml
  and kind-compose.local.yml turn on or off for it.

{{general}}
`)
}

// Run implements cli.Command.
func (c *FragmentsListCommand) Run(args []string) int {
	if _, ok := c.Parse(c.Name(), nil, args); !ok {
		return 1
	}
	f, err := c.fragmentsFile()
	if err != nil {
		return c.fail(c.Name(), err)
	}
	h, err := c.registryHost(c.general.Config)
	if err != nil {
		return c.fail(c.Name(), err)
	}
	l, err := h.Lock()
	if err != nil {
		return c.fail(c.Name(), fmt.Errorf("fragments need kind-compose.lock; run kind-compose init: %w", err))
	}
	out, _ := c.streams()
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "INSTANCE\tFRAGMENT\tVERSION\tFEATURES") //nolint:errcheck // flushed below
	for _, name := range slices.Sorted(maps.Keys(f.Fragments)) {
		fr := f.Fragments[name]
		if fr.Provided() {
			//nolint:errcheck // flushed below
			fmt.Fprintf(w, "%s\ttarget %s: %s\t-\t\n", name, fr.Target, fr.Service)
			continue
		}
		addr, aerr := fragments.Address(fr)
		if aerr != nil {
			return c.fail(c.Name(), fmt.Errorf("fragments.%s: %w", name, aerr))
		}
		v := "(not locked)"
		if e, ok := l.Fragments[addr]; ok {
			v = e.Version
		}
		feats := slices.Clone(fr.Features)
		if f.Local != nil {
			feats = append(feats, f.Local.Fragments[name].Features...)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", name, addr, v, strings.Join(feats, " ")) //nolint:errcheck // flushed below
	}
	if err = w.Flush(); err != nil {
		return c.fail(c.Name(), err)
	}
	return 0
}

// FragmentsShowCommand shows what one fragment takes and gives.
type FragmentsShowCommand struct{ Meta }

// Name is the command's name.
func (c *FragmentsShowCommand) Name() string { return cmdFragmentShow }

// Synopsis implements cli.Command.
func (c *FragmentsShowCommand) Synopsis() string {
	return "Show a fragment's inputs, features and outputs"
}

// Help implements cli.Command.
func (c *FragmentsShowCommand) Help() string {
	return helpText(`
Usage: kind-compose fragments show [options] <instance|address>

  Show the inputs (type, default, whether required), features (on or off
  unless turned) and outputs of a fragment at the version kind-compose.lock
  pins, as the source plugin reads it. Name an instance from fragments:, or
  any fragment address the lock pins, one a fragment requires included.

{{general}}
`)
}

// Run implements cli.Command.
func (c *FragmentsShowCommand) Run(args []string) int {
	rest, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	if len(rest) != 1 {
		c.UI.Error(c.Help())
		return 1
	}
	f, err := c.fragmentsFile()
	if err != nil {
		return c.fail(c.Name(), err)
	}
	addr := rest[0]
	if fr, isInstance := f.Fragments[addr]; isInstance {
		if fr.Provided() {
			return c.fail(c.Name(), fmt.Errorf("%s is target %s's service %s, not a fragment: kind-compose describe shows it",
				addr, fr.Target, fr.Service))
		}
		if addr, err = fragments.Address(fr); err != nil {
			return c.fail(c.Name(), err)
		}
	}
	res, err := c.sources().Inspect(ctx(), f, addr)
	if err != nil {
		return c.fail(c.Name(), err)
	}
	out, _ := c.streams()
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	for _, row := range inspectRows(res) {
		if _, err = fmt.Fprintln(w, row); err != nil {
			return c.fail(c.Name(), err)
		}
	}
	if err = w.Flush(); err != nil {
		return c.fail(c.Name(), err)
	}
	return 0
}

// inspectRows are an Inspect answer as three tables' tab-separated rows.
func inspectRows(r *sourcev1.InspectResponse) []string {
	rows := make([]string, 0, 5+len(r.GetInputs())+len(r.GetFeatures())+len(r.GetOutputs()))
	rows = append(rows, "INPUT\tTYPE\tDEFAULT\tDESCRIPTION")
	for _, in := range r.GetInputs() {
		def := string(in.GetDefaultJson())
		if in.GetRequired() {
			def = "(required)"
		}
		rows = append(rows, strings.Join([]string{in.GetName(), in.GetType(), def, in.GetDescription()}, "\t"))
	}
	rows = append(rows, "", "FEATURE\tDEFAULT\tDESCRIPTION")
	for _, ft := range r.GetFeatures() {
		state := "off"
		if ft.GetOn() {
			state = "on"
		}
		rows = append(rows, ft.GetName()+"\t"+state+"\t"+ft.GetDescription())
	}
	rows = append(rows, "", "OUTPUT\tDESCRIPTION")
	for _, o := range r.GetOutputs() {
		rows = append(rows, o.GetName()+"\t"+o.GetDescription())
	}
	return rows
}

// FragmentsWhyCommand explains one rendered value.
type FragmentsWhyCommand struct{ Meta }

// Name is the command's name.
func (c *FragmentsWhyCommand) Name() string { return cmdFragmentWhy }

// Synopsis implements cli.Command.
func (c *FragmentsWhyCommand) Synopsis() string {
	return "Show every layer that set a rendered value, and which won"
}

// Help implements cli.Command.
func (c *FragmentsWhyCommand) Help() string {
	return helpText(`
Usage: kind-compose fragments why [options] <path>

  Render the fragments as up would, with the same --preset, --set and
  --feature, and show every layer that set the value at path, lowest first;
  the last one won. A path names a value in the rendered model:

    kind-compose fragments why services.events-1.environment.KAFKA_HEAP

  A path that holds more than one value (services.events-1) shows each of
  them.

{{general}}
`)
}

// Run implements cli.Command.
func (c *FragmentsWhyCommand) Run(args []string) int {
	rest, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	if len(rest) != 1 {
		c.UI.Error(c.Help())
		return 1
	}
	f, err := c.fragmentsFile()
	if err != nil {
		return c.fail(c.Name(), err)
	}
	svc, err := c.targetServices(ctx())
	if err != nil {
		return c.fail(c.Name(), err)
	}
	res, err := c.sources().RenderFragments(ctx(), f, c.general.fragmentFlags(), svc)
	if err != nil {
		return c.fail(c.Name(), err)
	}
	found := why(res.Provenance, rest[0])
	if len(found) == 0 {
		return c.fail(c.Name(), fmt.Errorf("no layer set %s", rest[0]))
	}
	out, _ := c.streams()
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	for _, p := range found {
		fmt.Fprintln(w, p.GetPath()) //nolint:errcheck // flushed below
		for i, s := range p.GetSettings() {
			mark := ""
			if i == len(p.GetSettings())-1 {
				mark = "\t(wins)"
			}
			fmt.Fprintf(w, "  %s\t%s%s\n", s.GetLayer(), s.GetValueJson(), mark) //nolint:errcheck // flushed below
		}
	}
	if err = w.Flush(); err != nil {
		return c.fail(c.Name(), err)
	}
	return 0
}

// why is the provenance of path and of every value under it.
func why(ps []*sourcev1.Provenance, path string) []*sourcev1.Provenance {
	var out []*sourcev1.Provenance
	for _, p := range ps {
		if p.GetPath() == path || strings.HasPrefix(p.GetPath(), path+".") {
			out = append(out, p)
		}
	}
	return out
}

// FragmentsDiffCommand compares two presets' renders.
type FragmentsDiffCommand struct{ Meta }

// Name is the command's name.
func (c *FragmentsDiffCommand) Name() string { return cmdFragmentDiff }

// Synopsis implements cli.Command.
func (c *FragmentsDiffCommand) Synopsis() string {
	return "Compare the models two presets render"
}

// Help implements cli.Command.
func (c *FragmentsDiffCommand) Help() string {
	return helpText(`
Usage: kind-compose fragments diff [options] <preset> <preset>

  Render the fragments once with each preset from kind-compose.yml's
  presets:, and show how the two models differ, as a unified diff. Name
  none for the render with no preset. --set and --feature apply to both.

{{general}}
`)
}

// Run implements cli.Command.
func (c *FragmentsDiffCommand) Run(args []string) int {
	rest, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	if len(rest) != 2 || c.general.Preset != "" {
		c.UI.Error(c.Help())
		return 1
	}
	f, err := c.fragmentsFile()
	if err != nil {
		return c.fail(c.Name(), err)
	}
	svc, err := c.targetServices(ctx())
	if err != nil {
		return c.fail(c.Name(), err)
	}
	models := make([]string, 2)
	for i, preset := range rest {
		flags := c.general.fragmentFlags()
		if preset != "none" {
			flags.Preset = preset
		} else if f.Local != nil && f.Local.Preset != "" {
			return c.fail(c.Name(), fmt.Errorf("none means no preset, and %s selects %s",
				config.LocalFileName, f.Local.Preset))
		}
		res, rerr := c.sources().RenderFragments(ctx(), f, flags, svc)
		if rerr != nil {
			return c.fail(c.Name(), rerr)
		}
		b, rerr := os.ReadFile(res.Path)
		if rerr != nil {
			return c.fail(c.Name(), rerr)
		}
		models[i] = string(b)
	}
	d, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(models[0]), B: difflib.SplitLines(models[1]),
		FromFile: rest[0], ToFile: rest[1], Context: 3,
	})
	if err != nil {
		return c.fail(c.Name(), err)
	}
	out, _ := c.streams()
	if _, err = fmt.Fprint(out, d); err != nil {
		return c.fail(c.Name(), err)
	}
	return 0
}
