package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"

	"gymctl/internal/agent"
	"gymctl/internal/arcade"
	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/pack"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

const officialPackURL = "https://github.com/shart-cloud/gymctl.git"

const defaultSetupProfile = "daily"

// setupBackends lists coach backends; tests replace it so results do not
// depend on what is installed.
var setupBackends = agent.DetectBackends

type setupOptions struct {
	pack     string
	official bool
	profile  string
	target   string
	minutes  int
	force    bool
	sqlite   bool
}

// setupStep is one line of the setup checklist.
type setupStep struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, missing, info
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

type setupReport struct {
	Steps []setupStep `json:"steps"`
	Next  string      `json:"next"`
}

func newSetupCmd() *cobra.Command {
	opts := &setupOptions{}
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Get ready to practice: exercises, a daily profile and a coach check",
		Long: `Check what gymctl needs and fill in what is missing. Safe to run again.

  1. Exercises: finds installed packs, installs Jerry's Gym with --official,
                or adds another pack with --pack.
  2. Profile:   creates and selects a practice profile (default "daily") with
                your target and minutes, unless one is already selected.
  3. History:   reports where learner history is kept. --sqlite copies your
                YAML history into ~/.gym/progress.db and uses it from then on;
                progress.yaml is kept as a backup.
  4. Coach:     reports which coach backends are installed. Coaching is
                optional; everything else works offline.

Examples:
  gymctl setup
  gymctl setup --official
  gymctl setup --pack https://github.com/you/your-pack.git
  gymctl setup --pack ./my-training --target my-training --minutes 15
  gymctl setup --profile evening --target gx-ia --minutes 45 --force
  gymctl setup --sqlite`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSetup(cmd, opts)
		},
	}
	cmd.Flags().BoolVar(&opts.official, "official", false, "Install or update Jerry's Gym from GitHub using Git")

	cmd.Flags().StringVar(&opts.pack, "pack", "", "Add a skill pack first: a local directory or git URL")
	cmd.MarkFlagsMutuallyExclusive("official", "pack")
	cmd.Flags().StringVar(&opts.profile, "profile", "", "Profile to create or select (default \"daily\")")
	cmd.Flags().StringVar(&opts.target, "target", "", "Track or exam to practice (defaults to current track or fundamentals)")
	cmd.Flags().IntVar(&opts.minutes, "minutes", 0, "Minutes per practice session (default 20 or the shortest exercise if longer)")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Overwrite an existing profile with the given settings")
	cmd.Flags().BoolVar(&opts.sqlite, "sqlite", false, "Keep learner history in SQLite (~/.gym/progress.db), importing your YAML history")
	return cmd
}

