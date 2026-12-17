package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/pack"
)

func newPackCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pack",
		Short: "Manage installed gymctl skill packs",
		// pack commands work even when no tasks directory exists yet.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if outputJSON {
				outputFormat = "json"
			}
			outputFormat = strings.ToLower(strings.TrimSpace(outputFormat))
			return validateOutputFormat()
		},
	}

	cmd.AddCommand(
		newPackAddCmd(),
		newPackListCmd(),
		newPackRemoveCmd(),
		newPackDoctorCmd(),
	)
	return cmd
}

func newPackAddCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "add <local-path-or-git-url>",
		Short: "Register a local directory or clone a git skill pack",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			installed, err := pack.Add(cmd.Context(), gymDir, args[0], name)
			if err != nil {
				return err
			}
			if isJSONOutput() {
				return writeJSON(cmd.OutOrStdout(), installed)
			}
			out := cmd.OutOrStdout()
			ColorSuccess.Fprintf(out, "Added pack %q (%s)\n", installed.Binding.Name, installed.Binding.Kind)
			fmt.Fprintf(out, "  Path:  %s\n", installed.Binding.Path)
			fmt.Fprintf(out, "  Tasks: %s\n", installed.TasksDir)
			if installed.ExamsDir != "" {
				fmt.Fprintf(out, "  Exams: %s\n", installed.ExamsDir)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Override pack name")
	return cmd
}

func newPackListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List installed skill packs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			packs, err := pack.ListInstalled(gymDir)
			if err != nil {
				return err
			}
			if isJSONOutput() {
				return writeJSON(cmd.OutOrStdout(), packs)
			}
			out := cmd.OutOrStdout()
			if len(packs) == 0 {
				ColorDim.Fprintln(out, "No packs installed. Add one with: gymctl pack add <path-or-git-url>")
				return nil
			}
			for _, p := range packs {
				version := ""
				title := ""
				if p.Manifest != nil {
					if p.Manifest.Metadata.Version != "" {
						version = " v" + p.Manifest.Metadata.Version
					}
					if p.Manifest.Metadata.Title != "" {
						title = " — " + p.Manifest.Metadata.Title
					}
				}
				fmt.Fprintf(out, "• %s%s (%s)%s\n", p.Binding.Name, version, p.Binding.Kind, title)
				ColorDim.Fprintf(out, "  %s\n", p.Binding.Path)
			}
			return nil
		},
	}
}

func newPackRemoveCmd() *cobra.Command {
	var deleteFiles bool
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Unregister an installed skill pack",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			if err := pack.Remove(cmd.Context(), gymDir, args[0], deleteFiles); err != nil {
				return err
			}
			if !isJSONOutput() {
				ColorSuccess.Fprintf(cmd.OutOrStdout(), "Removed pack %q\n", args[0])
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&deleteFiles, "delete-files", false, "Also delete cloned files for git packs")
	return cmd
}

func newPackDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor [pack-name]",
		Short: "Check required and optional tools for installed packs",
		Args:  cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			packs, err := pack.ListInstalled(gymDir)
			if err != nil {
				return err
			}
			if len(packs) == 0 {
				// Also inspect current working directory if it contains pack.yaml.
				if root, m := pack.FindPackRoot("."); m != nil {
					packs = append(packs, pack.InstalledPack{
						Binding:  pack.PackBinding{Name: m.Metadata.Name, Path: root, Kind: "local"},
						Manifest: m,
						TasksDir: pack.ResolvePackTasksDir(root, m),
						ExamsDir: pack.ResolvePackExamsDir(root, m),
					})
				}
			}

			filter := ""
			if len(args) == 1 {
				filter = strings.TrimSpace(args[0])
			}

			type doctorReport struct {
				Pack  string            `json:"pack"`
				Tools []pack.ToolStatus `json:"tools"`
				OK    bool              `json:"ok"`
			}
			var reports []doctorReport
			missingRequired := false

			for _, p := range packs {
				if filter != "" && !strings.EqualFold(p.Binding.Name, filter) {
					continue
				}
				statuses := pack.Doctor(p)
				ok := true
				for _, st := range statuses {
					if st.Required && !st.Found {
						ok = false
						missingRequired = true
					}
				}
				reports = append(reports, doctorReport{Pack: p.Binding.Name, Tools: statuses, OK: ok})
			}

			if len(reports) == 0 {
				if filter != "" {
					return fmt.Errorf("pack not found: %s", filter)
				}
				return fmt.Errorf("no packs found to check")
			}

			if isJSONOutput() {
				return writeJSON(cmd.OutOrStdout(), reports)
			}

			out := cmd.OutOrStdout()
			for _, r := range reports {
				ColorHeader.Fprintf(out, "Pack: %s\n", r.Pack)
				if len(r.Tools) == 0 {
					ColorDim.Fprintln(out, "  (no tool requirements declared)")
					continue
				}
				for _, st := range r.Tools {
					level := "optional"
					if st.Required {
						level = "required"
					}
					if st.Found {
						ColorSuccess.Fprintf(out, "  ✓ %-16s [%s] %s\n", st.Name, level, st.Path)
					} else if st.Required {
						ColorError.Fprintf(out, "  ✗ %-16s [%s] not found on PATH\n", st.Name, level)
					} else {
						ColorWarning.Fprintf(out, "  ◌ %-16s [%s] not found on PATH\n", st.Name, level)
					}
				}
				fmt.Fprintln(out)
			}

			if missingRequired {
				return fmt.Errorf("one or more required pack tools are missing")
			}
			return nil
		},
	}
}
