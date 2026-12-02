package cli

// dm provision installs dm's teaching kit from the binary into every harness
// whose directory exists. The plan and the write rules live in
// internal/provision; this file is the verb: the flags, the harnesses it
// installs into, and the lines it prints.
//
// Copy is the default, because a release tarball has no checkout to link. The
// verb still finds a checkout when it runs inside one, so an uninstall can tell
// a link this checkout owns from one it does not.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dm/internal/provision"
)

// kitFile marks a dm checkout: the extension a link install names. A copy
// install carries its own kit, so a missing checkout is not a refusal here.
const kitFile = "skills/dm-agent/dm-agent.ts"

// runProvision reads the flags, builds one plan per harness whose root exists,
// and carries out the one action asked for. Apply is the default, because
// installing is what the verb is for; --check, --print and --uninstall each
// turn it into a report instead.
func runProvision(c *cmdFlags) error {
	if c.check && c.print || c.check && c.uninstall || c.print && c.uninstall {
		return errors.New("provision: --check, --print and --uninstall are exclusive")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("provision: home directory: %w", err)
	}
	harnesses, err := presentHarnesses(home)
	if err != nil {
		return err
	}
	root := checkoutRoot()
	plans := make([]provision.Plan, 0, len(harnesses))
	for _, h := range harnesses {
		plan, err := provision.New(root, h, provision.ModeCopy)
		if err != nil {
			return err
		}
		plans = append(plans, plan)
	}
	switch {
	case c.check:
		return checkProvision(plans)
	case c.print:
		return printProvision(plans)
	case c.uninstall:
		return changeProvision(plans, provision.Remove)
	default:
		return changeProvision(plans, provision.Apply)
	}
}

// presentHarnesses returns every adapter whose root exists, in adapter order.
// One absent harness is not a refusal while another is installable; none is.
func presentHarnesses(home string) ([]provision.Harness, error) {
	var present []provision.Harness
	var absent []string
	for _, h := range provision.Harnesses(home) {
		if _, err := os.Stat(h.Dir); err == nil {
			present = append(present, h)
			continue
		}
		absent = append(absent, h.Dir)
	}
	if len(present) == 0 {
		return nil, fmt.Errorf("provision: no harness directory: tried %s", strings.Join(absent, ", "))
	}
	return present, nil
}

// checkProvision reports every target and refuses with the harness and the
// target that are not ok, so the exit status and the message agree.
func checkProvision(plans []provision.Plan) error {
	var bad []string
	for _, p := range plans {
		statuses, err := provision.Check(p)
		if err != nil {
			return err
		}
		for _, s := range statuses {
			fmt.Printf("%s\t%s\t%s\t%s\n", p.Harness.Name, s.State, s.Target.Name, s.Target.Link)
			if s.State != provision.StateOK {
				bad = append(bad, fmt.Sprintf("%s/%s (%s)", p.Harness.Name, s.Target.Name, s.State))
			}
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("provision: %s", strings.Join(bad, ", "))
	}
	return nil
}

// printProvision prints the plans it would carry out and writes nothing.
func printProvision(plans []provision.Plan) error {
	for _, p := range plans {
		statuses, err := provision.Check(p)
		if err != nil {
			return err
		}
		for _, s := range statuses {
			origin := s.Target.Source
			if p.Mode == provision.ModeCopy {
				origin = "the embedded kit"
			}
			fmt.Printf("%s\t%s\t%s\t%s -> %s\n", p.Harness.Name, s.State, s.Target.Name, s.Target.Link, origin)
		}
	}
	return nil
}

// changeProvision carries the plans out and names every change per harness, so
// a machine with two harnesses reads which one moved.
func changeProvision(plans []provision.Plan, do func(provision.Plan) ([]provision.Change, error)) error {
	for _, p := range plans {
		changes, err := do(p)
		if err != nil {
			return err
		}
		for _, ch := range changes {
			fmt.Printf("%s\t%s\t%s\t%s\n", p.Harness.Name, ch.Action, ch.Target.Name, ch.Target.Link)
		}
	}
	return nil
}

// checkoutRoot is the nearest dm checkout at or above the working directory,
// or empty when the run is a tarball install. The kit travels in the binary, so
// a missing checkout refuses nothing here.
func checkoutRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, kitFile)); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