func runSetup(cmd *cobra.Command, opts *setupOptions) error {
	if opts.minutes < 0 || (cmd.Flags().Changed("minutes") && opts.minutes == 0) {
		return fmt.Errorf("--minutes must be positive")
	}
	if opts.profile != "" {
		if err := config.ValidateName(opts.profile); err != nil {
			return err
		}
	}
	gymDir, err := resolveGymDir()
	if err != nil {
		return err
	}
	if opts.sqlite {
		if err := checkNoOpenSessionOnYAML(gymDir); err != nil {
			return err
		}
	}
	report := &setupReport{}

	var prompt *setupPrompt
	if !isJSONOutput() && homeIsInteractive(cmd) && opts.profile == "" && opts.target == "" && opts.minutes == 0 && !opts.sqlite && !opts.force {
		prompt = &setupPrompt{input: bufio.NewScanner(cmd.InOrStdin()), out: cmd.OutOrStdout()}
	}
	if prompt != nil && !opts.official && opts.pack == "" && tasksDir == "tasks" && os.Getenv("GYMCTL_TASKS_DIRS") == "" && os.Getenv("GYMCTL_TASKS_DIR") == "" {
		if _, err := resolveTasksDirectories(); err != nil {
			answer, err := prompt.ask("No exercises found. Install Jerry's Gym from GitHub using Git? [y/N] ")
			if err != nil {
				return err
			}
			opts.official = strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
		}
	}
	if opts.official {
		opts.pack = officialPackURL
	}
	if strings.TrimSpace(opts.pack) != "" {
		installed, err := pack.Add(cmd.Context(), gymDir, opts.pack, "")
		if err != nil {
			return fmt.Errorf("add pack: %w", err)
		}
		report.Steps = append(report.Steps, setupStep{Name: "pack", Status: "ok",
			Detail: fmt.Sprintf("added %s (%s)", installed.Binding.Name, installed.TasksDir)})
	}

	entries, catalogStep, err := setupCatalog()
	if err != nil {
		return err
	}
	report.Steps = append(report.Steps, catalogStep)

	if len(entries) > 0 {
		step, err := setupProfile(gymDir, entries, opts, prompt)
		if err != nil {
			return err
		}
		report.Steps = append(report.Steps, step)
	} else {
		report.Steps = append(report.Steps, setupStep{Name: "profile", Status: "missing",
			Detail: "waiting for exercises"})
	}

	historyStep, err := setupHistory(gymDir, opts.sqlite)
	if err != nil {
		return err
	}
	report.Steps = append(report.Steps, historyStep)
	report.Steps = append(report.Steps, setupCoach(gymDir))
	report.Steps = append(report.Steps, setupShell())

	report.Next = "gymctl"
	if len(entries) == 0 {
		report.Next = "gymctl setup --official"
	}

	if isJSONOutput() {
		return writeJSON(cmd.OutOrStdout(), report)
	}
	renderSetup(cmd.OutOrStdout(), report)
	return nil
}

// setupCatalog resolves the exercise catalog without prompting.
func setupCatalog() ([]scenario.CatalogEntry, setupStep, error) {
	missing := setupStep{Name: "exercises", Status: "missing", Detail: "none found",
		Hint: "gymctl setup --official, gymctl setup --pack <git-url-or-directory>, or write your own: gymctl create pack my-training"}
	dirs, err := resolveTasksDirectories()
	if err != nil {
		return nil, missing, nil
	}
	tasksDir = strings.Join(dirs, ",")
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, setupStep{}, fmt.Errorf("load exercise catalog: %w", err)
	}
	total := len(entries)
	entries = filterScaffoldEntries(entries, false)
	if len(entries) == 0 {
		return nil, missing, nil
	}
	tracks := map[string]bool{}
	for _, e := range entries {
		if t := e.Exercise.Metadata.Track; t != "" {
			tracks[t] = true
		}
	}
	detail := fmt.Sprintf("%s in %s from %s", pluralCount(len(entries), "exercise"), pluralCount(len(tracks), "track"), strings.Join(dirs, ", "))
	if total > len(entries) {
		detail += fmt.Sprintf(" (%d scaffolds excluded)", total-len(entries))
	}
	return entries, setupStep{Name: "exercises", Status: "ok", Detail: detail}, nil
}

