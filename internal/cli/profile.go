package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/config"
)

// noTasksPreRun skips tasks-dir discovery for commands that only touch ~/.gym.
func noTasksPreRun(cmd *cobra.Command, args []string) error { return nil }

func newProfileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "profile",
		Short:             "Manage personal practice profiles (~/.gym/profiles/*.yaml)",
		Args:              cobra.NoArgs,
		PersistentPreRunE: noTasksPreRun,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileShow(cmd, "")
		},
	}
	cmd.AddCommand(newProfileListCmd(), newProfileUseCmd(), newProfileShowCmd())
	return cmd
}

func newProfileListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List practice profiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			cfg, err := config.Load(gymDir)
			if err != nil {
				return err
			}
			items, err := config.ListProfiles(gymDir)
			if err != nil {
				return err
			}
			printListed(cmd.OutOrStdout(), "profiles", config.ProfilesDir(gymDir), items, cfg.Profile, func(name string) string {
				if p, err := config.LoadProfile(gymDir, name); err == nil {
					return p.Description
				}
				return ""
			})
			return nil
		},
	}
}

func newProfileUseCmd() *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "use <name>",
		Short: "Select the practice profile used by practice, coach, and cockpit",
		Args: func(cmd *cobra.Command, args []string) error {
			if clear {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			cfg, err := config.Load(gymDir)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if clear {
				cfg.Profile = ""
				if err := config.Save(gymDir, cfg); err != nil {
					return err
				}
				ColorSuccess.Fprintln(out, "Profile cleared; using config.yaml preferences")
				return nil
			}
			name := strings.TrimSpace(args[0])
			p, err := config.LoadProfile(gymDir, name)
			if err != nil {
				return err
			}
			if p.Agent != "" {
				if _, err := config.LoadAgent(gymDir, p.Agent); err != nil {
					return fmt.Errorf("profile %q: %w", name, err)
				}
			}
			cfg.Profile = name
			if err := config.Save(gymDir, cfg); err != nil {
				return err
			}
			ColorSuccess.Fprintf(out, "Profile set to %q\n", name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Stop using a profile")
	return cmd
}

func newProfileShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show [name]",
		Short: "Show the effective practice preferences (or a named profile applied to them)",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = strings.TrimSpace(args[0])
			}
			return runProfileShow(cmd, name)
		},
	}
}

func runProfileShow(cmd *cobra.Command, name string) error {
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	r, err := config.Resolve(gymDir, config.Selection{Profile: name})
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if r.Profile == nil {
		ColorHeader.Fprintln(out, "Profile: none")
		ColorDim.Fprintln(out, "  Using config.yaml preferences. Select one: gymctl profile use <name>")
	} else {
		state := "selected"
		if r.ProfileSource == config.SourceFlag && r.Config.Profile != r.Profile.Name {
			state = "preview"
		}
		ColorHeader.Fprintf(out, "Profile: %s (%s)\n", r.Profile.Name, state)
		if r.Profile.Description != "" {
			fmt.Fprintf(out, "  %s\n", r.Profile.Description)
		}
		ColorDim.Fprintf(out, "  %s\n", config.ProfilePath(gymDir, r.Profile.Name))
	}
	fmt.Fprintln(out)

	targetSrc, minutesSrc, cockpitSrc := practiceSources(r)
	target := r.Practice.Target
	if target == "" {
		target = "current exercise's track"
	}
	minutes := r.Practice.Minutes
	if minutes == 0 {
		minutes = 20
	}
	fmt.Fprintf(out, "  Target:   %-24s %s\n", target, ColorDim.Sprint(targetSrc))
	fmt.Fprintf(out, "  Minutes:  %-24d %s\n", minutes, ColorDim.Sprint(minutesSrc))
	fmt.Fprintf(out, "  Cockpit:  %-24t %s\n", practiceCockpit(r.Practice), ColorDim.Sprint(cockpitSrc))
	fmt.Fprintf(out, "  Coach:    %-24s %s\n", r.Coach.Label(), ColorDim.Sprint(coachSource(r.Coach)))
	fmt.Fprintln(out)
	ColorDim.Fprintln(out, "Command-line flags override these for a single run.")
	return nil
}

func practiceSources(r *config.Resolved) (target, minutes, cockpit string) {
	pick := func(fromProfile, fromConfig bool) string {
		switch {
		case fromProfile:
			return config.SourceProfile
		case fromConfig:
			return config.SourceConfig
		default:
			return config.SourceDefault
		}
	}
	var pp config.ProfilePractice
	if r.Profile != nil {
		pp = r.Profile.Practice
	}
	cp := r.Config.Practice
	return pick(pp.Target != "", cp.Target != ""),
		pick(pp.Minutes > 0, cp.Minutes > 0),
		pick(pp.Cockpit != nil, cp.Cockpit != nil)
}

func coachSource(c config.Coach) string {
	if c.Name == "" {
		return "config agent block"
	}
	return c.Source
}

// printListed renders profile/agent listings, marking the selected entry and invalid files.
func printListed(out io.Writer, kind, dir string, items []config.Listed, selected string, describe func(string) string) {
	if len(items) == 0 {
		ColorDim.Fprintf(out, "No %s yet. Create %s/<name>.yaml (see docs/PROFILES.md).\n", kind, dir)
		return
	}
	for _, it := range items {
		mark := " "
		if it.Name == selected {
			mark = "*"
		}
		if it.Err != nil {
			ColorWarning.Fprintf(out, "%s %-20s invalid: %v\n", mark, it.Name, it.Err)
			continue
		}
		desc := describe(it.Name)
		if it.Name == selected {
			ColorSuccess.Fprintf(out, "%s %-20s %s\n", mark, it.Name, desc)
		} else {
			fmt.Fprintf(out, "%s %-20s %s\n", mark, it.Name, desc)
		}
	}
	if selected != "" {
		found := false
		for _, it := range items {
			found = found || it.Name == selected
		}
		if !found {
			ColorWarning.Fprintf(out, "Selected %q has no file in %s\n", selected, dir)
		}
	}
}