// setupProfile keeps a selected profile, or creates and selects one.
func setupProfile(gymDir string, entries []scenario.CatalogEntry, opts *setupOptions, prompt *setupPrompt) (setupStep, error) {
	cfg, err := config.Load(gymDir)
	if err != nil {
		return setupStep{}, err
	}
	customized := opts.profile != "" || opts.target != "" || opts.minutes > 0
	if cfg.Profile != "" && !customized {
		return setupStep{Name: "profile", Status: "ok",
			Detail: fmt.Sprintf("%s is selected (%s)", cfg.Profile, config.ProfilePath(gymDir, cfg.Profile)),
			Hint:   "change it with: gymctl setup --profile <name> --target <track> --minutes <n>"}, nil
	}

	name := opts.profile
	if name == "" {
		name = defaultSetupProfile
	}
	path := config.ProfilePath(gymDir, name)
	existing, loadErr := config.LoadProfile(gymDir, name)
	exists := loadErr == nil
	if loadErr != nil && !errors.Is(loadErr, config.ErrNotFound) {
		return setupStep{}, loadErr
	}

	verb := "created"
	switch {
	case exists && (opts.target != "" || opts.minutes > 0) && !opts.force:
		return setupStep{}, fmt.Errorf("profile %q already exists at %s; add --force to overwrite it", name, path)
	case exists && !opts.force:
		verb = "selected existing"
	default:
		if exists {
			verb = "replaced"
		}
		target, err := setupTarget(entries, opts.target)
		if err != nil {
			return setupStep{}, err
		}
		minutes := opts.minutes
		if minutes == 0 {
			minutes = defaultPracticeMinutes
			if prompt == nil {
				minutes = max(minutes, shortestTargetMinutes(entries, target))
			}
		}
		if prompt != nil {
			target, minutes, err = prompt.practice(entries, target, minutes)
			if err != nil {
				return setupStep{}, err
			}
		}
		existing = &config.Profile{
			Name:        name,
			Description: "Created by gymctl setup",
			Practice:    config.ProfilePractice{Target: target, Minutes: minutes},
		}
		if err := writeProfile(path, existing); err != nil {
			return setupStep{}, err
		}
	}

	cfg.Profile = name
	if err := config.Save(gymDir, cfg); err != nil {
		return setupStep{}, err
	}
	detail := fmt.Sprintf("%s %s and selected it", verb, name)
	if p := existing.Practice; p.Target != "" || p.Minutes > 0 {
		detail += fmt.Sprintf(" · %s · %dm", orDash(p.Target), p.Minutes)
	}
	return setupStep{Name: "profile", Status: "ok", Detail: detail,
		Hint: "edit " + path + " any time; changes apply on the next command"}, nil
}

// setupTarget validates an explicit target or picks the default one.
func setupTarget(entries []scenario.CatalogEntry, explicit string) (string, error) {
	target := strings.TrimSpace(explicit)
	if target == "" {
		target, _ = defaultCatalogTarget(entries)
		return target, nil
	}
	if _, ok := internalexam.Resolve(target, resolveActiveExamsDirs()); ok && shortestTargetMinutes(entries, target) > 0 {
		return target, nil
	}
	var tracks []string
	for _, e := range entries {
		t := e.Exercise.Metadata.Track
		if t == target {
			return target, nil
		}
		if t != "" && !slices.Contains(tracks, t) {
			tracks = append(tracks, t)
		}
	}
	slices.Sort(tracks)
	return "", fmt.Errorf("unknown target %q (tracks: %s)", target, strings.Join(tracks, ", "))
}

// checkNoOpenSessionOnYAML refuses to switch to SQLite while an unfinished
// practice session still records to a YAML file, which would split history.
func checkNoOpenSessionOnYAML(gymDir string) error {
	sess, err := practice.Load(gymDir)
	if errors.Is(err, practice.ErrNoSession) {
		return nil
	}
	if err != nil {
		return err
	}
	if sess.Active() && !progress.IsSQLitePath(sess.ProgressFile) {
		return fmt.Errorf("practice session %s still records to %s; finish it or run `gymctl practice --end` before switching to SQLite", sess.ID, sess.ProgressFile)
	}
	return nil
}

// setupHistory reports the learner history file and, with toSQLite, imports
// YAML history and arcade runs into ~/.gym/progress.db and selects it in
// config.yaml. When SQLite is already selected, it copies any arcade runs
// still only in arcade.yaml.
func setupHistory(gymDir string, toSQLite bool) (setupStep, error) {
	current, err := resolveProgressFile()
	if err != nil {
		return setupStep{}, err
	}
	if progress.IsSQLitePath(current) {
		detail := "SQLite at " + current
		n, err := arcade.ImportYAMLRuns(gymDir, current)
		if err != nil {
			return setupStep{}, fmt.Errorf("copy arcade runs into %s: %w", current, err)
		}
		if n > 0 {
			detail += fmt.Sprintf(" · copied %s from %s (kept as a backup)", pluralCount(n, "arcade run"), arcade.Path(gymDir))
		}
		return setupStep{Name: "history", Status: "ok", Detail: detail}, nil
	}
	if !toSQLite {
		return setupStep{Name: "history", Status: "info", Detail: "YAML at " + current,
			Hint: "gymctl setup --sqlite keeps history in SQLite (your YAML stays as a backup)"}, nil
	}

	dbPath := filepath.Join(gymDir, "progress.db")
	detail := "SQLite at " + dbPath
	if _, statErr := os.Stat(current); statErr == nil {
		rep, err := progress.ImportYAMLToSQLite(dbPath, current)
		if err != nil {
			return setupStep{}, fmt.Errorf("import %s: %w", current, err)
		}
		detail += fmt.Sprintf(" · imported %s and %s from %s (kept as a backup)",
			pluralCount(rep.ExercisesAdded+rep.ExercisesUpdated, "exercise"),
			pluralCount(rep.AttemptsAdded, "attempt"), current)
	} else if !os.IsNotExist(statErr) {
		return setupStep{}, statErr
	}
	n, err := arcade.ImportYAMLRuns(gymDir, dbPath)
	if err != nil {
		return setupStep{}, fmt.Errorf("copy arcade runs into %s: %w", dbPath, err)
	}
	if n > 0 {
		detail += fmt.Sprintf(" · copied %s from %s", pluralCount(n, "arcade run"), arcade.Path(gymDir))
	}
	cfg, err := config.Load(gymDir)
	if err != nil {
		return setupStep{}, err
	}
	cfg.LearnerState = dbPath
	if err := config.Save(gymDir, cfg); err != nil {
		return setupStep{}, err
	}
	return setupStep{Name: "history", Status: "ok", Detail: detail,
		Hint: "undo: remove learnerState from " + filepath.Join(gymDir, config.Filename)}, nil
}

// setupShell reports whether shell integration is active. The shell-init
// function sets GYMCTL_SHELL_DIRECTIVES for every gymctl it runs, so its
// presence means this setup was started through the hook.
func setupShell() setupStep {
	if os.Getenv(shellDirectivesEnv) != "" {
		return setupStep{Name: "shell", Status: "ok",
			Detail: "shell integration is active: workspace jumps and $PCAP work"}
	}
	return setupStep{Name: "shell", Status: "info",
		Detail: "optional: workspace jumps and $PCAP in your shell",
		Hint:   `add eval "$(gymctl shell-init)" to ~/.bashrc or ~/.zshrc, then open a new shell`}
}

// setupCoach reports the coach that would be used, without requiring one.
func setupCoach(gymDir string) setupStep {
	var found []string
	for _, b := range setupBackends() {
		if b.Available {
			found = append(found, b.ID)
		}
	}
	if len(found) == 0 {
		return setupStep{Name: "coach", Status: "info",
			Detail: "no coach backend found; practice, checks and hints work offline",
			Hint:   "install claude, gemini or codex to enable coaching"}
	}
	detail := "found " + strings.Join(found, ", ")
	if r, err := config.Resolve(gymDir, config.Selection{}); err == nil && r.Coach.Name != "" {
		detail = fmt.Sprintf("using coach %s · %s", r.Coach.Name, detail)
	}
	return setupStep{Name: "coach", Status: "ok", Detail: detail,
		Hint: "personalize it: gymctl agent list"}
}

// writeProfile writes a profile atomically so a failed write never leaves a
// half-written file behind.
func writeProfile(path string, p *config.Profile) error {
	data, err := yaml.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode profile: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create profiles dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".profile-*.yaml")
	if err != nil {
		return fmt.Errorf("write profile: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write profile: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("write profile: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write profile: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}

func renderSetup(w io.Writer, r *setupReport) {
	ColorHeader.Fprintln(w, "gymctl setup")
	fmt.Fprintln(w)
	for _, s := range r.Steps {
		mark := "·"
		switch s.Status {
		case "ok":
			mark = ColorSuccess.Sprint("✓")
		case "missing":
			mark = ColorWarning.Sprint("✗")
		}
		fmt.Fprintf(w, "  %s %-10s %s\n", mark, s.Name, s.Detail)
		if s.Hint != "" {
			ColorDim.Fprintf(w, "    %-10s %s\n", "", s.Hint)
		}
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Next: %s\n", r.Next)
}

func pluralCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
